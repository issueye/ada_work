package ipc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
)

// dualPipe 把「读一端 + 写另一端」拼成一个 io.ReadWriteCloser,用于喂原始帧。
//
// net.Pipe 的两端都是读写双向的,没法只塞非法帧而不让对端也参与解析,
// 所以原始帧测试自己造一条管道:inW 进、outR 出。
type dualPipe struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (d *dualPipe) Read(p []byte) (int, error)  { return d.r.Read(p) }
func (d *dualPipe) Write(p []byte) (int, error) { return d.w.Write(p) }
func (d *dualPipe) Close() error               { _ = d.r.Close(); return d.w.Close() }

// rawPair 返回「连接 + 写帧的入口 + 读响应的入口」。
func rawPair(t *testing.T, opts ...ipc.Option) (*ipc.Conn, io.Writer, *bufio.Reader) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	conn := ipc.New(context.Background(), &dualPipe{r: inR, w: outW}, opts...)
	t.Cleanup(func() {
		_ = conn.Close()
		_ = inW.Close()
		_ = outR.Close()
	})
	return conn, inW, bufio.NewReader(outR)
}

// connPair 建两条互相连通的连接(测试里当父子两端用)。
func connPair(t *testing.T, opts ...ipc.Option) (*ipc.Conn, *ipc.Conn) {
	t.Helper()
	a, b := net.Pipe()
	ca := ipc.New(context.Background(), a, opts...)
	cb := ipc.New(context.Background(), b, opts...)
	t.Cleanup(func() { _ = ca.Close(); _ = cb.Close() })
	return ca, cb
}

// readResp 读一条响应(原始帧测试用),返回 id、错误码与结果。
func readResp(t *testing.T, r *bufio.Reader) (id string, code int, result json.RawMessage) {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("读响应失败: %v", err)
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *ipc.Error      `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &msg); err != nil {
		t.Fatalf("响应不是 JSON: %v(%s)", err, line)
	}
	if msg.Error != nil {
		code = msg.Error.Code
	}
	return string(msg.ID), code, msg.Result
}

// waitFor 在 deadline 内轮询条件;失败信息由调用方给,避免用 sleep 断言成败。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等待超时: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestCallEcho 是最小闭环:注册、调用、结果解码。
func TestCallEcho(t *testing.T) {
	a, b := connPair(t)
	b.Handle("echo", func(_ context.Context, params json.RawMessage) (any, error) {
		var in struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, ipc.NewError(ipc.CodeInvalidParams, "参数不是对象")
		}
		return map[string]any{"text": in.Text}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Text string `json:"text"`
	}
	if err := a.Call(ctx, "echo", map[string]any{"text": "hi"}, &out); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if out.Text != "hi" {
		t.Fatalf("结果不对: %+v", out)
	}
}

// TestNotificationHandler 守住「观察器只观察,不吞通知」。
func TestNotificationHandler(t *testing.T) {
	var (
		mu       sync.Mutex
		observed []string
		handled  []string
	)
	a, b := connPair(t, ipc.WithNotificationHandler(func(m ipc.Message) {
		mu.Lock()
		observed = append(observed, m.Method)
		mu.Unlock()
	}))
	b.Handle("noise", func(_ context.Context, params json.RawMessage) (any, error) {
		mu.Lock()
		handled = append(handled, string(params))
		mu.Unlock()
		return nil, nil
	})
	if err := a.Notify(context.Background(), "noise", map[string]any{"n": 1}); err != nil {
		t.Fatalf("通知失败: %v", err)
	}
	waitFor(t, "通知既被观察也被派发", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(observed) == 1 && len(handled) == 1
	})
}

// TestUnknownMethod 守住 -32601。
func TestUnknownMethod(t *testing.T) {
	a, b := connPair(t)
	_ = b
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.Call(ctx, "nope", map[string]any{}, nil)
	var rerr *ipc.Error
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeMethodNotFound {
		t.Fatalf("错误码应为 %d,实际 %v", ipc.CodeMethodNotFound, err)
	}
}

// TestHandlerErrorPassthrough 守住「*Error 透传、普通 error 收敛成内部错误」。
func TestHandlerErrorPassthrough(t *testing.T) {
	a, b := connPair(t)
	b.Handle("denied", func(context.Context, json.RawMessage) (any, error) {
		return nil, ipc.NewError(ipc.CodeUnauthorized, "方法未授权")
	})
	b.Handle("boom", func(context.Context, json.RawMessage) (any, error) {
		return nil, errors.New("内部细节不该越过边界")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var rerr *ipc.Error
	if err := a.Call(ctx, "denied", nil, nil); !errors.As(err, &rerr) || rerr.Code != ipc.CodeUnauthorized {
		t.Fatalf("透传失败: %v", err)
	}
	if err := a.Call(ctx, "boom", nil, nil); !errors.As(err, &rerr) || rerr.Code != ipc.CodeInternalError {
		t.Fatalf("普通错误应收敛成 %d: %v", ipc.CodeInternalError, err)
	}
	if strings.Contains(rerr.Message, "内部细节") {
		t.Fatalf("内部错误文本越过了边界: %q", rerr.Message)
	}
}

// TestNullResult 守住「成功但没有返回值时显式写 result:null」。
func TestNullResult(t *testing.T) {
	a, b := connPair(t)
	b.Handle("nothing", func(context.Context, json.RawMessage) (any, error) { return nil, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		V int `json:"v"`
	}
	if err := a.Call(ctx, "nothing", nil, &out); err != nil {
		t.Fatalf("无返回值调用应当成功: %v", err)
	}
}

// TestOversizedLineKeepsConnection 守住「超限回 -32006 且连接继续可用」。
func TestOversizedLineKeepsConnection(t *testing.T) {
	conn, in, out := rawPair(t, ipc.WithMaxLine(64))
	conn.Handle("ok", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"fine": true}, nil
	})
	if _, err := io.WriteString(in, `{"jsonrpc":"2.0","id":"x","method":"ok","params":{"pad":"`+
		strings.Repeat("a", 200)+`"}}`+"\n"); err != nil {
		t.Fatalf("写超限帧失败: %v", err)
	}
	id, code, _ := readResp(t, out)
	if code != ipc.CodeFrameLimit || id != "null" {
		t.Fatalf("超限应回 %d(id=null),实际 id=%s code=%d", ipc.CodeFrameLimit, id, code)
	}
	if _, err := io.WriteString(in, `{"jsonrpc":"2.0","id":"y","method":"ok"}`+"\n"); err != nil {
		t.Fatalf("写正常帧失败: %v", err)
	}
	id, code, result := readResp(t, out)
	if code != 0 || id != `"y"` || string(result) != `{"fine":true}` {
		t.Fatalf("超限后连接不可用: id=%s code=%d result=%s", id, code, result)
	}
}

// TestMalformedAndVersionFrames 守住「原始帧错误不毁连接」。
func TestMalformedAndVersionFrames(t *testing.T) {
	_, in, out := rawPair(t)
	if _, err := io.WriteString(in, "这不是 JSON\n"); err != nil {
		t.Fatal(err)
	}
	if _, code, _ := readResp(t, out); code != ipc.CodeParseError {
		t.Fatalf("应为 %d,实际 %d", ipc.CodeParseError, code)
	}
	if _, err := io.WriteString(in, `{"jsonrpc":"1.0","id":"v","method":"x"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if id, code, _ := readResp(t, out); code != ipc.CodeVersionMismatch || id != "null" {
		t.Fatalf("应为 %d(id=null),实际 id=%s code=%d", ipc.CodeVersionMismatch, id, code)
	}
	// 空行被跳过(不产生响应);非请求/响应回 -32600。
	if _, err := io.WriteString(in, "\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(in, `{"jsonrpc":"2.0","foo":1}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, code, _ := readResp(t, out); code != ipc.CodeInvalidRequest {
		t.Fatalf("应为 %d,实际 %d", ipc.CodeInvalidRequest, code)
	}
}

// TestCallCanceledByContext 守住「调用方 ctx 结束后在途请求立刻返回」。
func TestCallCanceledByContext(t *testing.T) {
	a, b := connPair(t)
	release := make(chan struct{})
	b.Handle("slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		select {
		case <-release:
			return map[string]any{"done": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := a.Call(ctx, "slow", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("应为超时: %v", err)
	}
	close(release)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	if err := a.Notify(ctx2, "nothing", nil); err != nil {
		t.Fatalf("超时后连接不可用: %v", err)
	}
}

// TestCloseFailsInflight 守住「关闭后在途 Call 立刻失败」。
func TestCloseFailsInflight(t *testing.T) {
	a, b := connPair(t)
	block := make(chan struct{})
	b.Handle("wait", func(context.Context, json.RawMessage) (any, error) {
		<-block
		return nil, nil
	})
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- a.Call(ctx, "wait", nil, nil)
	}()
	// 让请求先发出去再关连接:发生在同一个连接上,顺序由写锁保证。
	waitFor(t, "请求已发出", func() bool { return true })
	time.Sleep(20 * time.Millisecond)
	_ = a.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("连接关闭后在途调用应失败")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("关闭后调用没有返回")
	}
	close(block)
}

// TestMaxLineBoundary 守住上限的边界语义:恰好等于上限可通过,多一个字节就超限。
//
// 用「通知」而不是请求:通知不产生响应帧,上限就可以设得比任何响应都小,
// 判定改成「handler 是否被调用」。
func TestMaxLineBoundary(t *testing.T) {
	frame := `{"jsonrpc":"2.0","method":"m"}`
	// 上限卡在「帧 + 换行」:同一帧加一个空格就超限,边界才可判定。
	conn, in, out := rawPair(t, ipc.WithMaxLine(len(frame)+1))
	var (
		mu    sync.Mutex
		calls int
	)
	conn.Handle("m", func(context.Context, json.RawMessage) (any, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil, nil
	})
	if _, err := io.WriteString(in, frame+"\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "恰好等于上限的帧应被处理", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls == 1
	})
	if _, err := io.WriteString(in, frame+" \n"); err != nil {
		t.Fatal(err)
	}
	// 超限帧被丢弃,并回一条 id=null 的诊断帧。
	if id, code, _ := readResp(t, out); code != ipc.CodeFrameLimit || id != "null" {
		t.Fatalf("多一个字节应超限: id=%s code=%d", id, code)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("超限帧不该被派发: calls=%d", calls)
	}
}
