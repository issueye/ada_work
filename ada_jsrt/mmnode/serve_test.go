package mmnode_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// TestMain 复用测试二进制当 `mmnode serve` 子进程:测试不依赖预先编译的 CLI,
// 又真的跨了进程(stdio 帧、握手、关闭、退出码都能验到)。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(serveChild(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// serveChild 是子进程侧的最小参数解析:只认 Spawn 会传的那几个 flag。
//
// 为什么不复用 CLI 的解析:那是 cmd/mmnode 的职责(它有自己的 flag 表),
// 这里只需要「按同样的命令行起同一条 RunServer」。
func serveChild(argv []string) int {
	opts := mmnode.ServeOptions{Stderr: os.Stderr}
	var script string
	var hostMethods []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		next := func() string {
			if i+1 < len(argv) {
				i++
				return argv[i]
			}
			return ""
		}
		switch a {
		case "--root":
			opts.Root = next()
		case "--mount":
			opts.Mount = next()
		case "--cwd":
			opts.Cwd = next()
		case "--ipc-timeout":
			if d, err := time.ParseDuration(next()); err == nil {
				opts.Timeout = d
			}
		case "--cpu-budget":
			if d, err := time.ParseDuration(next()); err == nil {
				if d == 0 {
					d = -1
				}
				opts.Limits.CPUBudget = d
			}
		case "--max-memory":
			if n, err := strconv.ParseInt(next(), 10, 64); err == nil {
				opts.Limits.MemoryBytes = n
			}
		case "--startup-timeout":
			if d, err := time.ParseDuration(next()); err == nil {
				opts.Limits.StartupTimeout = d
			}
		case "--ipc-max-inflight":
			if n, err := strconv.Atoi(next()); err == nil {
				opts.MaxInflight = n
			}
		case "--host-method":
			if v := next(); v != "" {
				hostMethods = append(hostMethods, v)
			}
		default:
			if strings.HasPrefix(a, "-") {
				continue
			}
			if script == "" {
				script = a
			}
		}
	}
	opts.HostMethods = hostMethods
	code, err := mmnode.RunServer(context.Background(), script, opts)
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
	}
	return code
}

// writeWorker 把脚本写进临时目录并返回根目录。
func writeWorker(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "worker.ts"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// logSink 收集结构化日志(断言「脚本侧真的 log 了」)。
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *logSink) add(level, text string, fields map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, level+" "+text)
}

func (s *logSink) has(sub string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

const basicWorker = `
import { handle, log, ready } from "mmnode:ipc";

export function setup() {
  handle("add", async (params: { a: number; b: number }) => {
    log("info", "add 被调用", { a: params.a });
    return { sum: params.a + params.b, doubled: params.a * 2 };
  });
  handle("fail", () => {
    throw new Error("boom-脚本错误");
  });
  ready();
}
`

// TestServeInprocCall 是进程内直连的最小闭环:握手 → handler → 结果/错误/白名单。
func TestServeInprocCall(t *testing.T) {
	root := writeWorker(t, basicWorker)
	sink := &logSink{}
	w, err := mmnode.Serve(context.Background(), "worker.ts", mmnode.ServeOptions{
		Root:    root,
		OnLog:   sink.add,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })

	if handlers := w.Handlers(); len(handlers) != 2 || handlers[0] != "add" || handlers[1] != "fail" {
		t.Fatalf("handler 名单不对: %v", handlers)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Sum     int `json:"sum"`
		Doubled int `json:"doubled"`
	}
	if err := w.Call(ctx, "add", map[string]any{"a": 2, "b": 3}, &out); err != nil {
		t.Fatalf("调用 add 失败: %v", err)
	}
	if out.Sum != 5 || out.Doubled != 4 {
		t.Fatalf("结果不对: %+v", out)
	}
	// 脚本的 log 是通知:到达时间晚于 handler 的响应,等它一下而不是假定顺序。
	deadline := time.Now().Add(2 * time.Second)
	for !sink.has("add 被调用") {
		if time.Now().After(deadline) {
			t.Fatalf("脚本的 log 没有到父侧: %v", sink.lines)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// JS 抛错 → -32603,文本保留(同一个工作目录下的对端)。
	var rerr *ipc.Error
	err = w.Call(ctx, "fail", nil, nil)
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeInternalError {
		t.Fatalf("脚本错误应回 %d: %v", ipc.CodeInternalError, err)
	}
	if !strings.Contains(rerr.Message, "boom-脚本错误") {
		t.Fatalf("错误文本没有透传: %q", rerr.Message)
	}
	// 白名单外的 handler 不派发。
	if err := w.Call(ctx, "nope", nil, nil); !errors.As(err, &rerr) || rerr.Code != ipc.CodeUnauthorized {
		t.Fatalf("白名单外应回 %d: %v", ipc.CodeUnauthorized, err)
	}
}

// TestServeHasNoStdin 守住「serve 模式下 stdin 归 IPC,脚本没有 process.stdin」。
//
// 这条不是边角:如果 serve 模式也提供 stdin,mmnode 就会去读 IPC 帧的字节,
// 两边的协议会当场乱掉。用 inproc 直连验证(stdio 的 stdin 是帧通道,同理)。
func TestServeHasNoStdin(t *testing.T) {
	root := writeWorker(t, `
import process from "node:process";
import { handle, ready } from "mmnode:ipc";

export function setup() {
  handle("probe", () => ({ stdin: typeof process.stdin }));
  ready();
}
`)
	w, err := mmnode.Serve(context.Background(), "worker.ts", mmnode.ServeOptions{
		Root: root, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Stdin string `json:"stdin"`
	}
	if err := w.Call(ctx, "probe", nil, &out); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if out.Stdin != "undefined" {
		t.Fatalf("serve 模式不该有 process.stdin,实际 %q", out.Stdin)
	}
}

// TestServeHostRequest 守住「handler 回调父侧」:白名单内的方法真的到 Router,
// 结果按 JSON 回到脚本;白名单外的方法在子侧就被拒(-32001)。
func TestServeHostRequest(t *testing.T) {
	root := writeWorker(t, `
import { handle, request, ready } from "mmnode:ipc";

export function setup() {
  handle("ask-parent", async (params: { text: string }) => {
    const reply = await request("session/append", { text: params.text });
    return { reply: reply, ok: true };
  });
  handle("ask-bad", async () => {
    try {
      await request("shell/run", {});
      return { rejected: false };
    } catch (e) {
      return { rejected: true, code: e.code };
    }
  });
  ready();
}
`)
	var (
		mu       sync.Mutex
		gotMeth  string
		gotParam string
	)
	w, err := mmnode.Serve(context.Background(), "worker.ts", mmnode.ServeOptions{
		Root:        root,
		Timeout:     5 * time.Second,
		HostMethods: []string{"session/append"},
		Router: func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			mu.Lock()
			gotMeth, gotParam = method, string(params)
			mu.Unlock()
			return json.RawMessage(`{"stored":1}`), nil
		},
	})
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		Reply json.RawMessage `json:"reply"`
		Ok    bool            `json:"ok"`
	}
	if err := w.Call(ctx, "ask-parent", map[string]any{"text": "hi"}, &out); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if !out.Ok || string(out.Reply) != `{"stored":1}` {
		t.Fatalf("父侧结果没有回传: %+v", out)
	}
	mu.Lock()
	method, param := gotMeth, gotParam
	mu.Unlock()
	if method != "session/append" || !strings.Contains(param, "hi") {
		t.Fatalf("Router 收到的参数不对: %s %s", method, param)
	}

	var rejected struct {
		Rejected bool `json:"rejected"`
		Code     int  `json:"code"`
	}
	if err := w.Call(ctx, "ask-bad", nil, &rejected); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if !rejected.Rejected || rejected.Code != ipc.CodeUnauthorized {
		t.Fatalf("白名单外应被拒: %+v", rejected)
	}
}

// TestServeStdio 用独立进程跑同一条链路:stdio 帧、握手、handler、关闭退出码。
func TestServeStdio(t *testing.T) {
	root := writeWorker(t, basicWorker)
	sink := &logSink{}
	w, err := mmnode.Spawn(context.Background(), "worker.ts", mmnode.ServeOptions{
		Bin:     os.Args[0],
		Root:    root,
		Timeout: 10 * time.Second,
		OnLog:   sink.add,
	})
	if err != nil {
		t.Fatalf("Spawn 失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out struct {
		Sum int `json:"sum"`
	}
	if err := w.Call(ctx, "add", map[string]any{"a": 4, "b": 5}, &out); err != nil {
		t.Fatalf("跨进程调用失败: %v", err)
	}
	if out.Sum != 9 {
		t.Fatalf("跨进程结果不对: %+v", out)
	}
	if handlers := w.Handlers(); len(handlers) != 2 {
		t.Fatalf("handler 名单不对: %v", handlers)
	}
	// 主动关闭:退出码 0。
	if err := w.Close(context.Background()); err != nil {
		t.Fatalf("关闭返回错误: %v", err)
	}
}

// TestServeTimeoutCancelsSignal 守住「父侧超时 → 子侧取消 → 脚本侧 signal 被 abort」。
func TestServeTimeoutCancelsSignal(t *testing.T) {
	root := writeWorker(t, `
import { handle, log, ready } from "mmnode:ipc";

export function setup() {
  handle("never", (_params, ctx: { signal: AbortSignal }) =>
    new Promise(() => {
      ctx.signal.addEventListener("abort", () => log("warn", "signal-aborted"));
    }));
  ready();
}
`)
	sink := &logSink{}
	w, err := mmnode.Serve(context.Background(), "worker.ts", mmnode.ServeOptions{
		Root:    root,
		Timeout: 300 * time.Millisecond,
		OnLog:   sink.add,
	})
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = w.Call(ctx, "never", nil, nil)
	var rerr *ipc.Error
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeTimeout {
		t.Fatalf("超时应回 %d: %v", ipc.CodeTimeout, err)
	}
	// 取消是协作式的:脚本侧 abort 由子侧转发,给一点时间但不能睡等。
	deadline := time.Now().Add(2 * time.Second)
	for !sink.has("signal-aborted") {
		if time.Now().After(deadline) {
			t.Fatalf("脚本侧 signal 没有被 abort: %v", sink.lines)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestServeHandshakeVersionMismatch 守住 -32004:协议版本不对直接拒绝握手。
//
// 用原始帧而不是 Worker:Worker 永远发 protocol=1,版本不符只能在帧层造出来。
func TestServeHandshakeVersionMismatch(t *testing.T) {
	root := writeWorker(t, basicWorker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	childEnd, parentEnd := net.Pipe()
	done := make(chan int, 1)
	go func() {
		code, _ := mmnode.RunServerOn(ctx, "worker.ts", mmnode.ServeOptions{Root: root}, childEnd)
		done <- code
	}()

	if _, err := io.WriteString(parentEnd, `{"jsonrpc":"2.0","id":"i1","method":"mmnode/initialize","params":{"protocol":99}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(parentEnd).ReadString('\n')
	if err != nil {
		t.Fatalf("读握手响应失败: %v", err)
	}
	var resp struct {
		Error *ipc.Error `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v(%s)", err, line)
	}
	if resp.Error == nil || resp.Error.Code != ipc.CodeVersionMismatch {
		t.Fatalf("应为 %d: %s", ipc.CodeVersionMismatch, line)
	}
	_ = parentEnd.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("子侧没有退出")
	}
}

// TestSpawnArgsFlagMapping 守住「stdio 子进程的配置走 CLI flag,不另写第二套翻译」。
func TestSpawnArgsFlagMapping(t *testing.T) {
	args := strings.Join(mmnode.SpawnArgs("worker.ts", mmnode.ServeOptions{
		Root:        "/tmp/r",
		Timeout:     3 * time.Second,
		MaxInflight: 4,
		HostMethods: []string{"session/append", "llm/complete"},
		Limits:      jsrt.Limits{CPUBudget: 5 * time.Second, MemoryBytes: 1 << 20, StartupTimeout: 9 * time.Second},
	}), " ")
	for _, want := range []string{"serve worker.ts", "--root /tmp/r", "--ipc-timeout 3s", "--ipc-max-inflight 4", "--host-method session/append", "--host-method llm/complete", "--cpu-budget 5s", "--max-memory 1048576", "--startup-timeout 9s"} {
		if !strings.Contains(args, want) {
			t.Fatalf("SpawnArgs 缺 %q:\n%s", want, args)
		}
	}
}
