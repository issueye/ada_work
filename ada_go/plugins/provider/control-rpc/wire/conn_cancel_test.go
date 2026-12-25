package wire

// cancel 帧契约：帧形状、客户端 ctx 取消传播到服务端 handler、
// 未知目标忽略、Close 取消全部在途 handler、取消后连接不中毒。

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestCancelFrameShape(t *testing.T) {
	line, err := Cancel("c-3")
	if err != nil {
		t.Fatal(err)
	}
	if string(line) != `{"v":1,"x":"c-3"}` {
		t.Fatalf("cancel 帧形状漂移: %s", line)
	}
	m, err := Decode(line)
	if err != nil || !m.IsCancel() || m.X != "c-3" || m.IsRequest() || m.IsEvent() || m.IsResponse() {
		t.Fatalf("cancel 帧解码不符: %+v err=%v", m, err)
	}
	// 取消帧只能带 x：混入其它字段一律拒绝，编码与解码两侧一致。
	for _, bad := range []*Message{
		{X: "c-1", ID: "c-2"},
		{X: "c-1", M: "echo", ID: "c-1"},
		{X: "c-1", EV: "update"},
		{X: "c-1", P: json.RawMessage(`{}`)},
		{X: "c-1", R: json.RawMessage(`{}`)},
		{X: "c-1", E: &Error{Code: "EINTERNAL", Msg: "x"}},
	} {
		if _, err := Encode(bad); err == nil {
			t.Fatalf("混字段 cancel 帧应被 Encode 拒绝: %+v", bad)
		}
	}
	for _, raw := range []string{
		`{"v":1,"x":"c-1","id":"c-2"}`,
		`{"v":1,"x":"c-1","m":"echo","id":"c-1"}`,
		`{"v":1,"x":"c-1","p":{}}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Fatalf("混字段 cancel 帧应被 Decode 拒绝: %s", raw)
		}
	}
}

// pipePair 起一对真实双向流连接（net.Pipe 不 mock 传输层）。
func pipePair(t *testing.T) (client, server *Conn) {
	t.Helper()
	a, b := net.Pipe()
	client = NewConn(context.Background(), a, a)
	server = NewConn(context.Background(), b, b)
	go func() { _ = client.Serve() }()
	go func() { _ = server.Serve() }()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
		_ = a.Close()
		_ = b.Close()
	})
	return client, server
}

func TestRequestCancelPropagatesToHandler(t *testing.T) {
	client, server := pipePair(t)
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	server.SetRequestHandler(func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method == "block" {
			started <- struct{}{}
			<-ctx.Done()
			cancelled <- struct{}{}
			return nil, ctx.Err()
		}
		return json.RawMessage(`{"ok":true}`), nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	reqErr := make(chan error, 1)
	go func() {
		_, err := client.Request(ctx, "block", nil)
		reqErr <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("handler 未启动")
	}
	cancel()
	select {
	case err := <-reqErr:
		if err == nil || !strings.Contains(err.Error(), "请求被取消") {
			t.Fatalf("取消后 Request 应返回取消错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后 Request 没有返回")
	}
	// 关键断言：服务端 handler 的 ctx 真的被 cancel 帧取消，而非客户端本地放弃。
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("服务端 handler 未收到取消")
	}

	// 未知目标的 cancel 帧静默忽略；取消后连接不中毒，后续请求照常。
	if line, err := Cancel("c-999"); err == nil {
		_ = client.writeLine(line)
	}
	raw, err := client.Request(context.Background(), "echo", nil)
	if err != nil || string(raw) != `{"ok":true}` {
		t.Fatalf("取消后连接应可继续用: %s err=%v", raw, err)
	}
}

func TestCloseCancelsInflightHandler(t *testing.T) {
	client, server := pipePair(t)
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	server.SetRequestHandler(func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		started <- struct{}{}
		<-ctx.Done()
		cancelled <- struct{}{}
		return nil, ctx.Err()
	})
	go func() { _, _ = client.Request(context.Background(), "block", nil) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("handler 未启动")
	}
	_ = server.Close()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Close 未取消在途 handler")
	}
}

func TestRequestAlreadyCancelledSendsNothing(t *testing.T) {
	client, server := pipePair(t)
	called := make(chan struct{}, 1)
	server.SetRequestHandler(func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		called <- struct{}{}
		return json.RawMessage(`{}`), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Request(ctx, "echo", nil); err == nil {
		t.Fatal("已取消 ctx 的 Request 应直接失败")
	}
	select {
	case <-called:
		t.Fatal("已取消 ctx 不应把请求发给对端")
	case <-time.After(100 * time.Millisecond):
	}
}
