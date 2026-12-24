// Package ada 是移动端的接入层:局域网直连 / 中继配对的拨号、地址归一与
// 错误文案。RPC 客户端核心与载荷解析在共享包 control-rpc/client(桌面共用),
// 这里只把传输差异喂给它。
//
//   - 局域网模式:直连 ada rpc -listen 的 TCP 端口(可带访问令牌);
//   - 中继模式:连 ada relay,按房间号与电脑端配对后透传同一套 RPC 帧。
package ada

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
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
type Handler = client.Handler

// Client 是一条到 ada agent 的控制连接（直连或经中继),即共享 client。
type Client = client.Client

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
	return newClient(nc, token, onUpdate), nil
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
	return newClient(ep, token, onUpdate), nil
}

// newClient 在给定连接上建立共享 RPC 客户端;hello 带移动端名字与访问令牌。
// 连接生命周期独立于 Dial 的 ctx:握手超时取消不应让读循环的 handler ctx
// 立刻变成 canceled;Close 时统一取消,阻塞中的反向请求随之退出。
func newClient(conn io.ReadWriteCloser, token string, onUpdate func(control.Update)) *Client {
	return client.New(conn, conn, client.Options{
		Name:     "ada_mobile",
		Hello:    control.HelloRequest{ClientName: "ada_mobile", Token: token},
		OnUpdate: onUpdate,
	})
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
