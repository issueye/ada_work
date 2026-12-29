package bot

// supervisor 对「一个 agent 进程」的传输抽象。自研 RPC 是唯一实现(ADR 0026);
// interface 保留是为了让 supervisor 的测试可以替换成假实现,不直接耦合具体客户端。

import (
	"context"
	"io"
	"strconv"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

// engine 是 supervisor 使用的客户端接口;类型都来自共享 client/seam/control,
// 不再有旧协议的形状。
type engine interface {
	Initialize(ctx context.Context) (*client.Capabilities, error)
	// NewSession/PromptWithImages 带模式感知只读投影(批 1):创建时
	// 声明 execMode/kind,逐轮声明整份投影(含 brief),agent 侧
	// ada:session.current() 只读透出。
	NewSession(ctx context.Context, cwd, execMode, kind string) (string, error)
	LoadSession(ctx context.Context, sessionID, cwd string) error
	ListSessions(ctx context.Context, cwd string) ([]control.SessionInfo, error)
	// PromptWithImages 的 turn 是宿主轮标识(批3):随 prompt
	// 声明给 agent,带轮注入据此核对不串轮。0 表示未声明
	// (子会话续聊/收尾轮)。
	PromptWithImages(ctx context.Context, sessionID, text string, images []client.Image, proj app.ModeProjection, turn int) (client.TurnResult, error)
	Inject(ctx context.Context, sessionID, text string) error
	// InjectTurn 带目标轮标识与幂等键注入(批3)。
	InjectTurn(ctx context.Context, sessionID, text string, turn int, key string) error
	Cancel(ctx context.Context, sessionID string) error
	// SteerSubagent/StopSubagent 是批3 运行中子代理通道:
	// 按句柄(派发工具调用 id)或子会话 id 寻址。
	SteerSubagent(ctx context.Context, handleID, childSessionID, text string) (string, error)
	StopSubagent(ctx context.Context, handleID, childSessionID string) (bool, error)
	// PluginHealth 拉这个 agent 进程的插件健康快照(plugin.health)。
	PluginHealth(ctx context.Context) (control.PluginHealthReply, error)
	Handle(method string, h client.Handler)
	OnUpdate(fn func(control.Update))
	Done() <-chan struct{}
	Close() error
}

// newEngine 建客户端。协议唯一(自研 RPC)。hello 扩展声明由登记表
// 生成(见 hello_registry.go 的 desktopHello),不在这里手写。

func newEngine(r io.Reader, w io.WriteCloser) engine {
	return &rpcEngine{cli: client.New(r, w, client.Options{Name: "ada_chat", Hello: desktopHello})}
}

// rpcEngine 把共享 client 适配成 engine:类型转换与事件/反向请求注册。
type rpcEngine struct {
	cli *client.Client
}

func (e *rpcEngine) Initialize(ctx context.Context) (*client.Capabilities, error) {
	rep, err := e.cli.Hello(ctx)
	if err != nil {
		return nil, err
	}
	return client.CapabilitiesOf(rep), nil
}

func (e *rpcEngine) NewSession(ctx context.Context, cwd, execMode, kind string) (string, error) {
	info, err := e.cli.NewSessionMode(ctx, "", cwd, execMode, kind)
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

func (e *rpcEngine) LoadSession(ctx context.Context, sessionID, cwd string) error {
	// 历史已随 session.load 一次返回;supervisor 目前仍以本机消息为准,
	// 回放期没有绑定,界面继续用本机消息(与 update_map 的丢弃规则一致)。
	_, err := e.cli.LoadSession(ctx, sessionID, cwd)
	return err
}

func (e *rpcEngine) ListSessions(ctx context.Context, cwd string) ([]control.SessionInfo, error) {
	list, err := e.cli.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]control.SessionInfo, 0, len(list))
	for _, s := range list {
		if cwd != "" && s.Cwd != "" && s.Cwd != cwd {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (e *rpcEngine) PromptWithImages(ctx context.Context, sessionID, text string, images []client.Image, proj app.ModeProjection, turn int) (client.TurnResult, error) {
	turnID := ""
	if turn != 0 {
		turnID = strconv.Itoa(turn)
	}
	budget := proj.TurnTokenBudget
	return e.cli.PromptModeTurn(ctx, sessionID, text, proj.ExecMode, proj.Kind, controlBriefInfo(proj.Brief), &budget, turnID, images...)
}

// controlBriefInfo 把 app 契约投影折成 control 层形状;nil 返回 nil。
func controlBriefInfo(b *app.BriefInfo) *control.BriefInfo {
	if b == nil {
		return nil
	}
	out := &control.BriefInfo{Goal: b.Goal, Kind: b.Kind,
		Boundaries: b.Boundaries, Decisions: b.Decisions}
	for _, it := range b.Deliverables {
		out.Deliverables = append(out.Deliverables, control.BriefItem{ID: it.ID, Text: it.Text, Kind: it.Kind, SupersededBy: it.SupersededBy})
	}
	for _, it := range b.Acceptance {
		out.Acceptance = append(out.Acceptance, control.BriefItem{ID: it.ID, Text: it.Text, Kind: it.Kind, SupersededBy: it.SupersededBy})
	}
	for _, a := range b.Amendments {
		out.Amendments = append(out.Amendments, control.BriefAmendment{
			ID: a.ID, Section: a.Section, Text: a.Text, Supersedes: a.Supersedes,
			Reason: a.Reason, RunID: a.RunID, Rejected: a.Rejected,
		})
	}
	return out
}

func (e *rpcEngine) Inject(ctx context.Context, sessionID, text string) error {
	return e.cli.Inject(ctx, sessionID, text)
}

func (e *rpcEngine) InjectTurn(ctx context.Context, sessionID, text string, turn int, key string) error {
	return e.cli.InjectTurn(ctx, sessionID, text, strconv.Itoa(turn), key)
}

func (e *rpcEngine) Cancel(ctx context.Context, sessionID string) error {
	_, err := e.cli.Cancel(ctx, sessionID)
	return err
}

func (e *rpcEngine) SteerSubagent(ctx context.Context, handleID, childSessionID, text string) (string, error) {
	return e.cli.SteerSubagent(ctx, handleID, childSessionID, text)
}

func (e *rpcEngine) StopSubagent(ctx context.Context, handleID, childSessionID string) (bool, error) {
	return e.cli.StopSubagent(ctx, handleID, childSessionID)
}

func (e *rpcEngine) PluginHealth(ctx context.Context) (control.PluginHealthReply, error) {
	return e.cli.PluginHealth(ctx, 0)
}

func (e *rpcEngine) Handle(method string, h client.Handler) { e.cli.Handle(method, h) }

func (e *rpcEngine) OnUpdate(fn func(control.Update)) { e.cli.OnUpdate(fn) }

func (e *rpcEngine) Done() <-chan struct{} { return e.cli.Done() }

func (e *rpcEngine) Close() error { return e.cli.Close() }
