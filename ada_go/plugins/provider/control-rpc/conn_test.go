package controlrpc

// 连接与端点的行为:请求/响应配对、错误码过线、事件投递、取消与审批往返。
// 用 net.Pipe 起真实的双向流,不 mock 传输层。

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/approval"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// fakeInvoker 是最小的控制层实现:按方法返回固定 JSON,可注入错误。
type fakeInvoker struct {
	res    json.RawMessage
	err    error
	method string
}

func (f *fakeInvoker) Invoke(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	f.method = method
	if f.err != nil {
		return nil, f.err
	}
	return f.res, nil
}

// newPipePair 起一对连接:server 侧跑 Server,client 侧给测试用。
func newPipePair(t *testing.T, inv control.Invoker) (*Conn, *Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, b := net.Pipe()
	srv := NewConn(ctx, a, a)
	cli := NewConn(ctx, b, b)
	t.Cleanup(func() { _ = srv.Close(); _ = cli.Close() })
	go func() { _ = NewServer(srv, control.New(inv)).Serve() }()
	// client 侧也要有读循环:事件与响应都得有人从管道里读出来。
	go func() { _ = cli.Serve() }()
	return srv, cli
}

func TestRequestResponse(t *testing.T) {
	inv := &fakeInvoker{res: json.RawMessage(`[{"id":"s1","title":"demo"}]`)}
	_, cli := newPipePair(t, inv)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := cli.Request(ctx, control.MethodSessionList, map[string]any{})
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if string(res) != `[{"id":"s1","title":"demo"}]` {
		t.Fatalf("响应被改写: %s", res)
	}
	if inv.method != control.MethodSessionList {
		t.Fatalf("方法名没有原样到达控制层: %q", inv.method)
	}
}

// 错误码必须原样过线:EDENIED 不能被抹成 EINTERNAL(这是 RPC 路径的真实信息损失)。
func TestErrorCodeCrossesWire(t *testing.T) {
	inv := &fakeInvoker{err: seamerr.New(seamerr.ErrDenied, "control", "审批拒绝", false)}
	_, cli := newPipePair(t, inv)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := cli.Request(ctx, control.MethodSessionPrompt, map[string]any{"sessionId": "s1"})
	if err == nil {
		t.Fatal("拒绝应返回错误")
	}
	if !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("错误码应保持 EDENIED: %v", err)
	}
}

// 端到端事件:server 侧 Emit,client 侧收到同名事件与原始载荷。
func TestEventDelivery(t *testing.T) {
	srv, cli := newPipePair(t, &fakeInvoker{res: json.RawMessage(`{}`)})
	got := make(chan string, 1)
	cli.SetEventHandler(func(ev string, payload json.RawMessage) {
		got <- ev + "|" + string(payload)
	})
	if err := srv.Emit(EventUpdate, map[string]string{"kind": "assistant/delta"}); err != nil {
		t.Fatalf("发事件失败: %v", err)
	}
	select {
	case got := <-got:
		if got != `update|{"kind":"assistant/delta"}` {
			t.Fatalf("事件内容不符: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("事件没有到达")
	}
}

// 请求被取消时:等待方拿 ECANCELED,而不是一直挂着。
func TestRequestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := net.Pipe()
	srv := NewConn(ctx, a, a)
	cli := NewConn(ctx, b, b)
	defer func() { _ = srv.Close(); _ = cli.Close() }()

	block := make(chan struct{})
	defer close(block)
	srv.SetRequestHandler(func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		<-block
		return nil, nil
	})
	go func() { _ = srv.Serve() }()

	reqCtx, reqCancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := cli.Request(reqCtx, "hello", nil)
		done <- err
	}()
	time.AfterFunc(20*time.Millisecond, reqCancel)
	select {
	case err := <-done:
		if err == nil || !seamerr.Is(err, seamerr.ErrCanceled) {
			t.Fatalf("取消应返回 ECANCELED: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后请求没有返回")
	}
}

// 审批往返:agent 侧 approver 发反向 session.permission,宿主应答后映射成 Decision。
func TestPermissionRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	a, b := net.Pipe()
	srvConn := NewConn(ctx, a, a)
	hostConn := NewConn(ctx, b, b)
	defer func() { _ = srvConn.Close(); _ = hostConn.Close() }()

	hostConn.SetRequestHandler(func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method != control.MethodSessionPermission {
			return nil, errors.New("unexpected")
		}
		return json.Marshal(control.PermissionDecision{OptionID: control.OptionAllowOnce})
	})
	go func() { _ = hostConn.Serve() }()
	go func() { _ = srvConn.Serve() }()

	ap := &approver{conn: srvConn}
	dec, err := ap.Approve(ctx, approval.Request{ID: "t1", Source: "fs", Op: "write", Target: "out.txt",
		Details: map[string]any{"sessionId": "s1"}})
	if err != nil {
		t.Fatalf("审批往返失败: %v", err)
	}
	if !dec.Allow || dec.Approver != ApproverName {
		t.Fatalf("allow_once 应放行: %+v", dec)
	}

	hostConn.SetRequestHandler(func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(control.PermissionDecision{Cancelled: true})
	})
	dec, err = ap.Approve(ctx, approval.Request{})
	if err != nil || dec.Allow {
		t.Fatalf("取消应按拒绝处理: %+v err=%v", dec, err)
	}
}
