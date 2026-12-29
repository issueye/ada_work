// Package client 是桌面(ada_chat)与移动(ada_mobile)共用的控制层 RPC 客户端:
// 一条连接上的请求/事件/反向请求,以及 update/ask 载荷解析(payload.go)。
//
// 落点在 ada_go 而不是新叶模块:两端 go.mod 本就 replace ada_go_v2,且本包只
// import wire/seam/control/seamerr,不引入 UI(mygo 版本分裂因此与它无关)、
// 不引入 agent 实现。传输差异(stdio 子进程 / TCP / 中继)留在调用方:调用方
// 把读写端与 hello 参数交给 New,界面状态映射也留在各端(渲染保留双份)。
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// MethodAsk 是 agent → 宿主的提问反向方法;params 是 AskParams。
// 单源在 seam/control 词表(批 4),这里与 agent 侧 reverse.go 都别名它。
const MethodAsk = control.MethodAsk

// Image 是随 prompt 发送的一张图片:Data 是 base64(不含 data: 前缀)。
type Image = control.PromptImage

// TurnResult 是一轮 prompt 的结果。
type TurnResult = control.TurnResult

// Update 是控制层流式更新;Kind 取 control.Update* 常量,Data 是原始载荷。
type Update = control.Update

// Capabilities 是 hello 报告的能力清单的宿主视图;nil 表示对端没报。
type Capabilities struct {
	// RuntimeVersion/RuntimeCommit 是 agent 运行时版本与构建提交;旧运行时为空。
	RuntimeVersion string
	RuntimeCommit  string
	Tools          []string
	Plugins        []string
	ToolDetails    []control.CapTool
	PluginDetails  []control.CapPlugin
}

// CapabilitiesOf 把 hello 应答折成 Capabilities。
func CapabilitiesOf(rep control.HelloReply) *Capabilities {
	return &Capabilities{
		RuntimeVersion: rep.Version, RuntimeCommit: rep.Commit,
		Tools: rep.Caps.Tools, Plugins: rep.Caps.Plugins,
		ToolDetails: rep.Caps.ToolDetails, PluginDetails: rep.Caps.PluginDetails,
	}
}

// Handler 处理 agent 发来的反向请求(审批、提问、bot/bot.task 扩展)。
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Options 是两端差异的全部注入点。
type Options struct {
	// Name 是错误来源名(ada_chat / ada_mobile),进 seamerr 的 source。
	Name string
	// Hello 是 Hello() 用的握手参数:桌面声明扩展命名空间,移动带访问令牌。
	Hello control.HelloRequest
	// OnUpdate 是初始更新观察器,也可事后用 OnUpdate 方法替换。
	OnUpdate func(Update)
}

// Client 是一条控制连接。
type Client struct {
	conn    *wire.Conn
	name    string
	hello   control.HelloRequest
	closers []io.Closer
	cancel  context.CancelFunc

	mu       sync.Mutex
	handlers map[string]Handler
	onUpdate func(Update)

	done       chan struct{}
	closeOnce  sync.Once
	closerOnce sync.Once
}

// New 在给定读写端上创建客户端并启动读循环,不阻塞;首个请求(hello)
// 由调用方显式发起。r/w 若实现 io.Closer,Close 与读循环退出时都会关
// (同一对象只关一次);连接 ctx 在 Close 时取消,阻塞中的反向请求随之退出。
func New(r io.Reader, w io.Writer, opts Options) *Client {
	name := opts.Name
	if name == "" {
		name = "client"
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		name:     name,
		hello:    opts.Hello,
		cancel:   cancel,
		handlers: map[string]Handler{},
		onUpdate: opts.OnUpdate,
		done:     make(chan struct{}),
	}
	for _, v := range []any{r, w} {
		if cl, ok := v.(io.Closer); ok {
			dup := false
			for _, seen := range c.closers {
				if seen == cl {
					dup = true
				}
			}
			if !dup {
				c.closers = append(c.closers, cl)
			}
		}
	}
	c.conn = wire.NewConn(ctx, r, w)
	c.conn.SetRequestHandler(c.dispatch)
	c.conn.SetEventHandler(func(ev string, payload json.RawMessage) {
		if ev != wire.EventUpdate {
			return
		}
		var u Update
		if err := json.Unmarshal(payload, &u); err != nil || u.Kind == "" {
			return
		}
		c.mu.Lock()
		fn := c.onUpdate
		c.mu.Unlock()
		if fn != nil {
			fn(u)
		}
	})
	go func() {
		_ = c.conn.Serve()
		c.closeClosers()
		close(c.done)
	}()
	return c
}

func (c *Client) closeClosers() {
	c.closerOnce.Do(func() {
		for _, cl := range c.closers {
			_ = cl.Close()
		}
	})
}

// Handle 注册 agent → 宿主的反向请求处理器。
func (c *Client) Handle(method string, h Handler) {
	c.mu.Lock()
	c.handlers[method] = h
	c.mu.Unlock()
}

// OnUpdate 设置控制层更新观察器;回调在连接读循环上同步执行,不要阻塞。
func (c *Client) OnUpdate(fn func(Update)) {
	c.mu.Lock()
	c.onUpdate = fn
	c.mu.Unlock()
}

// Done 在连接关闭后关闭。
func (c *Client) Done() <-chan struct{} { return c.done }

// Close 关闭连接与底层流;可重复调用。
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		_ = c.conn.Close()
		c.closeClosers()
		c.cancel()
	})
	return nil
}

// Hello 用 Options.Hello 完成握手,返回 agent 报告的能力清单。
func (c *Client) Hello(ctx context.Context) (control.HelloReply, error) {
	return c.HelloWith(ctx, c.hello)
}

// HelloWith 用调用方给定的 hello 参数握手(聚合网关对单个机器人转发时
// 不声明桌面专属的 host 反向扩展,避免机器人调用网关没有代理的能力)。
func (c *Client) HelloWith(ctx context.Context, req control.HelloRequest) (control.HelloReply, error) {
	var rep control.HelloReply
	if err := c.call(ctx, control.MethodHello, req, &rep); err != nil {
		return control.HelloReply{}, err
	}
	return rep, nil
}

// NewSession 在 agent 上创建会话。
func (c *Client) NewSession(ctx context.Context, title, cwd string) (control.SessionInfo, error) {
	return c.NewSessionMode(ctx, title, cwd, "", "")
}

// NewSessionMode 创建会话并声明模式感知只读投影(批 1:execMode
// robot/agent、kind main/side/task);空串=未声明,agent 侧投影缺省。
func (c *Client) NewSessionMode(ctx context.Context, title, cwd, execMode, kind string) (control.SessionInfo, error) {
	req := map[string]any{"title": title, "cwd": cwd}
	if execMode != "" {
		req["execMode"] = execMode
	}
	if kind != "" {
		req["kind"] = kind
	}
	return c.createSession(ctx, req, 0)
}

// CreateSession 在聚合网关指定机器人里新建会话;会话 id 是客户端命名的聚合键。
func (c *Client) CreateSession(ctx context.Context, botID int, title, cwd string) (control.SessionInfo, error) {
	return c.CreateSessionMode(ctx, botID, title, cwd, "")
}

// CreateSessionMode 同 CreateSession,另带创建时选定的对话模式
// (批 F:execMode robot/agent,创建即定性固定;空=不选,网关按
// 机器人默认/会话类型定性,旧行为不变)。非法值由网关明示拒绝。
func (c *Client) CreateSessionMode(ctx context.Context, botID int, title, cwd, execMode string) (control.SessionInfo, error) {
	req := map[string]any{"botId": botID, "title": title, "cwd": cwd}
	if execMode != "" {
		req["execMode"] = execMode
	}
	return c.createSession(ctx, req, botID)
}

func (c *Client) createSession(ctx context.Context, req map[string]any, botID int) (control.SessionInfo, error) {
	var info control.SessionInfo
	if err := c.call(ctx, control.MethodSessionCreate, req, &info); err != nil {
		return control.SessionInfo{}, err
	}
	if info.ID == "" {
		return control.SessionInfo{}, errors.New("rpc: session.create 没有返回会话 id")
	}
	if info.BotID == 0 {
		info.BotID = botID
	}
	return info, nil
}

// LoadSession 恢复会话并一次带回历史(update 事件不再有「无主」问题)。
// cwd 可选:桌面重绑工作区时传,移动不传。
func (c *Client) LoadSession(ctx context.Context, sessionID string, cwd ...string) (control.LoadReply, error) {
	var rep control.LoadReply
	params := control.LoadRequest{SessionID: sessionID, History: true}
	if len(cwd) > 0 {
		params.Cwd = cwd[0]
	}
	if err := c.call(ctx, control.MethodSessionLoad, params, &rep); err != nil {
		return control.LoadReply{}, err
	}
	return rep, nil
}

// ListSessions 列出 agent 知道的会话。
func (c *Client) ListSessions(ctx context.Context) ([]control.SessionInfo, error) {
	var list []control.SessionInfo
	if err := c.call(ctx, control.MethodSessionList, map[string]any{}, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// ListBots 列出已连接桌面客户端聚合出口下的机器人。
func (c *Client) ListBots(ctx context.Context) ([]control.ClientBotInfo, error) {
	var list []control.ClientBotInfo
	if err := c.call(ctx, control.MethodClientBotsList, map[string]any{}, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// PluginHealth 拉 agent 进程的插件健康快照(plugin.health)。
// botID 只给聚合网关路由(指定哪个机器人的子 agent);直连传 0。
// 对端没注入健康数据源时返回未实现错误,调用方明示,不当空清单。
func (c *Client) PluginHealth(ctx context.Context, botID int) (control.PluginHealthReply, error) {
	var rep control.PluginHealthReply
	if err := c.call(ctx, control.MethodPluginHealth, control.PluginHealthRequest{BotID: botID}, &rep); err != nil {
		return control.PluginHealthReply{}, err
	}
	if rep.Plugins == nil {
		rep.Plugins = []control.PluginHealth{}
	}
	return rep, nil
}

// Overview 拉聚合网关某机器人的只读总览(批 F:收件箱/断点恢复/
// 四块记忆,只读不处置);直连 agent 不实现本方法,会明示未实现。
func (c *Client) Overview(ctx context.Context, botID int) (control.OverviewReply, error) {
	var rep control.OverviewReply
	if err := c.call(ctx, control.MethodClientOverview, control.OverviewRequest{BotID: botID}, &rep); err != nil {
		return control.OverviewReply{}, err
	}
	return rep, nil
}

// Prompt 发送一轮用户输入(文字 + 可选图片),返回停止原因与用量;
// 流式内容经 update 事件回调到达。
func (c *Client) Prompt(ctx context.Context, sessionID, text string, images ...Image) (TurnResult, error) {
	return c.PromptMode(ctx, sessionID, text, "", "", nil, nil, images...)
}

// PromptMode 发送一轮并声明本轮模式感知只读投影(批 1):execMode/
// kind/brief/turnTokenBudget 逐轮刷新 agent 侧会话 Meta,ada:session.current() 在
// 工具调用里读到本轮模式与契约;三者全空=未声明,保留已有投影。
func (c *Client) PromptMode(ctx context.Context, sessionID, text, execMode, kind string, brief *control.BriefInfo, turnTokenBudget *int, images ...Image) (TurnResult, error) {
	var res TurnResult
	if err := c.call(ctx, control.MethodSessionPrompt, control.PromptRequest{
		SessionID: sessionID, Text: text, Images: images,
		ExecMode: execMode, Kind: kind, Brief: brief, TurnTokenBudget: turnTokenBudget,
	}, &res); err != nil {
		return TurnResult{}, err
	}
	return res, nil
}

// PromptModeTurn 同 PromptMode,另带宿主轮标识 turnID(批3):
// agent 侧记为当前轮身份,带 turn 的 Inject 据此核对不串轮。
func (c *Client) PromptModeTurn(ctx context.Context, sessionID, text, execMode, kind string, brief *control.BriefInfo, turnTokenBudget *int, turnID string, images ...Image) (TurnResult, error) {
	var res TurnResult
	if err := c.call(ctx, control.MethodSessionPrompt, control.PromptRequest{
		SessionID: sessionID, Text: text, Images: images,
		ExecMode: execMode, Kind: kind, Brief: brief, TurnTokenBudget: turnTokenBudget, TurnID: turnID,
	}, &res); err != nil {
		return TurnResult{}, err
	}
	return res, nil
}

// Inject 在会话进行中追加一条用户上下文。
func (c *Client) Inject(ctx context.Context, sessionID, text string) error {
	return c.call(ctx, control.MethodSessionInject, control.InjectRequest{SessionID: sessionID, Text: text}, nil)
}

// InjectTurn 把上下文注入 turnID 这一轮并带幂等键(批3):
// agent 侧核对当前轮身份相等才落盘,同 key 重试不重复写入。
func (c *Client) InjectTurn(ctx context.Context, sessionID, text, turnID, key string) error {
	return c.call(ctx, control.MethodSessionInject, control.InjectRequest{
		SessionID: sessionID, Text: text, TurnID: turnID, IdempotencyKey: key,
	}, nil)
}

// Cancel 中断当前轮,返回是否真的中断了一轮。
func (c *Client) Cancel(ctx context.Context, sessionID string) (bool, error) {
	var rep control.CancelReply
	if err := c.call(ctx, control.MethodSessionCancel, map[string]any{"sessionId": sessionID}, &rep); err != nil {
		return false, err
	}
	return rep.Cancelled, nil
}

// SteerSubagent 给运行中/排队子代理发消息(批3),返回送达
// 状态 delivered/queued;已结束时 agent 侧明示拒绝。
func (c *Client) SteerSubagent(ctx context.Context, handleID, childSessionID, text string) (string, error) {
	var rep control.SubagentSteerReply
	err := c.call(ctx, control.MethodSubagentSteer, control.SubagentSteerRequest{
		HandleID: handleID, ChildSessionID: childSessionID, Text: text,
	}, &rep)
	return rep.Delivery, err
}

// StopSubagent 单独停止一条运行中子代理(批3),返回是否真
// 找到并取消。
func (c *Client) StopSubagent(ctx context.Context, handleID, childSessionID string) (bool, error) {
	var rep control.SubagentStopReply
	err := c.call(ctx, control.MethodSubagentStop, control.SubagentStopRequest{
		HandleID: handleID, ChildSessionID: childSessionID,
	}, &rep)
	return rep.Stopped, err
}

// ListSubagents 列活跃子代理注册表(批3);parentSessionID
// 非空时只列该父会话的。
func (c *Client) ListSubagents(ctx context.Context, parentSessionID string) ([]control.SubagentRunInfo, error) {
	var rep control.SubagentListReply
	err := c.call(ctx, control.MethodSubagentList, control.SubagentListRequest{
		ParentSessionID: parentSessionID,
	}, &rep)
	return rep.Runs, err
}

// CloseSession 关闭 agent 侧会话。
func (c *Client) CloseSession(ctx context.Context, sessionID string) error {
	return c.call(ctx, control.MethodSessionClose, map[string]any{"sessionId": sessionID}, nil)
}

func (c *Client) call(ctx context.Context, method string, params, out any) error {
	raw, err := c.conn.Request(ctx, method, params)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("rpc: %s 结果解码失败: %w", method, err)
		}
	}
	return nil
}

// dispatch 把反向请求分发给已注册的处理器;未注册的方法按 EUNIMPLEMENTED
// 拒绝,处理器 panic 收敛成内部错误,不拖垮读循环。
func (c *Client) dispatch(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	h := c.handlers[method]
	c.mu.Unlock()
	if h == nil {
		return nil, seamerr.Unimplemented(c.name, "未知反向方法: "+method)
	}
	var (
		out any
		err error
	)
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				err = seamerr.New(seamerr.ErrInternal, c.name, fmt.Sprintf("处理器 panic: %v", rec), false)
			}
		}()
		out, err = h(ctx, params)
	}()
	if err != nil {
		return nil, err
	}
	if out == nil {
		return json.RawMessage("null"), nil
	}
	raw, merr := json.Marshal(out)
	if merr != nil {
		return nil, seamerr.New(seamerr.ErrInternal, c.name, "结果编码失败: "+merr.Error(), false)
	}
	return raw, nil
}
