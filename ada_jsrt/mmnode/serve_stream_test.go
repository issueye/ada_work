package mmnode_test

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
	"github.com/issueye/ada_jsrt/mmnode"
)

const streamWorker = `
import { handle, log, ready } from "mmnode:ipc";

export function setup() {
  handle("count", async (params: { n: number }, ctx: any) => {
    for (let i = 1; i <= params.n; i++) {
      await ctx.emit({ progress: i, token: "t" + i });
    }
    return { total: params.n };
  });
  handle("blob", async (params: { bytes: number }, ctx: any) => {
    const data = new Uint8Array(params.bytes);
    for (let i = 0; i < data.length; i++) data[i] = i % 251;
    await ctx.emitBytes(data);
    return { bytes: params.bytes };
  });
  handle("flood", async (_params: any, ctx: any) => {
    for (let i = 1; i <= 20; i++) {
      await ctx.emit({ n: i });
      log("info", "emitted-" + i);
    }
    return { done: true };
  });
  handle("wait-abort", async (_params: any, ctx: any) => {
    await ctx.emit({ started: true });
    await new Promise((resolve) => {
      if (ctx.signal.aborted) { log("warn", "stream-aborted"); return resolve(null); }
      ctx.signal.addEventListener("abort", () => { log("warn", "stream-aborted"); resolve(null); });
    });
    return { aborted: true };
  });
  handle("ping", () => ({ pong: true }));
  ready();
}
`

func serveStreamWorker(t *testing.T, sink *logSink) *mmnode.Worker {
	t.Helper()
	root := writeWorker(t, streamWorker)
	opts := mmnode.ServeOptions{Root: root, Timeout: 10 * time.Second}
	if sink != nil {
		opts.OnLog = sink.add
	}
	w, err := mmnode.Serve(context.Background(), "worker.ts", opts)
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })
	return w
}

// TestServeStreamProgress 守住真实接线:脚本 emit 进度/token 块,
// 父侧 CallStream 按序消费,最终结果自包含;普通 Call 只拿最终结果。
func TestServeStreamProgress(t *testing.T) {
	w := serveStreamWorker(t, nil)
	if !w.SupportsStream() {
		t.Fatalf("握手应协商 stream/1,能力=%v", w.Capabilities())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var tokens []string
	var out struct {
		Total int `json:"total"`
	}
	err := w.CallStream(ctx, "count", map[string]any{"n": 5}, func(c ipc.Chunk) error {
		var v struct {
			Progress int    `json:"progress"`
			Token    string `json:"token"`
		}
		if err := json.Unmarshal(c.Data, &v); err != nil {
			return err
		}
		if v.Progress != len(tokens)+1 {
			t.Errorf("进度乱序: %d", v.Progress)
		}
		tokens = append(tokens, v.Token)
		return nil
	}, &out)
	if err != nil {
		t.Fatalf("CallStream 失败: %v", err)
	}
	if len(tokens) != 5 || tokens[4] != "t5" || out.Total != 5 {
		t.Fatalf("流式结果不对: tokens=%v out=%+v", tokens, out)
	}
	// 旧路径:普通 Call 同一个 handler,增量丢弃、最终结果完整。
	out.Total = 0
	if err := w.Call(ctx, "count", map[string]any{"n": 3}, &out); err != nil || out.Total != 3 {
		t.Fatalf("普通 Call 旧路径失败: err=%v out=%+v", err, out)
	}
}

// TestServeStreamBinary 守住 emitBytes:脚本原始字节经二进制分帧到父侧,
// 内容逐字节一致(300 KiB 跨多个 64 KiB 块)。
func TestServeStreamBinary(t *testing.T) {
	w := serveStreamWorker(t, nil)
	const total = 300 << 10
	var got []byte
	var out struct {
		Bytes int `json:"bytes"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := w.CallStream(ctx, "blob", map[string]any{"bytes": total}, func(c ipc.Chunk) error {
		got = append(got, c.Binary...)
		return nil
	}, &out)
	if err != nil {
		t.Fatalf("二进制流式失败: %v", err)
	}
	if len(got) != total || out.Bytes != total {
		t.Fatalf("字节数不对: got=%d out=%+v", len(got), out)
	}
	for i, b := range got {
		if b != byte(i%251) {
			t.Fatalf("第 %d 字节损坏: %d", i, b)
		}
	}
}

// TestServeStreamBackpressure 守住脚本侧背压:父侧消费者卡住时,
// 脚本 await emit 停在窗口处(log 计数证明它没有继续生产)。
func TestServeStreamBackpressure(t *testing.T) {
	sink := &logSink{}
	w := serveStreamWorker(t, sink)
	release := make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		done <- w.CallStream(ctx, "flood", nil, func(c ipc.Chunk) error {
			once.Do(func() { <-release })
			return nil
		}, nil, ipc.WithStreamWindow(2))
	}()
	emitted := func() int {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		n := 0
		for _, l := range sink.lines {
			if strings.Contains(l, "emitted-") {
				n++
			}
		}
		return n
	}
	deadline := time.Now().Add(5 * time.Second)
	for emitted() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("脚本没有 emit 到窗口: %v", sink.lines)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := emitted(); n != 2 {
		t.Fatalf("慢消费者下脚本应停在窗口 2,实际已生产 %d", n)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("放行后失败: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("放行后没有完成")
	}
}

// TestServeStreamCancel 守住取消传播到脚本 signal,且 worker 不作废。
func TestServeStreamCancel(t *testing.T) {
	sink := &logSink{}
	w := serveStreamWorker(t, sink)
	ctx, cancel := context.WithCancel(context.Background())
	err := w.CallStream(ctx, "wait-abort", nil, func(c ipc.Chunk) error {
		cancel() // 收到第一块就取消
		return nil
	}, nil)
	var rerr *ipc.Error
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeCanceled {
		t.Fatalf("取消应回 %d: %v", ipc.CodeCanceled, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !sink.has("stream-aborted") {
		if time.Now().After(deadline) {
			t.Fatalf("脚本 signal 没有 abort: %v", sink.lines)
		}
		time.Sleep(5 * time.Millisecond)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	var out struct {
		Pong bool `json:"pong"`
	}
	if err := w.Call(ctx2, "ping", nil, &out); err != nil || !out.Pong {
		t.Fatalf("取消后 worker 不可用: err=%v out=%+v", err, out)
	}
}

// TestServeStreamOldClientRaw 守住旧父侧:原始帧 initialize 不带
// capabilities、请求不带 stream 字段,线上只出现最终响应,
// 不出现 $/stream 帧(旧父侧的行解析不会被打乱)。
func TestServeStreamOldClientRaw(t *testing.T) {
	root := writeWorker(t, streamWorker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	childEnd, parentEnd := net.Pipe()
	done := make(chan int, 1)
	go func() {
		code, _ := mmnode.RunServerOn(ctx, "worker.ts",
			mmnode.ServeOptions{Root: root, Timeout: 10 * time.Second}, childEnd)
		done <- code
	}()
	defer func() {
		_ = parentEnd.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("子侧没有退出")
		}
	}()
	r := bufio.NewReader(parentEnd)
	readLine := func() string {
		t.Helper()
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("读帧失败: %v", err)
		}
		return line
	}
	if _, err := io.WriteString(parentEnd,
		`{"jsonrpc":"2.0","id":"i1","method":"mmnode/initialize","params":{"protocol":1,"hostMethods":[]}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	// initialize 响应与 ready 通知顺序不定,读到两者都出现为止。
	seenInit, seenReady := false, false
	for !seenInit || !seenReady {
		line := readLine()
		if strings.Contains(line, `"i1"`) {
			seenInit = true
			if !strings.Contains(line, ipc.CapStream) {
				t.Fatalf("新子侧应在握手里报能力: %s", line)
			}
		}
		if strings.Contains(line, "mmnode/ready") {
			seenReady = true
		}
	}
	if _, err := io.WriteString(parentEnd,
		`{"jsonrpc":"2.0","id":"q1","method":"count","params":{"n":3}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line := readLine()
	if strings.Contains(line, "$/stream") {
		t.Fatalf("旧父侧收到了流式帧: %s", line)
	}
	if !strings.Contains(line, `"q1"`) || !strings.Contains(line, `"total":3`) {
		t.Fatalf("旧父侧最终响应不对: %s", line)
	}
}
