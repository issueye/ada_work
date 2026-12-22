package ada

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

func startTestRelayServer(t *testing.T, token string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = relay.ServeTCP(ctx, ln, relay.ServerOptions{Token: token})
	}()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	return ln.Addr().String()
}

// fakeRelayAgent 在测试里扮演电脑端：经中继注册房间，回答 hello 与 session.list。
func fakeRelayAgent(t *testing.T, ctx context.Context, addr, room, token string) {
	t.Helper()
	ep, err := relay.DialAgent(ctx, addr, room, token)
	if err != nil {
		t.Fatalf("测试电脑端注册中继失败: %v", err)
	}
	conn := wire.NewConn(ctx, ep, ep)
	conn.SetRequestHandler(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		switch method {
		case control.MethodHello:
			var req control.HelloRequest
			_ = json.Unmarshal(params, &req)
			if req.Token != token {
				return nil, seamerr.New(seamerr.ErrAuth, "fake", "访问令牌无效", false)
			}
			return json.Marshal(control.HelloReply{Server: "ada"})
		case control.MethodSessionList:
			return json.Marshal([]control.SessionInfo{{ID: "s-relay", Title: "中继会话"}})
		default:
			return nil, seamerr.Unimplemented("fake", "未知方法: "+method)
		}
	})
	go func() { _ = conn.Serve() }()
	t.Cleanup(func() {
		_ = conn.Close()
		_ = ep.Close()
	})
}

func TestDialRelayHelloSessionsAndReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := startTestRelayServer(t, "rtok")
	fakeRelayAgent(t, ctx, addr, "room-1", "rtok")

	c, err := DialRelay(ctx, addr, "room-1", "rtok", nil)
	if err != nil {
		t.Fatalf("中继连接失败: %v", err)
	}
	rep, err := c.Hello(ctx)
	if err != nil || rep.Server != "ada" {
		t.Fatalf("经中继 hello 失败: %+v err=%v", rep, err)
	}
	list, err := c.ListSessions(ctx)
	if err != nil || len(list) != 1 || list[0].Title != "中继会话" {
		t.Fatalf("经中继 session.list 不符: %+v err=%v", list, err)
	}
	_ = c.Close()

	// 手机断开后中继保留电脑端，重新配对可继续请求。
	deadline := time.Now().Add(3 * time.Second)
	for {
		c2, derr := DialRelay(ctx, addr, "room-1", "rtok", nil)
		if derr == nil {
			defer c2.Close()
			if _, herr := c2.Hello(ctx); herr != nil {
				t.Fatalf("重连后 hello 失败: %v", herr)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("中继重连失败: %v", derr)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestDialRelayErrors(t *testing.T) {
	ctx := context.Background()
	addr := startTestRelayServer(t, "rtok")

	if _, err := DialRelay(ctx, addr, "room-1", "rtok", nil); err == nil || !strings.Contains(err.Error(), "没有在线的电脑端") {
		t.Fatalf("房间无电脑端应给出可读错误，实际 %v", err)
	}
	if _, err := DialRelay(ctx, addr, "  ", "rtok", nil); err == nil || !strings.Contains(err.Error(), "房间号不能为空") {
		t.Fatalf("空房间应报错，实际 %v", err)
	}
	if _, err := DialRelay(ctx, addr, "room-1", "bad", nil); err == nil || !strings.Contains(err.Error(), "中继令牌不正确") {
		t.Fatalf("错误令牌应报中继令牌错误，实际 %v", err)
	}
	// 中继地址不可达时给出网络错误说明。
	if _, err := DialRelay(ctx, "127.0.0.1:1", "room-1", "rtok", nil); err == nil || !strings.Contains(err.Error(), "中继") {
		t.Fatalf("不可达中继应报错，实际 %v", err)
	}
}
