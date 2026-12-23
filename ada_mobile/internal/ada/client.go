// Package ada 是移动端连 ada agent 的最小 RPC 客户端。
//
// 它复用 ada_go 的线格式(wire)与控制层契约(seam/control):TCP 上是同一套
// 一行一帧 JSON(ADR 0026),不另起协议。支持两种接入方式:
//
//   - 局域网模式:直连 ada rpc -listen 的 TCP 端口(可带访问令牌);
//   - 中继模式:连 ada relay,按房间号与电脑端配对后透传同一套 RPC 帧。
package ada

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// DefaultPort 是 ada rpc -listen 的约定端口。
const DefaultPort = "17890"

// DefaultRelayPort 是 ada relay 的约定端口（省略端口时补它）。
const DefaultRelayPort = relay.DefaultPort

// DefaultAddr 是桌面预览/模拟器连宿主机时的建议地址。
const DefaultAddr = "127.0.0.1:" + DefaultPort

// Handler 处理 agent 发来的反向请求(如 session.permission)。
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Client 是一条到 ada agent 的控制连接（直连或经中继）。
type Client struct {
	conn   *wire.Conn
	closer io.Closer
	token  string

	mu       sync.Mutex
	handlers map[string]Handler
	onUpdate func(control.Update)
	onClose  func(error)
	cancel   context.CancelFunc

	done      chan struct{}
	closeOnce sync.Once
}

// Dial 以局域网模式直连 addr 并启动读循环;不自动 hello。调用方随后调 Hello 完成握手。
func Dial(ctx context.Context, addr, token string, onUpdate func(control.Update)) (*Client, error) {
	target, err := NormalizeAddr(addr)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	nc, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		return nil, friendlyDialError(target, err)
	}
	return newClient(nc, nc, nc, token, onUpdate), nil
}

// DialRelay 以中继模式连接:先向中继注册房间并与电脑端配对,之后在同一连接上说 RPC 帧。
func DialRelay(ctx context.Context, relayAddr, room, token string, onUpdate func(control.Update)) (*Client, error) {
	room = strings.TrimSpace(room)
	if room == "" {
		return nil, errors.New("房间号不能为空")
	}
	ep, err := relay.DialClient(ctx, relayAddr, room, token)
	if err != nil {
		return nil, friendlyRelayError(relayAddr, room, err)
	}
	return newClient(ep, ep, ep, token, onUpdate), nil
}

// newClient 在给定读写端上建立 RPC 连接并启动读循环。
func newClient(r io.Reader, w io.Writer, closer io.Closer, token string, onUpdate func(control.Update)) *Client {
	connCtx, cancel := context.WithCancel(context.Background())
	c := &Client{
		closer:   closer,
		token:    token,
		handlers: map[string]Handler{},
		onUpdate: onUpdate,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	// 连接的生命周期独立于这次 Dial 的 ctx:握手超时取消不应让读循环的
	// handler ctx 立刻变成 canceled;Close 时统一取消，阻塞中的反向请求随之退出。
	c.conn = wire.NewConn(connCtx, r, w)
	c.conn.SetRequestHandler(c.dispatch)
	c.conn.SetEventHandler(func(ev string, payload json.RawMessage) {
		if ev != wire.EventUpdate {
			return
		}
		var u control.Update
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
		err := c.conn.Serve()
		_ = closer.Close()
		c.mu.Lock()
		fn := c.onClose
		c.mu.Unlock()
		if fn != nil {
			fn(err)
		}
		close(c.done)
	}()
	return c
}

// NormalizeAddr 把用户输入归一成 host:port:支持 "host"、"host:port"、
// "tcp://host:port";省略端口时补 DefaultPort。
func NormalizeAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "tcp://")
	if raw == "" {
		return "", errors.New("服务器地址不能为空")
	}
	if _, _, err := net.SplitHostPort(raw); err == nil {
		return raw, nil
	}
	if !strings.Contains(raw, ":") {
		return net.JoinHostPort(raw, DefaultPort), nil
	}
	if ip := net.ParseIP(raw); ip != nil {
		return net.JoinHostPort(raw, DefaultPort), nil
	}
	return "", fmt.Errorf("服务器地址格式应为 host:port(收到 %q)", raw)
}

func friendlyDialError(addr string, err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return fmt.Errorf("连接 %s 超时，请确认手机与电脑在同一网络且防火墙已放行", addr)
	case strings.Contains(strings.ToLower(err.Error()), "refused"):
		return fmt.Errorf("连接 %s 被拒绝：请确认电脑上已运行 ada rpc -listen", addr)
	default:
		return fmt.Errorf("无法连接 %s：%v", addr, err)
	}
}

// friendlyRelayError 把中继握手拒绝与网络错误整理成可读中文。
func friendlyRelayError(addr, room string, err error) error {
	var re *relay.Error
	if errors.As(err, &re) {
		switch re.Code {
		case relay.CodeBadToken:
			return errors.New("中继令牌不正确，请检查是否与 ada relay -token 一致")
		case relay.CodeRoomNotFound:
			return fmt.Errorf("中继上没有在线的电脑端（房间「%s」）；请先在电脑上运行 ada rpc --relay", room)
		}
		if re.Message != "" {
			return fmt.Errorf("中继拒绝连接: %s", re.Message)
		}
		return fmt.Errorf("中继拒绝连接: %s", re.Code)
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("连接中继 %s 超时，请检查网络或中继地址", addr)
	}
	if strings.Contains(strings.ToLower(err.Error()), "refused") {
		return fmt.Errorf("连接中继 %s 被拒绝：请确认中继服务（ada relay -listen）已启动", addr)
	}
	return fmt.Errorf("无法连接中继 %s：%v", addr, err)
}

// SetOnClose 设置连接断开回调;读循环退出时调用一次。
func (c *Client) SetOnClose(fn func(error)) {
	c.mu.Lock()
	c.onClose = fn
	c.mu.Unlock()
}

// Handle 注册 agent → 手机的反向请求处理器(例如 session.permission)。
func (c *Client) Handle(method string, h Handler) {
	c.mu.Lock()
	c.handlers[method] = h
	c.mu.Unlock()
}

// Done 在连接关闭后关闭。
func (c *Client) Done() <-chan struct{} { return c.done }

// Close 关闭连接;可重复调用。
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		_ = c.conn.Close()
		_ = c.closer.Close()
		if c.cancel != nil {
			c.cancel()
		}
	})
	return nil
}

// Hello 完成握手并返回 agent 报告的能力清单。
func (c *Client) Hello(ctx context.Context) (control.HelloReply, error) {
	var rep control.HelloReply
	req := control.HelloRequest{ClientName: "ada_mobile", Token: c.token}
	if err := c.call(ctx, control.MethodHello, req, &rep); err != nil {
		return control.HelloReply{}, err
	}
	return rep, nil
}

// ListSessions 列出 agent 上的会话。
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

// CreateSession 在客户端下指定机器人里新建会话；会话 id 是客户端命名的聚合键。
func (c *Client) CreateSession(ctx context.Context, botID int, title, cwd string) (control.SessionInfo, error) {
	var info control.SessionInfo
	req := map[string]any{"botId": botID, "title": title, "cwd": cwd}
	if err := c.call(ctx, control.MethodSessionCreate, req, &info); err != nil {
		return control.SessionInfo{}, err
	}
	if info.ID == "" {
		return control.SessionInfo{}, errors.New("session.create 没有返回会话 id")
	}
	if info.BotID == 0 {
		info.BotID = botID
	}
	return info, nil
}

// LoadSession 加载会话并带回历史事件(history=true)。
func (c *Client) LoadSession(ctx context.Context, id string) (control.LoadReply, error) {
	var rep control.LoadReply
	req := control.LoadRequest{SessionID: id, History: true}
	if err := c.call(ctx, control.MethodSessionLoad, req, &rep); err != nil {
		return control.LoadReply{}, err
	}
	return rep, nil
}

// Prompt 发送一轮文字输入,阻塞到这一轮结束;流式内容经事件回调到达。
func (c *Client) Prompt(ctx context.Context, sessionID, text string) (control.TurnResult, error) {
	var res control.TurnResult
	req := control.PromptRequest{SessionID: sessionID, Text: text}
	if err := c.call(ctx, control.MethodSessionPrompt, req, &res); err != nil {
		return control.TurnResult{}, err
	}
	return res, nil
}

// Cancel 中断会话当前回合;cancelled 表示确实有一轮在跑而被中断。
func (c *Client) Cancel(ctx context.Context, sessionID string) (bool, error) {
	var rep control.CancelReply
	if err := c.call(ctx, control.MethodSessionCancel, map[string]any{"sessionId": sessionID}, &rep); err != nil {
		return false, err
	}
	return rep.Cancelled, nil
}

// Inject 在会话进行中追加一段上下文。
func (c *Client) Inject(ctx context.Context, sessionID, text string) error {
	return c.call(ctx, control.MethodSessionInject, control.InjectRequest{SessionID: sessionID, Text: text}, nil)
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
			return fmt.Errorf("%s 结果解码失败: %w", method, err)
		}
	}
	return nil
}

func (c *Client) dispatch(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	h := c.handlers[method]
	c.mu.Unlock()
	if h == nil {
		return nil, seamerr.Unimplemented("ada_mobile", "未知反向方法: "+method)
	}
	out, err := h(ctx, params)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return json.RawMessage("null"), nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, seamerr.New(seamerr.ErrInternal, "ada_mobile", "反向响应编码失败: "+err.Error(), false)
	}
	return raw, nil
}

// ErrorText 把 seamerr/网络错误整理成适合界面显示的一句话。
func ErrorText(err error) string {
	if err == nil {
		return ""
	}
	var se *seamerr.Error
	if errors.As(err, &se) {
		switch se.Code {
		case seamerr.ErrAuth:
			return "访问令牌不正确或未认证"
		case seamerr.ErrCanceled:
			if strings.Contains(se.Message, "连接已关闭") {
				return "连接已断开"
			}
		}
		if se.Message != "" {
			return se.Message
		}
	}
	return err.Error()
}
