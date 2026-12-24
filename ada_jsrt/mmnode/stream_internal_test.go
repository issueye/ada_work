package mmnode

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
)

// TestWorkerCallStreamOldPeerFallback 守住旧子侧降级:握手没报
// stream/1 时 CallStream 退回普通 Call,线上不出现 stream 字段,
// onChunk 永不被调用,只拿最终结果。
func TestWorkerCallStreamOldPeerFallback(t *testing.T) {
	parentEnd, childEnd := net.Pipe()
	w := newWorker(context.Background(), parentEnd, ServeOptions{Timeout: 5 * time.Second}, "worker.ts")
	w.handlers["add"] = struct{}{}
	// caps 故意留空:模拟旧子侧握手响应不带 capabilities。
	defer w.conn.Close()
	defer childEnd.Close()

	frames := make(chan string, 4)
	go func() {
		r := bufio.NewReader(childEnd)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			frames <- line
			if strings.Contains(line, `"add"`) {
				_, _ = io.WriteString(childEnd,
					`{"jsonrpc":"2.0","id":"q-1","result":{"sum":3}}`+"\n")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Sum int `json:"sum"`
	}
	err := w.CallStream(ctx, "add", map[string]any{"a": 1, "b": 2}, func(c ipc.Chunk) error {
		t.Errorf("旧子侧不该有增量块: %+v", c)
		return nil
	}, &out)
	if err != nil || out.Sum != 3 {
		t.Fatalf("旧子侧降级失败: err=%v out=%+v", err, out)
	}
	select {
	case frame := <-frames:
		if strings.Contains(frame, `"stream"`) || strings.Contains(frame, "$/stream") {
			t.Fatalf("旧子侧收到了流式帧: %s", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没读到请求帧")
	}
	if w.SupportsStream() {
		t.Fatal("旧子侧不该报 SupportsStream")
	}
}

// TestWorkerHandshakeCapabilities 守住能力协商的父侧解析:
// initialize 带 capabilities 出去,响应里的 capabilities 被记下。
func TestWorkerHandshakeCapabilities(t *testing.T) {
	parentEnd, childEnd := net.Pipe()
	w := newWorker(context.Background(), parentEnd, ServeOptions{Timeout: 5 * time.Second}, "worker.ts")
	defer w.conn.Close()
	defer childEnd.Close()
	go func() {
		r := bufio.NewReader(childEnd)
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if !strings.Contains(line, ipc.CapStream) || !strings.Contains(line, ipc.CapBinary) {
			t.Errorf("initialize 应带能力: %s", line)
		}
		_, _ = io.WriteString(childEnd,
			`{"jsonrpc":"2.0","id":"c-1","result":{"protocol":1,"version":"0.1.0","pid":1,"capabilities":["stream/1","binary/1"]}}`+"\n")
		_, _ = io.WriteString(childEnd,
			`{"jsonrpc":"2.0","method":"mmnode/ready","params":{"handlers":["add"]}}`+"\n")
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.handshake(ctx); err != nil {
		t.Fatalf("握手失败: %v", err)
	}
	if !w.SupportsStream() {
		t.Fatalf("应协商到 stream/1,能力=%v", w.Capabilities())
	}
	if got := w.Handlers(); len(got) != 1 || got[0] != "add" {
		t.Fatalf("handler 名单不对: %v", got)
	}
}
