// Package controlgo 是 control 的 Go 实现:把 agent.runner 与 approval 接到
// 语言中立的 control.Invoker 上。
//
// 它不导入具体 provider,只消费 seam;TS 实现则通过 bridge 提供同名的
// control 服务。两种实现不能同时装配(kernel 同名服务冲突)。
package controlgo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sort"
	"strings"
	"sync"
	"time"

	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/approval"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// PluginName 是插件 id。
const PluginName = "agent-control"

type managed struct {
	sess      session.Session
	createdAt time.Time
	updatedAt time.Time
	cwd       string
	cancel    context.CancelFunc
	seq       uint64
	// hostTurn 是当前 prompt 的宿主轮标识(PromptRequest.TurnID,
	// 批3):带 TurnID 的 inject 必须与它相等才落盘,防迟到注入
	// 串到下一轮。prompt 收尾时清掉。
	hostTurn string
	// injectKeys 是已落盘注入的幂等键集(批3):同 key 重试
	// 返回已注入不重复 append。injectKeyOrder 按落盘顺序排,
	// 超上限淘汰最旧(键只在当轮重试窗口内有意义)。
	injectKeys     map[string]bool
	injectKeyOrder []string
}

// metaSession 覆盖 Meta,用于 session/load 带 cwd 时重新绑定工作区。
// 其它方法全部委托给底层会话;事件、历史与取消语义不变。
type metaSession struct {
	session.Session
	meta session.Meta
}

func (s *metaSession) Meta() session.Meta { return s.meta }

// Service 是 Go 侧的控制层实现。
type Service struct {
	runner    seamagent.Runner
	approval  *approval.Registry
	workspace *workspace.Chain
	// subs 是子代理注册表(批3,可选):steer/stop/list 认它;
	// 缺席时三方法明示 Unimplemented,不假成功。
	subs *subagent.Registry
	bus  contract.Context

	mu       sync.Mutex
	sessions map[string]*managed
}

// New 构造控制层。
func New(runner seamagent.Runner, approvalReg *approval.Registry) *Service {
	return &Service{runner: runner, approval: approvalReg, sessions: make(map[string]*managed)}
}

// Invoke 实现 control.Invoker。
func (s *Service) Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case control.MethodHello:
		return s.hello(params)
	case control.MethodSessionCreate:
		return s.create(ctx, params)
	case control.MethodSessionLoad:
		return s.load(ctx, params)
	case control.MethodSessionList:
		return s.list()
	case control.MethodSessionPrompt:
		return s.prompt(ctx, params)
	case control.MethodSessionInject:
		return s.inject(ctx, params)
	case control.MethodSessionHistory:
		return s.history(ctx, params)
	case control.MethodSessionCancel:
		return s.cancel(params)
	case control.MethodSessionPermission:
		return s.permission(ctx, params)
	case control.MethodSessionClose:
		return s.close(params)
	case control.MethodSubagentSteer:
		return s.subagentSteer(params)
	case control.MethodSubagentStop:
		return s.subagentStop(params)
	case control.MethodSubagentList:
		return s.subagentList(params)
	default:
		return nil, control.Unimplemented("未知控制方法: " + method)
	}
}

// hello 返回 agent 侧的握手信息。
//
// 版本/提交由宿主层 rpc 应答填充(插件层不 import platform/version),
// 这里留空;能力表空表示「未枚举」,
// 宿主不应据此禁用方法——具体扩展仍由运行时的扩展协商决定。
func (s *Service) hello(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > 0 && string(raw) != "null" {
		var req control.HelloRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, control.Invalid("hello 参数非法: " + err.Error())
		}
	}
	return json.Marshal(control.HelloReply{Server: "ada"})
}

// validateModeProjection 校验宿主声明的模式投影:ExecMode/Kind
// 枚举外(含超长任意字符串)明示 Invalid 拒绝,不静默透出到
// Meta/ada:session.current();旧值 detail/quiet 归一。brief 只
// 做体积上限校验(防超大载荷),内容限长与 Kind 净化由
// BriefInfo.Clipped 收口丢弃,不因投影瑕疵拒绝整轮。返回归一
// 后的 execMode/kind(空=未声明)。
func validateModeProjection(execMode, kind string, brief *control.BriefInfo) (string, string, error) {
	mode := ""
	if execMode != "" {
		mode = control.NormalizeExecMode(execMode)
		if mode == "" {
			return "", "", control.Invalid("execMode 非法: " + clipForError(execMode) +
				"(只许 robot/agent,旧值 detail/quiet 归一)")
		}
	}
	normalizedKind := ""
	if kind != "" {
		normalizedKind = control.NormalizeKind(kind)
		if normalizedKind == "" {
			return "", "", control.Invalid("kind 非法: " + clipForError(kind) +
				"(只许 main/side/task)")
		}
	}
	if brief != nil {
		if len([]rune(brief.Goal)) > 2000 || len(brief.Deliverables) > 64 ||
			len(brief.Acceptance) > 64 || len(brief.Boundaries) > 64 ||
			len(brief.Decisions) > 64 || len(brief.Amendments) > 64 {
			return "", "", control.Invalid("brief 投影超限(goal ≤2000 字、条目/边界/需拍板/修订各 ≤64)")
		}
		for _, a := range brief.Amendments {
			if len([]rune(a.Text)) > 2000 || len([]rune(a.Reason)) > 2000 ||
				len([]rune(a.Rejected)) > 2000 || len([]rune(a.ID)) > 128 ||
				len([]rune(a.Supersedes)) > 128 || len([]rune(a.Section)) > 64 {
				return "", "", control.Invalid("brief 修订记录超限(text/reason/rejected ≤2000、id/supersedes ≤128、section ≤64 字)")
			}
		}
		for _, items := range [][]control.BriefItem{brief.Deliverables, brief.Acceptance} {
			for _, it := range items {
				if len([]rune(it.ID)) > 128 || len([]rune(it.Text)) > 2000 ||
					len([]rune(it.Kind)) > 64 {
					return "", "", control.Invalid("brief 条目超限(id ≤128、text ≤2000、kind ≤64 字)")
				}
			}
		}
		for _, list := range [][]string{brief.Boundaries, brief.Decisions} {
			for _, v := range list {
				if len([]rune(v)) > 2000 {
					return "", "", control.Invalid("brief 边界/需拍板条目超限(≤2000 字)")
				}
			}
		}
	}
	return mode, normalizedKind, nil
}

// clipForError 截断错误信息里回显的非法值,防超长字符串刷日志。
func clipForError(v string) string {
	r := []rune(v)
	if len(r) > 32 {
		return fmt.Sprintf("%q…", string(r[:32]))
	}
	return fmt.Sprintf("%q", v)
}

func (s *Service) create(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req control.CreateRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, control.Invalid("session.create 参数非法: " + err.Error())
	}
	mode, kind, verr := validateModeProjection(req.ExecMode, req.Kind, nil)
	if verr != nil {
		return nil, verr
	}
	if s.runner == nil {
		return nil, control.Unimplemented("没有 agent.runner")
	}
	// 模式投影(批 1)随创建落 Meta:ada:session.current() 只读透出,
	// 宿主未声明时为空不伪造;声明值已枚举校验归一。
	if req.TurnTokenBudget < 0 {
		return nil, control.Invalid("turnTokenBudget 不能为负数")
	}
	meta := session.Meta{Title: req.Title, ExecMode: mode, Kind: kind, TurnTokenBudget: req.TurnTokenBudget}
	if req.Cwd != "" {
		id, err := s.bindWorkspace(ctx, req.Cwd)
		if err != nil {
			return nil, err
		}
		meta.Workspace = id
	}
	sess, err := s.runner.Open(ctx, meta)
	if err != nil {
		return nil, control.Unavailable("创建会话失败: " + err.Error())
	}
	now := time.Now()
	m := &managed{sess: sess, createdAt: now, updatedAt: now, cwd: req.Cwd}
	s.mu.Lock()
	s.sessions[sess.ID()] = m
	s.mu.Unlock()
	return json.Marshal(s.info(sess.ID(), m))
}

func (s *Service) load(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req control.LoadRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return nil, control.Invalid("session.load 需要 sessionId")
	}
	m := s.getOrResume(ctx, req.SessionID)
	if m == nil {
		return nil, control.Invalid("会话不存在: " + req.SessionID)
	}
	if req.Cwd != "" {
		workspaceID, err := s.bindWorkspace(ctx, req.Cwd)
		if err != nil {
			return nil, err
		}
		if workspaceID != "" {
			s.mu.Lock()
			if m.cancel != nil {
				s.mu.Unlock()
				return nil, control.Invalid("会话正在运行,不能通过 session.load 切换 cwd")
			}
			if m.sess != nil {
				m.sess = rebindWorkspace(m.sess, workspaceID)
			}
			m.cwd = req.Cwd
			m.updatedAt = time.Now()
			s.mu.Unlock()
		}
	}
	info := s.info(req.SessionID, m)
	if !req.History {
		// 旧语义(RPC session/load):只返回会话;历史由 session.history 单独拿。
		return json.Marshal(info)
	}
	updates, err := s.updates(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(control.LoadReply{Session: info, Updates: updates})
}

// withModeProjection 把本轮模式投影(批 1)覆盖进会话 meta(同
// rebindWorkspace 的包装口径,不改 provider 持久化 meta;进程重启后
// 由下一轮 prompt 重新声明)。brief 写入前限长收口。
func withModeProjection(sess session.Session, req control.PromptRequest) session.Session {
	if sess == nil {
		return sess
	}
	meta := sess.Meta()
	meta.ExecMode = req.ExecMode
	meta.Kind = req.Kind
	meta.Brief = briefInfoOf(req.Brief).Clipped()
	// 预算投影指针语义:未声明(nil)保留已有 Meta 值(旧宿主
	// 只声明模式时不把创建期预算清掉),显式声明(含 0=不限)
	// 整份以本轮为准不串轮。
	if req.TurnTokenBudget != nil {
		meta.TurnTokenBudget = *req.TurnTokenBudget
	}
	// 逐轮刷新不能逐轮叠一层包装:已有 metaSession 时直接换它的
	// meta(Workspace 等既有覆盖已在上面复制的 meta 里)。
	if wrapped, ok := sess.(*metaSession); ok {
		return &metaSession{Session: wrapped.Session, meta: meta}
	}
	return &metaSession{Session: sess, meta: meta}
}

// briefInfoOf 把 control 层契约投影折成 session seam 形状;nil 返回
// nil(Clipped 对 nil 安全)。
func briefInfoOf(b *control.BriefInfo) *session.BriefInfo {
	if b == nil {
		return nil
	}
	out := &session.BriefInfo{Goal: b.Goal, Kind: b.Kind,
		Boundaries: b.Boundaries, Decisions: b.Decisions}
	for _, it := range b.Deliverables {
		out.Deliverables = append(out.Deliverables, session.BriefItem{ID: it.ID, Text: it.Text, Kind: it.Kind, SupersededBy: it.SupersededBy})
	}
	for _, it := range b.Acceptance {
		out.Acceptance = append(out.Acceptance, session.BriefItem{ID: it.ID, Text: it.Text, Kind: it.Kind, SupersededBy: it.SupersededBy})
	}
	for _, a := range b.Amendments {
		out.Amendments = append(out.Amendments, session.BriefAmendment{
			ID: a.ID, Section: a.Section, Text: a.Text, Supersedes: a.Supersedes,
			Reason: a.Reason, RunID: a.RunID, Rejected: a.Rejected,
		})
	}
	return out
}

// rebindWorkspace 复制当前 meta 并覆盖 Workspace;不改底层 provider 的持久化 meta。
func rebindWorkspace(sess session.Session, id string) session.Session {
	meta := sess.Meta()
	if meta.Workspace == id {
		return sess
	}
	meta.Workspace = id
	return &metaSession{Session: sess, meta: meta}
}

// bindWorkspace 把控制请求里的 cwd 映射到已配置工作区。
//
// 没有 workspace 服务或 provider 时保持 provider 的默认根(旧 preset 不受影响);
// 有 provider 但 cwd 不在任何工作区根下时拒绝创建,避免会话悄悄编辑另一个目录。
func (s *Service) bindWorkspace(ctx context.Context, cwd string) (string, error) {
	if s.workspace == nil || cwd == "" {
		return "", nil
	}
	svc, err := s.workspace.Get()
	if err != nil {
		return "", nil
	}
	loc, ok := svc.(workspace.Locator)
	if !ok {
		return "", nil
	}
	info, found, err := loc.Locate(ctx, cwd)
	if err != nil {
		return "", control.Invalid("定位 cwd 工作区失败: " + err.Error())
	}
	if !found {
		return "", control.Invalid("cwd 不属于任何已配置工作区: " + cwd)
	}
	return string(info.ID), nil
}

// getOrResume 返回内存表里的会话;不在表里时让 runner 按 id 从持久化恢复
// 并登记。load/prompt/inject/history 共用:桌面进程创建的会话被另一个客户端
// 进程(聚合网关子 agent)继续时,那个进程的内存表里没有它,只认内存表会误报
// 「会话不存在」——会话明明已落盘。恢复失败返回 nil,调用方报不存在。
func (s *Service) getOrResume(ctx context.Context, id string) *managed {
	s.mu.Lock()
	m := s.sessions[id]
	s.mu.Unlock()
	if m != nil {
		return m
	}
	return s.resume(ctx, id)
}

// resume 让 runner 按 id 恢复会话并登记;不实现 Resumer 或恢复失败都返回 nil。
func (s *Service) resume(ctx context.Context, id string) *managed {
	r, ok := s.runner.(seamagent.Resumer)
	if !ok {
		return nil
	}
	sess, err := r.Resume(ctx, id)
	if err != nil {
		return nil
	}
	now := time.Now()
	m := &managed{sess: sess, createdAt: now, updatedAt: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.sessions[id]; ok {
		return existing
	}
	s.sessions[id] = m
	return m
}

// history 返回会话的既有事件,投影成控制层更新;顺序与存储一致。
func (s *Service) history(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return nil, control.Invalid("session.history 需要 sessionId")
	}
	out, err := s.updates(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// updates 把会话既有事件投影成控制层更新;session.load(history=true) 与
// session.history 共用,保证「回放」和「单独取历史」看到同一份内容。
func (s *Service) updates(ctx context.Context, id string) ([]control.Update, error) {
	m := s.getOrResume(ctx, id)
	sess := s.sessOf(m)
	if sess == nil {
		return nil, control.Invalid("会话不存在: " + id)
	}
	events, err := sess.Events(0, 0)
	if err != nil {
		return nil, control.Unavailable("读取会话历史失败: " + err.Error())
	}
	out := make([]control.Update, 0, len(events))
	for _, ev := range events {
		out = append(out, control.Update{
			SessionID: id, TurnID: ev.TurnID, Kind: ev.Type, Source: ev.Source, Data: ev.Data,
		})
	}
	return out, nil
}

func (s *Service) list() (json.RawMessage, error) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.sessions))
	for id := range s.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]control.SessionInfo, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.infoLocked(id, s.sessions[id]))
	}
	s.mu.Unlock()
	return json.Marshal(out)
}

func (s *Service) inject(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req control.InjectRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" || strings.TrimSpace(req.Text) == "" {
		return nil, control.Invalid("session.inject 需要 sessionId 与 text")
	}
	m := s.getOrResume(ctx, req.SessionID)
	// sess/cancel/hostTurn 锁内快照:与 prompt 的投影刷新赋值
	// 互斥,不竞态。turn 核对与幂等判定也在锁内定版(批3):
	// 核对通过后即使本轮随即结束,注入事件的 TurnID 仍是目标
	// 轮的 agent turn,不会被下一轮当作自己的上下文误读顺序
	// 之外再串轮——落盘前复核见下方 append 前。
	s.mu.Lock()
	var sess session.Session
	running := false
	hostTurn := ""
	duplicate := false
	if m != nil {
		sess, running, hostTurn = m.sess, m.cancel != nil, m.hostTurn
		duplicate = req.IdempotencyKey != "" && m.injectKeys[req.IdempotencyKey]
	}
	s.mu.Unlock()
	if sess == nil {
		return nil, control.Invalid("会话不存在: " + req.SessionID)
	}
	if duplicate {
		// 同幂等键已落盘:歧义重试直接报已注入,不重复 append。
		return json.Marshal(map[string]any{"injected": true, "duplicate": true})
	}
	if !running {
		return nil, control.Invalid("会话没有进行中的 prompt")
	}
	if req.TurnID != "" && req.TurnID != hostTurn {
		return nil, control.Invalid("目标轮次已结束，不注入到其它轮次")
	}
	turn := sess.Turn()
	// 极简 runner 可能没有写 turn/start；注入只需要在下一步被 render 读到，
	// TurnID 为空不影响 agent-loop 按事件顺序组装。
	msg := llm.Message{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: req.Text}}}
	data, err := json.Marshal(msg)
	if err != nil {
		return nil, control.Invalid("session.inject 编码失败: " + err.Error())
	}
	// 落盘前复核(批3 TOCTOU 收口):组装 data 期间本轮可能已
	// 结束、下一轮已开始——带 TurnID 的注入再核对一次当前轮
	// 身份,不等就拒绝,绝不落到下一轮。幂等键同时复核,防
	// 两条同 key 并发都通过首检重复 append。
	s.mu.Lock()
	if req.IdempotencyKey != "" && m.injectKeys[req.IdempotencyKey] {
		s.mu.Unlock()
		return json.Marshal(map[string]any{"injected": true, "duplicate": true})
	}
	if req.TurnID != "" && (m.cancel == nil || m.hostTurn != req.TurnID) {
		s.mu.Unlock()
		return nil, control.Invalid("目标轮次已结束，不注入到其它轮次")
	}
	if _, err := sess.Append(session.Event{
		Type: session.TypeUserMessage, TurnID: turn.ID, Data: data, Source: "control.inject",
	}); err != nil {
		s.mu.Unlock()
		return nil, control.Unavailable("写入注入上下文失败: " + err.Error())
	}
	if req.IdempotencyKey != "" {
		if m.injectKeys == nil {
			m.injectKeys = map[string]bool{}
		}
		m.injectKeys[req.IdempotencyKey] = true
		m.injectKeyOrder = append(m.injectKeyOrder, req.IdempotencyKey)
		for len(m.injectKeyOrder) > 256 {
			delete(m.injectKeys, m.injectKeyOrder[0])
			m.injectKeyOrder = m.injectKeyOrder[1:]
		}
	}
	s.mu.Unlock()
	return json.Marshal(map[string]any{"injected": true, "turnId": turn.ID})
}

// appendLeading 把开场上下文写成 user 事件,排在问题之前。
//
// TurnID 留空:这些事件落在 turn/start 之前,render 只按事件 seq 还原消息,
// 不依赖 TurnID;会话事件类型仍是 user/message,因此对模型可见。
func appendLeading(sess session.Session, items []control.PromptLeading) error {
	for _, it := range items {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		msg := llm.Message{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
		data, err := json.Marshal(msg)
		if err != nil {
			return control.Invalid("开场上下文编码失败: " + err.Error())
		}
		source := strings.TrimSpace(it.Source)
		if source == "" {
			source = "control.leading"
		} else {
			source = "control.leading:" + source
		}
		if _, err := sess.Append(session.Event{
			Type: session.TypeUserMessage, Data: data, Source: source,
		}); err != nil {
			return control.Unavailable("写入开场上下文失败: " + err.Error())
		}
	}
	return nil
}

func (s *Service) prompt(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req control.PromptRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return nil, control.Invalid("session.prompt 需要 sessionId")
	}
	if req.Text == "" && len(req.Images) == 0 {
		return nil, control.Invalid("session.prompt 需要 text 或 image")
	}
	// 模式投影先校验再动会话:非法枚举明示拒绝,整轮不执行、
	// 不污染 Meta;归一值回填 req 供下方刷新。
	mode, kind, verr := validateModeProjection(req.ExecMode, req.Kind, req.Brief)
	if verr != nil {
		return nil, verr
	}
	if req.TurnTokenBudget != nil && *req.TurnTokenBudget < 0 {
		return nil, control.Invalid("turnTokenBudget 不能为负数")
	}
	req.ExecMode, req.Kind = mode, kind
	m := s.getOrResume(ctx, req.SessionID)
	if m == nil {
		return nil, control.Invalid("会话不存在: " + req.SessionID)
	}
	if s.runner == nil {
		return nil, control.Unimplemented("没有 agent.runner")
	}
	if len(req.Images) > 0 {
		if _, ok := s.runner.(seamagent.ImageRunner); !ok {
			return nil, control.Unimplemented("当前 agent 不支持图片输入")
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if m.cancel != nil {
		// 同一会话同时只允许一轮;并发 prompt 会让事件、取消与历史互相踩踏。
		s.mu.Unlock()
		cancel()
		return nil, control.Invalid("会话已有进行中的 prompt: " + req.SessionID)
	}
	m.seq++
	seq := m.seq
	m.cancel = cancel
	m.hostTurn = req.TurnID
	m.updatedAt = time.Now()
	// 本轮模式投影(批 1)在 Run 之前刷新到会话 Meta:工具调用里
	// ada:session.current() 读到的就是本轮模式与契约。声明了任一
	// 字段即整份以本轮为准(Brief 缺省=本轮无契约,清上一轮不串轮);
	// 全缺省(旧宿主/直连客户端)保留已有投影。赋值必须在锁内:
	// list/load/info/inject/updates 并发读 m.sess,锁外赋值竞态。
	// 本轮后续一律用锁内快照 sess,不再回读 m.sess。
	if req.ExecMode != "" || req.Kind != "" || req.Brief != nil || req.TurnTokenBudget != nil {
		m.sess = withModeProjection(m.sess, req)
	}
	sess := m.sess
	s.mu.Unlock()

	// 开场上下文必须在 Run 之前写:agent-loop 在 Run 一开始就追加 user 问题,
	// 而会话是 append-only——写晚了就只能排在问题之后(session.inject 就是这样)。
	// 写入失败就整轮失败:顺序与本轮起点已经破坏,静默降级会让模型拿到错的历史。
	if lerr := appendLeading(sess, req.Leading); lerr != nil {
		cancel()
		s.mu.Lock()
		if m.seq == seq {
			m.cancel = nil
			m.hostTurn = ""
		}
		m.updatedAt = time.Now()
		s.mu.Unlock()
		return nil, lerr
	}

	// 本轮更新分两路进入 out:session 事件(工具/消息)与 agent/delta(token 增量)。
	// 只有一个 forwarder 往总线写,保证 control/update 顺序稳定。
	emitCtx := context.WithoutCancel(ctx)
	out := make(chan control.Update, 256)
	forwardDone := make(chan struct{})
	go func() {
		defer close(forwardDone)
		for u := range out {
			s.emitUpdate(emitCtx, u)
		}
	}()

	type streamKey struct{ turnID, stepID string }
	var (
		streamMu sync.Mutex
		streamed = make(map[streamKey]bool)
	)
	// assistantStreamed 判断 assistant/message 是否已有 token 增量:
	// 有则跳过整条消息,避免客户端重复显示同一段文本。
	assistantStreamed := func(ev session.Event) bool {
		if ev.Type != session.TypeAssistantMessage {
			return false
		}
		streamMu.Lock()
		skip := streamed[streamKey{ev.TurnID, ev.StepID}]
		streamMu.Unlock()
		return skip
	}

	var updates <-chan session.Event
	var dispose contract.Dispose
	if s.bus != nil && sess != nil {
		from := uint64(1)
		if events, eerr := sess.Events(0, 0); eerr == nil && len(events) > 0 {
			from = events[len(events)-1].Seq + 1
		}
		updates, dispose = sess.Subscribe(from)
	}
	stop := make(chan struct{})
	sessionDone := make(chan struct{})
	if updates != nil {
		go func() {
			defer close(sessionDone)
			push := func(ev session.Event) {
				if assistantStreamed(ev) {
					return
				}
				out <- control.Update{
					SessionID: req.SessionID, TurnID: ev.TurnID, Kind: ev.Type, Source: ev.Source, Data: ev.Data,
				}
			}
			for {
				select {
				case ev, ok := <-updates:
					if !ok {
						return
					}
					push(ev)
				case <-stop:
					// Run 已返回,把订阅队列里剩余的事件排空后退出。
					for {
						select {
						case ev, ok := <-updates:
							if !ok {
								return
							}
							push(ev)
						default:
							return
						}
					}
				}
			}
		}()
	}

	var disposeDelta contract.Dispose
	if s.bus != nil {
		disposeDelta = s.bus.On(seamagent.EventDelta, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			d, ok := args[0].(seamagent.DeltaEvent)
			if !ok || d.SessionID != req.SessionID || d.Text == "" {
				return nil, nil
			}
			kind := ""
			switch d.Kind {
			case string(llm.DeltaText):
				kind = control.UpdateAssistantDelta
			case string(llm.DeltaReasoning):
				kind = control.UpdateAssistantReasoning
			default:
				return nil, nil
			}
			if kind == control.UpdateAssistantDelta {
				// 只有正文增量会抑制整段 assistant/message;推理段不能。
				streamMu.Lock()
				streamed[streamKey{d.TurnID, d.StepID}] = true
				streamMu.Unlock()
			}
			data, _ := json.Marshal(map[string]string{"text": d.Text})
			out <- control.Update{
				SessionID: d.SessionID, TurnID: d.TurnID, Kind: kind, Data: data,
			}
			return nil, nil
		})
	}

	// 用量快照:每次模型调用后转发一次,宿主据此实时刷新输入框下方的用量行。
	// 它不是本轮结果,失败/取消时最终值仍由 TurnResult.Usage 覆盖。
	var disposeUsage contract.Dispose
	if s.bus != nil {
		disposeUsage = s.bus.On(seamagent.EventUsage, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			ev, ok := args[0].(seamagent.UsageEvent)
			if !ok || ev.SessionID != req.SessionID {
				return nil, nil
			}
			data, _ := json.Marshal(control.TurnUsage{
				InputTokens: ev.Usage.InputTokens, OutputTokens: ev.Usage.OutputTokens, ReasoningTokens: ev.Usage.ReasoningTokens,
				CacheRead: ev.Usage.CacheRead, ContextUsed: ev.ContextUsed,
				LastInputTokens: ev.LastInputTokens, LastCacheRead: ev.LastCacheRead,
				ContextWindow: ev.ContextWindow, Model: ev.Model,
			})
			out <- control.Update{SessionID: ev.SessionID, TurnID: ev.TurnID, Kind: control.UpdateUsage, Data: data}
			return nil, nil
		})
	}

	// 自动压缩完成上报:宿主据此清记忆注入哈希、下一轮重注入常驻
	// 记忆三块(早期块已被折叠)。与 delta/usage 同为观察转发。
	var disposeCompacted contract.Dispose
	if s.bus != nil {
		disposeCompacted = s.bus.On(seamagent.EventCompacted, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			ev, ok := args[0].(seamagent.CompactedEvent)
			if !ok || ev.SessionID != req.SessionID {
				return nil, nil
			}
			data, _ := json.Marshal(map[string]uint64{"upTo": ev.UpTo})
			out <- control.Update{SessionID: ev.SessionID, Kind: control.UpdateCompacted, Data: data}
			return nil, nil
		})
	}

	var res seamagent.Result
	var err error
	if meta := sess.Meta(); meta.Depth > 0 {
		// 子会话续聊(桌面抽屉直发):按创建/续派时落盘的档案范围
		// 续跑,不因续聊放宽工具面。旧子会话无范围记录时明示拒绝,
		// 指引在父会话续派(范围按档案重施并补写记录)。
		scope, ok := latestScopeRecord(sess)
		if !ok {
			err = control.Invalid("该子会话没有档案范围记录(旧版本创建),不能在此直发续聊;请在父会话让机器人续派同一子会话(childSessionId=" + req.SessionID + "),之后即可在此继续")
		} else if scoped, ok := s.runner.(seamagent.ScopedRunner); !ok {
			err = control.Unimplemented("当前 agent 不支持按范围续跑子会话")
		} else if len(req.Images) > 0 {
			err = control.Invalid("子会话续聊暂不支持图片")
		} else {
			maxSteps := scope.MaxSteps
			if maxSteps == 0 {
				maxSteps = 120
			}
			res, err = scoped.RunScoped(runCtx, sess, req.Text, seamagent.RunOptions{
				Model: scope.Model, PromptSuffix: scope.PromptSuffix,
				Tools: scope.Tools, MaxSteps: maxSteps,
			})
		}
	} else if len(req.Images) > 0 {
		imgs := make([]seamagent.Image, 0, len(req.Images))
		for _, img := range req.Images {
			imgs = append(imgs, seamagent.Image{MimeType: img.MimeType, Data: img.Data})
		}
		res, err = s.runner.(seamagent.ImageRunner).RunImages(runCtx, sess, req.Text, imgs)
	} else {
		res, err = s.runner.Run(runCtx, sess, req.Text)
	}
	cancel()
	if updates != nil {
		close(stop)
		<-sessionDone
	}
	if disposeDelta != nil {
		_ = disposeDelta(context.Background())
	}
	if disposeUsage != nil {
		_ = disposeUsage(context.Background())
	}
	if disposeCompacted != nil {
		_ = disposeCompacted(context.Background())
	}
	close(out)
	<-forwardDone
	if dispose != nil {
		_ = dispose(context.Background())
	}
	s.mu.Lock()
	if m.seq == seq {
		m.cancel = nil
		m.hostTurn = ""
	}
	m.updatedAt = time.Now()
	s.mu.Unlock()
	if err != nil {
		// 用户取消不是失败:返回 cancelled,协议适配器据此回 RPC stopReason。
		if errors.Is(err, context.Canceled) || seamerr.Is(err, seamerr.ErrCanceled) {
			return json.Marshal(control.TurnResult{ID: res.TurnID, StopReason: "cancelled", Usage: turnUsageOf(res)})
		}
		return nil, control.Unavailable("prompt 失败: " + err.Error())
	}
	return json.Marshal(control.TurnResult{ID: res.TurnID, Text: res.Text, StopReason: "end_turn", Usage: turnUsageOf(res)})
}

// latestScopeRecord 取子会话最近一条档案范围事件。
func latestScopeRecord(sess session.Session) (subagent.ScopeRecord, bool) {
	evs, err := sess.Events(0, 0)
	if err != nil {
		return subagent.ScopeRecord{}, false
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type != subagent.ScopeEventType {
			continue
		}
		var rec subagent.ScopeRecord
		if json.Unmarshal(evs[i].Data, &rec) == nil {
			return rec, true
		}
	}
	return subagent.ScopeRecord{}, false
}

// turnUsageOf 把 runner 的用量折成控制层类型;没有用量(全 0 且无模型)时返回 nil,
// 让客户端区分「供应商没报」而不是把 0 显示成 0%。
func turnUsageOf(res seamagent.Result) *control.TurnUsage {
	if res.Usage.InputTokens == 0 && res.Usage.OutputTokens == 0 && res.Usage.CacheRead == 0 &&
		res.ContextWindow == 0 && res.Model == "" {
		return nil
	}
	return &control.TurnUsage{
		InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, ReasoningTokens: res.Usage.ReasoningTokens,
		CacheRead: res.Usage.CacheRead, ContextUsed: res.ContextUsed,
		LastInputTokens: res.LastInputTokens, LastCacheRead: res.LastCacheRead,
		ContextWindow: res.ContextWindow, Model: res.Model,
	}
}

// emitUpdate 把一条控制更新广播到总线;输出顺序由调用方保证。
func (s *Service) emitUpdate(ctx context.Context, u control.Update) {
	if s.bus == nil {
		return
	}
	s.bus.EmitContext(ctx, control.EventUpdate, u)
}

func (s *Service) cancel(raw json.RawMessage) (json.RawMessage, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return nil, control.Invalid("session.cancel 需要 sessionId")
	}
	s.mu.Lock()
	m := s.sessions[req.SessionID]
	cancelled := m != nil && m.cancel != nil
	if cancelled {
		m.cancel()
	}
	s.mu.Unlock()
	return json.Marshal(control.CancelReply{Cancelled: cancelled})
}

func (s *Service) permission(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req control.PermissionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, control.Invalid("session.permission 参数非法: " + err.Error())
	}
	if s.approval == nil {
		return nil, control.Unimplemented("没有 approval 服务")
	}
	details := map[string]any{"sessionId": req.SessionID}
	if req.ToolCallID != "" {
		details["toolCallId"] = req.ToolCallID
	}
	decision, err := approval.Ask(ctx, s.approval, req.Backend, approval.Request{
		Source: "control", Op: req.Tool, Target: req.Title, Reason: req.Detail,
		Details: details,
	})
	if err != nil {
		return nil, control.Denied("权限请求失败: " + err.Error())
	}
	out := control.PermissionDecision{OptionID: control.OptionRejectOnce}
	if decision.Allow {
		out.OptionID = control.OptionAllowOnce
		for _, o := range req.Options {
			if optionAllows(o) {
				out.OptionID = o.ID
				break
			}
		}
	}
	return json.Marshal(out)
}

// optionAllows 判断选项是否表示放行;Kind 缺失时回退到 ID。
func optionAllows(o control.PermissionOption) bool {
	switch o.Kind {
	case control.OptionAllowOnce, control.OptionAllowAlways:
		return true
	}
	switch o.ID {
	case control.OptionAllowOnce, control.OptionAllowAlways:
		return true
	}
	return false
}

func (s *Service) close(raw json.RawMessage) (json.RawMessage, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return nil, control.Invalid("session.close 需要 sessionId")
	}
	s.mu.Lock()
	m := s.sessions[req.SessionID]
	delete(s.sessions, req.SessionID)
	if m != nil && m.cancel != nil {
		m.cancel()
	}
	s.mu.Unlock()
	return json.RawMessage(`{}`), nil
}

// sessOf 锁内快照 managed.sess:prompt/load 的投影刷新赋值与
// 并发读(list/info/inject/updates)互斥,不竞态。m 为 nil 返回 nil。
func (s *Service) sessOf(m *managed) session.Session {
	if m == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return m.sess
}

// info 锁内读 managed 快照拼会话信息;调用方已持锁时用 infoLocked。
func (s *Service) info(id string, m *managed) control.SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.infoLocked(id, m)
}

// infoLocked 同 info,调用方持 s.mu。模式投影透出前枚举净化:
// Meta 里的非法/旧值不原样透出(旧值归一,未知丢弃)。
func (s *Service) infoLocked(id string, m *managed) control.SessionInfo {
	title := ""
	info := control.SessionInfo{ID: id}
	if m != nil && m.sess != nil {
		meta := m.sess.Meta()
		title = meta.Title
		// 模式投影(批 1)随会话信息透出:与聚合网关填写的同名字段
		// 同口径,直连 agent 的 session.list/load 也能按模式分流。
		info.Kind = control.NormalizeKind(meta.Kind)
		info.ExecMode = control.NormalizeExecMode(meta.ExecMode)
	}
	info.Title = title
	if m != nil {
		info.Cwd = m.cwd
		info.CreatedAt = m.createdAt
		info.UpdatedAt = m.updatedAt
	}
	return info
}

// subagentSteer 给运行中/排队子代理发消息(批3):送达状态
// 原样回宿主,已结束/未登记明示拒绝,不假成功。
func (s *Service) subagentSteer(raw json.RawMessage) (json.RawMessage, error) {
	var req control.SubagentSteerRequest
	if err := json.Unmarshal(raw, &req); err != nil ||
		(req.HandleID == "" && req.ChildSessionID == "") || strings.TrimSpace(req.Text) == "" {
		return nil, control.Invalid("subagent.steer 需要 handleId/childSessionId 与 text")
	}
	if s.subs == nil {
		return nil, control.Unimplemented("没有 subagent 服务,不能 steer 子代理")
	}
	delivery, err := s.subs.Steer(req.HandleID, req.ChildSessionID, req.Text)
	if err != nil {
		return nil, control.Invalid(err.Error())
	}
	return json.Marshal(control.SubagentSteerReply{Delivery: string(delivery)})
}

// subagentStop 单独停止一条运行中子代理(批3)。
//
// 注册表只登记派发轮(同步/异步):弹窗续聊轮是宿主直发
// 子会话的 prompt,不经派发登记,注册表里没有它——只查
// 注册表会让续聊轮点停止无效(工具照跑到超时)。注册表
// 未命中时按 childSessionId 兜底取消该子会话当前轮:
// 只认子会话(有父/深度>0),不许借 stop 停主会话轮次;
// 取消经轮次 ctx 传播到工具,挂死工具随之杀进程树。
func (s *Service) subagentStop(raw json.RawMessage) (json.RawMessage, error) {
	var req control.SubagentStopRequest
	if err := json.Unmarshal(raw, &req); err != nil ||
		(req.HandleID == "" && req.ChildSessionID == "") {
		return nil, control.Invalid("subagent.stop 需要 handleId/childSessionId")
	}
	stopped := false
	if s.subs != nil {
		stopped = s.subs.Stop(req.HandleID, req.ChildSessionID)
	}
	if !stopped && req.ChildSessionID != "" {
		s.mu.Lock()
		if m := s.sessions[req.ChildSessionID]; m != nil && m.cancel != nil && m.sess != nil {
			if meta := m.sess.Meta(); meta.Parent != "" || meta.Depth > 0 {
				m.cancel()
				stopped = true
			}
		}
		s.mu.Unlock()
	}
	if s.subs == nil && !stopped {
		return nil, control.Unimplemented("没有 subagent 服务,不能停子代理")
	}
	return json.Marshal(control.SubagentStopReply{Stopped: stopped})
}

// subagentList 列活跃子代理注册表(批3)。
func (s *Service) subagentList(raw json.RawMessage) (json.RawMessage, error) {
	var req control.SubagentListRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, control.Invalid("subagent.list 参数非法: " + err.Error())
		}
	}
	if s.subs == nil {
		return nil, control.Unimplemented("没有 subagent 服务")
	}
	reply := control.SubagentListReply{Runs: []control.SubagentRunInfo{}}
	for _, info := range s.subs.Active(req.ParentSessionID) {
		reply.Runs = append(reply.Runs, control.SubagentRunInfo{
			HandleID: info.HandleID, ParentSessionID: info.ParentSessionID,
			ChildSessionID: info.ChildSessionID, Agent: info.Agent,
			Description: info.Description, Async: info.Async,
			State: info.State, StartedAt: info.StartedAt,
		})
	}
	return json.Marshal(reply)
}

// onToolProgress 把工具执行中的进度转成控制层更新。
//
// 只转发属于「正在跑的那一轮」的会话:工具可能被后台调用或已结束的轮次触发,
// 这些更新没有客户端可收。例外是异步子代理(批3):父轮收尾后它
// 还在后台跑,进度与完成回送必须送达,details 带 async 标记
// 识别;宿主侧只认已有 async 卡片,不复活已收尾轮次的其它更新。
// 进度是观察数据,不改变工具结果。
func (s *Service) onToolProgress(ctx context.Context, _ contract.Context, args []any) (any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	p, ok := args[0].(tools.Progress)
	if !ok || p.Call.SessionID == "" || p.Call.ID == "" {
		return nil, nil
	}
	s.mu.Lock()
	m := s.sessions[p.Call.SessionID]
	running := m != nil && m.cancel != nil
	known := m != nil
	s.mu.Unlock()
	if !running && !(known && isAsyncSubagentProgress(p.Details)) {
		return nil, nil
	}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, nil
	}
	s.emitUpdate(ctx, control.Update{
		SessionID: p.Call.SessionID, TurnID: p.Call.TurnID,
		Kind: control.UpdateToolProgress, Data: data,
	})
	return nil, nil
}

// isAsyncSubagentProgress 判定进度 details 是否异步子代理
// 快照/完成回送(hostmod 写入 async=true)。
func isAsyncSubagentProgress(details json.RawMessage) bool {
	var d struct {
		Subagent struct {
			Async bool `json:"async"`
		} `json:"subagent"`
	}
	return json.Unmarshal(details, &d) == nil && d.Subagent.Async
}

// Plugin 返回 Go 控制层插件。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		runner, err := contract.Service[seamagent.Runner](ctx, "agent.runner")
		if err != nil {
			return nil, err
		}
		var approvalReg *approval.Registry
		if v, ok := ctx.TryService("approval"); ok {
			approvalReg, _ = v.(*approval.Registry)
		}
		svc := New(runner, approvalReg)
		svc.bus = ctx
		if v, ok := ctx.TryService(workspace.ServiceName); ok {
			svc.workspace, _ = v.(*workspace.Chain)
		}
		if v, ok := ctx.TryService(subagent.ServiceName); ok {
			svc.subs, _ = v.(*subagent.Registry)
		}
		_, err = ctx.Provide(control.ServiceName, svc, contract.WithVersion(1), contract.WithKind("object"))
		if err != nil {
			return nil, err
		}
		// 工具进度是工具 seam 的观察事件;在这里翻译成控制层更新,协议适配器
		// 才能把它当作 tool_call_update 推给客户端。
		dispose := ctx.On(tools.EventProgress, svc.onToolProgress)
		return func(c context.Context) error { return dispose(c) }, nil
	}).WithInject("agent.runner").WithOptional("approval", workspace.ServiceName, subagent.ServiceName).WithProvide(control.ServiceName)
}

// 编译期确认实现。
var _ control.Invoker = (*Service)(nil)

// String 便于诊断。
func (s *Service) String() string {
	s.mu.Lock()
	n := len(s.sessions)
	s.mu.Unlock()
	return fmt.Sprintf("control-go(%d sessions)", n)
}
