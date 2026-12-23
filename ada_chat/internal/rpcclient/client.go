// Package rpcclient 是 ada_chat 侧的自研 RPC 客户端:一条 stdio 连接上的
// 请求/事件/反向请求。
//
// 它只做协议客户端该做的事:发请求、收事件、回答 agent 发来的反向请求;
// 事件到界面状态的映射在 bot/supervisor。线格式实现来自 ada_go 的
// control-rpc/wire 子包(ADR 0026),两端共用同一份编解码,不做第二份实现。
package rpcclient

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

// Image 是随 prompt 发送的一张图片:Data 是 base64(不含 data: 前缀)。
type Image = control.PromptImage

// Capabilities 是 hello 报告的能力清单;nil 表示对端没报,界面显示「未知」。
type Capabilities struct {
	Tools         []string
	Plugins       []string
	ToolDetails   []control.CapTool
	PluginDetails []control.CapPlugin
}

// TurnResult 是一轮 prompt 的结果。
type TurnResult = control.TurnResult

// Update 是控制层流式更新;Kind 取 control.Update* 常量,Data 是原始载荷。
type Update = control.Update

// Handler 处理 agent 发来的反向请求(审批、提问、bot/team 扩展)。
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Client 是一条控制连接。
type Client struct {
	conn *wire.Conn
	r    io.Reader
	w    io.WriteCloser

	mu       sync.Mutex
	handlers map[string]Handler
	onUpdate func(Update)

	done      chan struct{}
	closeOnce sync.Once
}

// New 创建客户端并启动读循环;r 通常是子进程 stdout,w 通常是 stdin。
//
// 它不阻塞: Serve 在后台跑,首个请求(hello)由调用方显式发起。
func New(r io.Reader, w io.WriteCloser) *Client {
	c := &Client{
		r:        r,
		w:        w,
		handlers: map[string]Handler{},
		done:     make(chan struct{}),
	}
	c.conn = wire.NewConn(context.Background(), r, w)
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
		close(c.done)
	}()
	return c
}

// Handle 注册 agent → 宿主的反向请求处理器(方法名见 ADR 0026 §2.4)。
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
		if c.w != nil {
			_ = c.w.Close()
		}
		if c.r != nil {
			if rc, ok := c.r.(io.Closer); ok {
				_ = rc.Close()
			}
		}
	})
	return nil
}

// Hello 完成握手,返回 agent 报告的能力清单。
//
// Extensions 声明桌面支持的反向扩展命名空间:agent 侧据此在能力声明里体现
// bot/team/ask/terminal 等,工具才敢调用(它只是声明,不是门禁,见 ADR 0026 §2.4)。
func (c *Client) Hello(ctx context.Context) (*Capabilities, error) {
	return c.HelloWith(ctx, control.HelloRequest{
		ClientName: "ada_chat",
		Extensions: []string{"bot", "team", "ask", "bus", "memory", "skill", "terminal", "host.pty", "host.computer"},
	})
}

// HelloWith 用调用方给定的 hello 参数握手；聚合 RPC 网关对单个机器人转发时
// 不声明桌面专属的 host 反向扩展，避免机器人去调用网关没有代理的能力。
func (c *Client) HelloWith(ctx context.Context, req control.HelloRequest) (*Capabilities, error) {
	var rep control.HelloReply
	if err := c.call(ctx, control.MethodHello, req, &rep); err != nil {
		return nil, err
	}
	return &Capabilities{
		Tools: rep.Caps.Tools, Plugins: rep.Caps.Plugins,
		ToolDetails: rep.Caps.ToolDetails, PluginDetails: rep.Caps.PluginDetails,
	}, nil
}

// NewSession 在 agent 上创建会话。
func (c *Client) NewSession(ctx context.Context, title, cwd string) (control.SessionInfo, error) {
	var info control.SessionInfo
	if err := c.call(ctx, control.MethodSessionCreate, map[string]any{"title": title, "cwd": cwd}, &info); err != nil {
		return control.SessionInfo{}, err
	}
	if info.ID == "" {
		return control.SessionInfo{}, errors.New("rpc: session.create 没有返回会话 id")
	}
	return info, nil
}

// LoadSession 恢复会话并一次带回历史(update 事件不再有「无主」问题)。
func (c *Client) LoadSession(ctx context.Context, sessionID, cwd string) (control.LoadReply, error) {
	var rep control.LoadReply
	params := control.LoadRequest{SessionID: sessionID, Cwd: cwd, History: true}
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

// Prompt 发送一轮用户输入(文字 + 可选图片),返回停止原因与用量。
func (c *Client) Prompt(ctx context.Context, sessionID, text string, images []Image) (TurnResult, error) {
	var res TurnResult
	if err := c.call(ctx, control.MethodSessionPrompt, control.PromptRequest{
		SessionID: sessionID, Text: text, Images: images,
	}, &res); err != nil {
		return TurnResult{}, err
	}
	return res, nil
}

// Inject 在会话进行中追加一条用户上下文。
func (c *Client) Inject(ctx context.Context, sessionID, text string) error {
	return c.call(ctx, control.MethodSessionInject, control.InjectRequest{SessionID: sessionID, Text: text}, nil)
}

// Cancel 中断当前轮,返回是否真的中断了一轮(RPC 通知拿不到这个结果)。
func (c *Client) Cancel(ctx context.Context, sessionID string) (bool, error) {
	var rep control.CancelReply
	if err := c.call(ctx, control.MethodSessionCancel, map[string]any{"sessionId": sessionID}, &rep); err != nil {
		return false, err
	}
	return rep.Cancelled, nil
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

// dispatch 把反向请求分发给已注册的处理器;未注册的方法按 EUNIMPLEMENTED 拒绝。
func (c *Client) dispatch(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	h := c.handlers[method]
	c.mu.Unlock()
	if h == nil {
		return nil, seamerr.Unimplemented("ada_chat", "未知反向方法: "+method)
	}
	var (
		out any
		err error
	)
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				err = seamerr.New(seamerr.ErrInternal, "ada_chat", fmt.Sprintf("处理器 panic: %v", rec), false)
			}
		}()
		out, err = h(context.Background(), params)
	}()
	if err != nil {
		return nil, err
	}
	if out == nil {
		return json.RawMessage("null"), nil
	}
	raw, merr := json.Marshal(out)
	if merr != nil {
		return nil, seamerr.New(seamerr.ErrInternal, "ada_chat", "结果编码失败", false)
	}
	return raw, nil
}
