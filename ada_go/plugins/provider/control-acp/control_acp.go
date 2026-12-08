// Package controlacp 是 control 的最小 ACP 适配器。
//
// 它只做方法翻译,不实现 agent:
//   - initialize
//   - session/new
//   - session/load
//   - session/prompt
//   - session/cancel
//
// 流式 session/update 通过 BindUpdates 订阅 control/update;权限请求通过
// Approver/BindApproval 接到 approval(见 permission.go);client 反向
// fs/terminal 能力见 acp_client.go。
package controlacp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/provider/acpmap"
	"github.com/issueye/ada_go_v2/plugins/provider/jsonrpc2"
	acpseam "github.com/issueye/ada_go_v2/plugins/seam/acp"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ProtocolVersion 是当前实现的 ACP 协议版本。
const ProtocolVersion = 1

// Endpoint 是一个 ACP agent 端点。
type Endpoint struct {
	conn *jsonrpc2.Conn
	ctl  *control.Client

	mu        sync.Mutex
	sourceSet bool
	sessions  map[string]struct{}
	closeOnce sync.Once
	stop      chan struct{}

	// queue 串行化 session/update 与 flush 屏障:所有更新都经过同一条队列,
	// 因此屏障消息一定排在此前入队的更新之后。
	queue chan queuedUpdate

	dropped atomic.Uint64
	failed  atomic.Uint64

	capMu sync.RWMutex
	caps  acpseam.Capabilities

	// agentCaps 是装配后的能力清单,initialize 里作为 _meta 扩展返回;
	// nil 表示不返回该扩展(例如单元测试里的最小端点)。
	agentCaps map[string]any
}

// Options 是端点的可选配置;零值 Options 与旧行为一致。
type Options struct {
	// Capabilities 是工具名与插件 id 的能力清单(JSON 形状由宿主决定),
	// ACP 客户端可以从 initialize 的 _meta.ada.capabilities 读到它。
	Capabilities map[string]any
}

// queuedUpdate 是转发队列的元素:flush 非 nil 时表示一个屏障请求。
type queuedUpdate struct {
	update control.Update
	flush  chan struct{}
}

// New 在 conn 上注册 ACP 方法。
func New(conn *jsonrpc2.Conn, ctl *control.Client, opts ...Options) *Endpoint {
	e := &Endpoint{
		conn: conn, ctl: ctl, stop: make(chan struct{}),
		queue:    make(chan queuedUpdate, 128),
		sessions: make(map[string]struct{}),
	}
	if len(opts) > 0 {
		e.agentCaps = opts[0].Capabilities
	}
	conn.Handle("initialize", e.initialize)
	conn.Handle("session/new", e.newSession)
	conn.Handle("session/load", e.loadSession)
	conn.Handle("session/list", e.listSessions)
	conn.Handle("session/prompt", e.prompt)
	conn.Handle("session/inject", e.inject)
	conn.Handle("session/cancel", e.cancel)
	go e.forwardUpdates()
	return e
}

// Close 关闭底层连接并回收本连接创建的会话;可重复调用。
func (e *Endpoint) Close() error {
	if e == nil || e.conn == nil {
		return nil
	}
	// 先关闭本端登记的控制层会话,避免长进程里端点反复建立后残留 map 条目。
	// 使用连接 ctx(尚未 Close)以遵守「插件实现不使用 context.Background」。
	if e.ctl != nil {
		for _, id := range e.takeSessions() {
			_ = e.ctl.Close(e.conn.Context(), id)
		}
	}
	e.closeOnce.Do(func() { close(e.stop) })
	return e.conn.Close()
}

// trackSession 记录本端点创建的会话,供 Close 回收。
func (e *Endpoint) trackSession(id string) {
	if id == "" {
		return
	}
	e.mu.Lock()
	e.sessions[id] = struct{}{}
	e.mu.Unlock()
}

func (e *Endpoint) takeSessions() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.sessions))
	for id := range e.sessions {
		out = append(out, id)
	}
	e.sessions = make(map[string]struct{})
	return out
}

// Stats 返回被丢弃/转发失败的更新计数,用于诊断背压与单条超限。
func (e *Endpoint) Stats() (dropped, failed uint64) {
	if e == nil {
		return 0, 0
	}
	return e.dropped.Load(), e.failed.Load()
}

type initializeParams struct {
	ProtocolVersion    int                 `json:"protocolVersion,omitempty"`
	ClientCapabilities *clientCapabilities `json:"clientCapabilities,omitempty"`
}

// clientCapabilities 是 initialize 里 client 声明的反向能力。
type clientCapabilities struct {
	FS struct {
		ReadTextFile  bool `json:"readTextFile"`
		WriteTextFile bool `json:"writeTextFile"`
	} `json:"fs"`
	Terminal bool `json:"terminal"`
	// Meta 是 ACP 之外的扩展:ada_chat 用它声明 bot 等宿主扩展命名空间。
	Meta struct {
		AdaChat struct {
			Extensions []string `json:"extensions"`
		} `json:"ada_chat"`
	} `json:"_meta"`
}

func (e *Endpoint) initialize(_ context.Context, raw json.RawMessage) (any, error) {
	var p initializeParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "initialize 参数非法"}
		}
	}
	// 协议版本只支持 1;明确拒绝而不是假装协商成功,让客户端尽早失败。
	if p.ProtocolVersion != 0 && p.ProtocolVersion != ProtocolVersion {
		return nil, &jsonrpc2.Error{
			Code:    jsonrpc2.CodeInvalidParams,
			Message: fmt.Sprintf("不支持的 ACP 协议版本 %d(仅支持 %d)", p.ProtocolVersion, ProtocolVersion),
		}
	}
	e.setCapabilities(p.ClientCapabilities)
	result := map[string]any{
		"protocolVersion": ProtocolVersion,
		"agentCapabilities": map[string]any{
			"loadSession": true,
			"sessionCapabilities": map[string]any{
				"list": map[string]any{},
			},
			"promptCapabilities": map[string]any{
				"image": true, "audio": false, "embeddedContext": false,
			},
		},
	}
	// 能力清单是 ACP 之外的扩展:标准客户端只读 agentCapabilities,会忽略
	// _meta;ada_chat 用它统计「工具 / 插件」数量。
	if len(e.agentCaps) > 0 {
		result["_meta"] = map[string]any{"ada": map[string]any{"capabilities": e.agentCaps}}
	}
	return result, nil
}

type newSessionParams struct {
	Cwd        string `json:"cwd,omitempty"`
	MCPServers []any  `json:"mcpServers,omitempty"`
}

func (e *Endpoint) newSession(ctx context.Context, raw json.RawMessage) (any, error) {
	var p newSessionParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/new 参数非法"}
		}
	}
	if err := rejectMCPServers(p.MCPServers); err != nil {
		return nil, rpcError(err)
	}
	info, err := e.ctl.Create(ctx, control.CreateRequest{Title: "ACP", Cwd: p.Cwd})
	if err != nil {
		return nil, rpcError(err)
	}
	e.trackSession(info.ID)
	return map[string]any{"sessionId": info.ID}, nil
}

// rejectMCPServers 在未实现 MCP 时显式拒绝,而不是静默忽略客户端配置。
func rejectMCPServers(servers []any) error {
	if len(servers) == 0 {
		return nil
	}
	return control.Unimplemented("session 暂不支持 mcpServers,请在 agent preset 中配置 provider/mcp-client 而不是按会话传 server")
}

func (e *Endpoint) loadSession(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		SessionID  string `json:"sessionId"`
		Cwd        string `json:"cwd,omitempty"`
		MCPServers []any  `json:"mcpServers,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.SessionID == "" {
		return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/load 需要 sessionId"}
	}
	if err := rejectMCPServers(p.MCPServers); err != nil {
		return nil, rpcError(err)
	}
	if _, err := e.ctl.Load(ctx, p.SessionID, p.Cwd); err != nil {
		return nil, rpcError(err)
	}
	e.trackSession(p.SessionID)
	// 先回放历史,再返回 null(ACP session/load 的结果就是 null)。
	history, err := e.ctl.History(ctx, p.SessionID)
	if err != nil && !seamerr.Is(err, seamerr.ErrUnimplemented) {
		return nil, rpcError(err)
	}
	for _, u := range history {
		params := acpmap.ReplayUpdate(u)
		if params == nil {
			continue
		}
		if err := e.conn.Notify(ctx, "session/update", params); err != nil {
			return nil, rpcError(err)
		}
	}
	return nil, nil
}

type promptPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
	Title    string `json:"title,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	// Data 是 image 内容块的 base64(不含 data: 前缀)。
	Data string `json:"data,omitempty"`
}

type promptParams struct {
	SessionID string       `json:"sessionId"`
	Prompt    []promptPart `json:"prompt"`
}

// 图片输入的硬上限:ACP 单行消息 8 MiB,base64 约为原图的 4/3。
const (
	maxPromptImages      = 4
	maxPromptImageBytes  = 5 << 20
	maxPromptImagesTotal = 5 << 20
)

// renderPrompt 把 ACP prompt 内容块转成「文字 + 图片」。
//
// text 与 resource_link 拼成文字(resource_link 渲染成路径提示,由 agent 用工具读取);
// image 单独收进图片列表,交给模型的 image 内容块,而不是把 base64 当文字塞进历史。
// audio/embeddedContext 未实现,按 ACP 声明的能力拒绝而不是静默丢弃;unknown 同理。
func renderPrompt(parts []promptPart) (string, []control.PromptImage, error) {
	var b strings.Builder
	images := make([]control.PromptImage, 0, maxPromptImages)
	total := 0
	for _, part := range parts {
		switch part.Type {
		case "text":
			b.WriteString(part.Text)
		case "resource_link":
			label := part.Title
			if label == "" {
				label = part.Name
			}
			if label == "" {
				label = part.URI
			}
			if part.URI == "" && label == "" {
				return "", nil, fmt.Errorf("resource_link 缺少 uri")
			}
			b.WriteString("\n[file] ")
			b.WriteString(label)
			if part.URI != "" && part.URI != label {
				b.WriteString(" <" + part.URI + ">")
			}
			if part.MimeType != "" {
				b.WriteString(" (" + part.MimeType + ")")
			}
			b.WriteString("\n")
		case "image":
			if part.MimeType == "" || part.Data == "" {
				return "", nil, fmt.Errorf("image 需要 mimeType 与 data")
			}
			if !strings.HasPrefix(part.MimeType, "image/") {
				return "", nil, fmt.Errorf("不支持的 image MIME: %s", part.MimeType)
			}
			if len(images) >= maxPromptImages {
				return "", nil, fmt.Errorf("一条消息最多 %d 张图片", maxPromptImages)
			}
			raw, err := base64.StdEncoding.DecodeString(part.Data)
			if err != nil {
				return "", nil, fmt.Errorf("image data 不是合法 base64: %w", err)
			}
			total += len(raw)
			if len(raw) > maxPromptImageBytes {
				return "", nil, fmt.Errorf("单张图片超过 %d KB", maxPromptImageBytes/1024)
			}
			if total > maxPromptImagesTotal {
				return "", nil, fmt.Errorf("图片合计超过 %d KB", maxPromptImagesTotal/1024)
			}
			images = append(images, control.PromptImage{MimeType: part.MimeType, Data: part.Data})
		case "audio":
			return "", nil, fmt.Errorf("未实现 %s prompt 内容", part.Type)
		case "resource":
			return "", nil, fmt.Errorf("未实现 embeddedContext prompt 内容")
		default:
			return "", nil, fmt.Errorf("未知 prompt 类型: %s", part.Type)
		}
	}
	return strings.TrimSpace(b.String()), images, nil
}

func (e *Endpoint) prompt(ctx context.Context, raw json.RawMessage) (any, error) {
	var p promptParams
	if err := json.Unmarshal(raw, &p); err != nil || p.SessionID == "" {
		return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/prompt 参数非法"}
	}
	text, images, err := renderPrompt(p.Prompt)
	if err != nil {
		return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: err.Error()}
	}
	if text == "" && len(images) == 0 {
		return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/prompt 需要 text 或 image"}
	}
	res, err := e.ctl.Prompt(ctx, control.PromptRequest{SessionID: p.SessionID, Text: text, Images: images})
	// prompt 返回前先把本轮已入队的 session/update 写完,避免响应先于
	// 最后一批增量/工具更新到达客户端。失败路径同样要 flush(例如工具错误)。
	e.flushUpdates(ctx)
	if err != nil {
		return nil, rpcError(err)
	}
	reason := res.StopReason
	if reason == "" {
		reason = "end_turn"
	}
	result := map[string]any{"stopReason": reason}
	// usage 是 ACP 之外的扩展字段:标准客户端会忽略它,ada_chat 用来显示
	// 缓存命中率与上下文占比。字段名用 camelCase,与 ACP 的 JSON 风格一致。
	if u := res.Usage; u != nil {
		usage := map[string]any{
			"inputTokens":   u.InputTokens,
			"outputTokens":  u.OutputTokens,
			"cacheRead":     u.CacheRead,
			"contextUsed":   u.ContextUsed,
			"contextWindow": u.ContextWindow,
		}
		if u.Model != "" {
			usage["model"] = u.Model
		}
		result["usage"] = usage
	}
	return result, nil
}

func (e *Endpoint) inject(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.SessionID == "" || strings.TrimSpace(p.Text) == "" {
		return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/inject 参数非法"}
	}
	if err := e.ctl.Inject(ctx, control.InjectRequest{SessionID: p.SessionID, Text: p.Text}); err != nil {
		return nil, rpcError(err)
	}
	return map[string]any{"injected": true}, nil
}

func (e *Endpoint) cancel(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.SessionID == "" {
		return nil, nil
	}
	_ = e.ctl.Cancel(ctx, p.SessionID)
	return nil, nil
}

// SetUpdates 注入 control/update 源;只能设置一次,重复调用忽略。
//
// 宿主应把 core/agent-control 发出的 control/update 事件转发到这个 channel。
func (e *Endpoint) SetUpdates(ch <-chan control.Update) {
	if e == nil || ch == nil || !e.claimSource() {
		return
	}
	// 外部 channel 只负责生产;入队仍走 e.queue,保证与 flush 屏障同一顺序。
	go func() {
		for {
			select {
			case <-e.stop:
				return
			case u, ok := <-ch:
				if !ok {
					return
				}
				e.enqueue(u)
			}
		}
	}()
}

// BindUpdates 订阅 kernel 的 control/update 事件并转发成 ACP session/update。
// Go 与 TS 控制实现都通过同一个事件名,因此 ACP 不关心控制层是哪种语言实现。
func (e *Endpoint) BindUpdates(ctx *kernel.Context) kernel.Dispose {
	if e == nil || ctx == nil || !e.claimSource() {
		return func(context.Context) error { return nil }
	}
	dispose := ctx.On(control.EventUpdate, func(_ context.Context, _ *kernel.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := coerceUpdate(args[0]); ok {
				e.enqueue(u)
			}
		}
		return nil, nil
	})
	return func(c context.Context) error { return dispose(c) }
}

// coerceUpdate 接受两种载荷:Go 控制层直接发的 control.Update,
// 以及 TS 控制层/策略插件经 ctx.emit 发的普通对象。
//
// 后者是必要的:JS 侧没有 Go 类型,emit 出来的是 map;不认它,
// 插件就只能放弃 control/update 这条通道(或让桥接层为它加一个专属模块)。
func coerceUpdate(v any) (control.Update, bool) {
	switch u := v.(type) {
	case control.Update:
		return u, true
	case map[string]any:
		out := control.Update{
			SessionID: stringOf(u["sessionId"]),
			TurnID:    stringOf(u["turnId"]),
			Kind:      stringOf(u["kind"]),
		}
		if out.Kind == "" {
			return control.Update{}, false
		}
		// data 可能是已编码的 JSON 字符串,也可能是对象:两种都归一成 RawMessage。
		switch d := u["data"].(type) {
		case nil:
		case string:
			if json.Valid([]byte(d)) {
				out.Data = json.RawMessage(d)
			}
		default:
			if b, err := json.Marshal(d); err == nil {
				out.Data = b
			}
		}
		return out, true
	default:
		return control.Update{}, false
	}
}

// stringOf 读一个可能为 nil 的字符串字段。
func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

// claimSource 保证同一个端点只有一个更新来源;重复设置会被忽略。
func (e *Endpoint) claimSource() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sourceSet {
		return false
	}
	e.sourceSet = true
	return true
}

// enqueue 非阻塞入队:慢客户端/积压时丢更新并计数,不阻塞控制层。
func (e *Endpoint) enqueue(u control.Update) {
	select {
	case e.queue <- queuedUpdate{update: u}:
	default:
		e.dropped.Add(1)
	}
}

// flushUpdates 等待此前入队的更新全部写出,用于保证 prompt 响应顺序。
func (e *Endpoint) flushUpdates(ctx context.Context) {
	if e == nil {
		return
	}
	done := make(chan struct{})
	select {
	case e.queue <- queuedUpdate{flush: done}:
	case <-ctx.Done():
		return
	case <-e.stop:
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	case <-e.stop:
	}
}

func (e *Endpoint) forwardUpdates() {
	ctx := e.conn.Context()
	for {
		select {
		case <-e.stop:
			e.drainFlushes()
			return
		case q := <-e.queue:
			if q.flush != nil {
				close(q.flush)
				continue
			}
			params := acpmap.SessionUpdate(q.update)
			if params == nil {
				continue
			}
			if err := e.conn.Notify(ctx, "session/update", params); err != nil {
				// 单条失败(典型是超过 maxLine)不应终止整条事件流;
				// 连接已关闭时才退出,其余错误继续处理后续更新。
				e.failed.Add(1)
				select {
				case <-e.conn.Done():
					e.drainFlushes()
					return
				default:
				}
			}
		}
	}
}

// drainFlushes 在转发器退出时释放仍在等待的屏障,避免 prompt 卡到超时。
func (e *Endpoint) drainFlushes() {
	for {
		select {
		case q := <-e.queue:
			if q.flush != nil {
				close(q.flush)
			}
		default:
			return
		}
	}
}

// listSessions 把 control 的会话表映射成 ACP session/list。
//
// cwd 是可选过滤条件;cursor 目前不分页(会话表由控制层一次给出)。
func (e *Endpoint) listSessions(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Cwd    string `json:"cwd,omitempty"`
		Cursor string `json:"cursor,omitempty"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: "session/list 参数非法"}
		}
	}
	list, err := e.ctl.List(ctx)
	if err != nil {
		return nil, rpcError(err)
	}
	sessions := make([]map[string]any, 0, len(list))
	for _, s := range list {
		if p.Cwd != "" && s.Cwd != "" && s.Cwd != p.Cwd {
			continue
		}
		entry := map[string]any{"sessionId": s.ID, "cwd": s.Cwd}
		if s.Title != "" {
			entry["title"] = s.Title
		}
		if !s.UpdatedAt.IsZero() {
			entry["updatedAt"] = s.UpdatedAt
		}
		sessions = append(sessions, entry)
	}
	return map[string]any{"sessions": sessions}, nil
}

func rpcError(err error) *jsonrpc2.Error {
	if err == nil {
		return nil
	}
	code := jsonrpc2.CodeInternalError
	if seamerr.Is(err, seamerr.ErrInvalid) {
		code = jsonrpc2.CodeInvalidParams
	}
	return &jsonrpc2.Error{Code: code, Message: err.Error()}
}
