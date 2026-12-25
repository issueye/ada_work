package procplugin

// Process 契约测试：用重执行测试二进制自身的 helper 进程当 sidecar，
// 覆盖取消传播、hello 卡住时 Close、版本不符报错、崩溃后重启、
// 并发 Invoke 共享一次启动、失败后重试。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const helperEnv = "ADA_PROCPLUGIN_HELPER"

// TestHelperProcess 是 sidecar 替身：仅当 helperEnv 置位时运行，
// 模式与状态文件经 "-- <mode> <stateFile>" 传入。
//   - echo：正常服务（echo/block/die 方法，block 尊重 ctx 并发事件）
//   - hang：吞 stdin 永不回 hello
//   - slow：延迟 300ms 再服务，每次启动向 stateFile 追加一行计数
//   - old-protocol / old-version：hello 报旧协议/旧版本
//   - crash：启动即崩（向 stateFile.starts 追加计数后 exit 3）
//   - wedge：只回 hello，之后吞帧不回（模拟挂死，ping 无应答）
//   - flaky：每次启动读 stateFile 内容作为本次模式（供失败后改好重试）
//
// echo 服务的 OnShutdown 钩子向 stateFile 追加 "shutdown" 行。
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) == "" {
		t.Skip("helper 进程专用")
	}
	args := os.Args
	sep := -1
	for i, a := range args {
		if a == "--" {
			sep = i
		}
	}
	if sep < 0 || sep+1 >= len(args) {
		fmt.Fprintln(os.Stderr, "helper 缺少模式参数")
		os.Exit(2)
	}
	mode := args[sep+1]
	stateFile := ""
	if sep+2 < len(args) {
		stateFile = args[sep+2]
	}
	if mode == "flaky" {
		raw, err := os.ReadFile(stateFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		mode = strings.TrimSpace(string(raw))
	}
	switch mode {
	case "crash":
		if stateFile != "" {
			if f, err := os.OpenFile(stateFile+".starts", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				_, _ = f.WriteString("start\n")
				_ = f.Close()
			}
		}
		os.Exit(3)
	case "wedge":
		runWedgeHelper()
	case "hang":
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case "slow":
		if f, err := os.OpenFile(stateFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString("start\n")
			_ = f.Close()
		}
		time.Sleep(300 * time.Millisecond)
		runHelperServer(Protocol, "0.1.0", stateFile)
	case "old-protocol":
		runHelperServer(1, "0.1.0", stateFile)
	case "old-version":
		runHelperServer(Protocol, "0.0.1", stateFile)
	default: // echo
		runHelperServer(Protocol, "0.1.0", stateFile)
	}
	os.Exit(0)
}

// runWedgeHelper 只回 hello、之后吞掉全部帧（ping/业务都不回），
// 模拟进程挂死：看门狗应判定心跳超时并杀掉它。
func runWedgeHelper() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var frame struct {
			ID string `json:"id"`
			M  string `json:"m"`
		}
		if err := json.Unmarshal(sc.Bytes(), &frame); err != nil || frame.M != "hello" {
			continue
		}
		hello := HelloInfo{
			ServerInfo: ServerInfo{
				Server: "helper", Version: "0.1.0", Protocol: Protocol,
				ProcessID: "helper", Extensions: []string{"host.demo"},
			},
			Methods: []MethodInfo{{Name: "echo"}},
		}
		raw, _ := json.Marshal(hello)
		resp, _ := json.Marshal(map[string]any{"v": 1, "id": frame.ID, "r": json.RawMessage(raw)})
		_, _ = os.Stdout.Write(append(resp, '\n'))
	}
	os.Exit(0)
}

func runHelperServer(protocol int, version string, stateFile string) {
	srv := NewServer(ServerInfo{
		Server: "helper", Version: version, Protocol: protocol,
		ProcessID: "helper", Extensions: []string{"host.demo"},
	}, os.Stdin, os.Stdout)
	_ = srv.HandleMethod(MethodInfo{Name: "echo"}, func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(map[string]int{"pid": os.Getpid()})
	})
	_ = srv.HandleMethod(MethodInfo{Name: "block"}, func(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
		_ = srv.Emit("block.started", nil)
		<-ctx.Done()
		_ = srv.Emit("block.cancelled", nil)
		return nil, ctx.Err()
	})
	_ = srv.HandleMethod(MethodInfo{Name: "die"}, func(context.Context, json.RawMessage) (json.RawMessage, error) {
		os.Exit(3)
		return nil, nil
	})
	_ = srv.HandleMethod(MethodInfo{Name: "flood"}, func(context.Context, json.RawMessage) (json.RawMessage, error) {
		for i := 0; i < 2000; i++ {
			_ = srv.Emit("flood", map[string]int{"i": i})
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	srv.OnShutdown(func() {
		if stateFile == "" {
			return
		}
		if f, err := os.OpenFile(stateFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString("shutdown\n")
			_ = f.Close()
		}
	})
	_ = srv.Serve()
}

func helperProcess(t *testing.T, mode, stateFile string, tweak func(*ProcessOptions)) *Process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(helperEnv, "1")
	opts := ProcessOptions{
		Executable:     exe,
		Args:           []string{"-test.run=TestHelperProcess", "--", mode, stateFile},
		ExpectProtocol: Protocol,
		MinVersion:     "0.1.0",
	}
	if tweak != nil {
		tweak(&opts)
	}
	p := NewProcess(opts)
	t.Cleanup(p.Close)
	return p
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", what)
}

func echoPID(t *testing.T, p *Process) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct {
		PID int `json:"pid"`
	}
	if err := p.Call(ctx, "echo", nil, &out); err != nil {
		t.Fatalf("echo 失败: %v", err)
	}
	return out.PID
}

func TestProcessCancelPropagatesToHandler(t *testing.T) {
	events := make(chan string, 8)
	p := helperProcess(t, "echo", "", func(o *ProcessOptions) {
		o.OnEvent = func(event string, _ json.RawMessage) { events <- event }
	})
	pid := echoPID(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	invokeErr := make(chan error, 1)
	go func() {
		_, err := p.Invoke(ctx, "block", nil)
		invokeErr <- err
	}()
	select {
	case ev := <-events:
		if ev != "block.started" {
			t.Fatalf("期望 block.started，得到 %s", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("block handler 未启动")
	}
	cancel()
	select {
	case err := <-invokeErr:
		if err == nil {
			t.Fatal("取消后 Invoke 应返回错误")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消后 Invoke 没有返回")
	}
	// 服务端 handler 真的收到取消（发回事件），且进程未被杀、连接可继续用。
	select {
	case ev := <-events:
		if ev != "block.cancelled" {
			t.Fatalf("期望 block.cancelled，得到 %s", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sidecar handler 未收到取消")
	}
	if got := echoPID(t, p); got != pid {
		t.Fatalf("取消不应重启进程: pid %d -> %d", pid, got)
	}
}

func TestProcessCloseDuringHelloAndRetry(t *testing.T) {
	state := filepath.Join(t.TempDir(), "mode")
	if err := os.WriteFile(state, []byte("hang"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := helperProcess(t, "flaky", state, nil)

	ensureErr := make(chan error, 1)
	go func() { ensureErr <- p.Ensure(context.Background()) }()
	// starting 期间 PID 可见且 Methods 不阻塞（hello 还卡着）。
	waitFor(t, "starting 期间 PID 可见", func() bool { _, ok := p.PID(); return ok })
	if got := p.Methods(); got != nil {
		t.Fatalf("hello 未完成时 Methods 应为 nil，得到 %v", got)
	}

	start := time.Now()
	p.Close() // 不被 30s hello 阻塞：杀进程，等待者收到错误
	select {
	case err := <-ensureErr:
		if err == nil {
			t.Fatal("Close 终止启动后 Ensure 应返回错误")
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("Close 后等待者 %v 才返回，疑似被 hello 阻塞", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close 后 Ensure 等待者没有返回")
	}

	// 失败/终止后下一次请求可重试启动。
	if err := os.WriteFile(state, []byte("echo"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Ensure(ctx); err != nil {
		t.Fatalf("Close 后重试启动失败: %v", err)
	}
	if len(p.Methods()) == 0 {
		t.Fatal("重试成功后 Methods 不应为空")
	}
	hello, ok := p.Hello()
	if !ok || hello.Server != "helper" || hello.Protocol != Protocol || hello.Version != "0.1.0" {
		t.Fatalf("Hello 查询不符: %+v ok=%v", hello, ok)
	}
	if ext := p.Extensions(); len(ext) != 1 || ext[0] != "host.demo" {
		t.Fatalf("Extensions 查询不符: %v", ext)
	}
}

func TestProcessWaiterCancelDuringStart(t *testing.T) {
	state := filepath.Join(t.TempDir(), "mode")
	if err := os.WriteFile(state, []byte("hang"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := helperProcess(t, "flaky", state, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := p.Ensure(ctx); err == nil {
		t.Fatal("等待者 ctx 超时应返回错误")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("等待者取消 %v 才返回", elapsed)
	}
	// 等待者放弃不杀启动；Close 收尾后可正常重试。
	p.Close()
	if err := os.WriteFile(state, []byte("echo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.Ensure(context.Background()); err != nil {
		t.Fatalf("Close 后重试失败: %v", err)
	}
}

func TestProcessHelloMismatchAndRetry(t *testing.T) {
	state := filepath.Join(t.TempDir(), "mode")
	if err := os.WriteFile(state, []byte("old-protocol"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := helperProcess(t, "flaky", state, nil)
	err := p.Ensure(context.Background())
	if err == nil {
		t.Fatal("旧 protocol 应启动失败")
	}
	for _, want := range []string{"协议不兼容", "期望 protocol=3", "实际 protocol=1", "请重新构建 sidecar"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("protocol 不符错误应含 %q: %v", want, err)
		}
	}
	if _, ok := p.Hello(); ok {
		t.Fatal("握手失败不应记录 Hello")
	}
	// 换成新 sidecar 后下一次请求重试成功（不留失败残状态）。
	if err := os.WriteFile(state, []byte("echo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.Ensure(context.Background()); err != nil {
		t.Fatalf("换新 sidecar 后重试失败: %v", err)
	}

	old := helperProcess(t, "old-version", "", nil)
	err = old.Ensure(context.Background())
	if err == nil {
		t.Fatal("旧 version 应启动失败")
	}
	for _, want := range []string{"版本过旧", "期望 version>=0.1.0", "实际 version=0.0.1", "请重新构建 sidecar"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("version 不符错误应含 %q: %v", want, err)
		}
	}
}

func TestProcessCrashRestartOnNextInvoke(t *testing.T) {
	p := helperProcess(t, "echo", "", nil)
	pid1 := echoPID(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := p.Invoke(ctx, "die", nil); err == nil {
		t.Fatal("进程崩溃时 Invoke 应返回错误")
	}
	waitFor(t, "崩溃后 PID 消失", func() bool { _, ok := p.PID(); return !ok })
	if pid2 := echoPID(t, p); pid2 == pid1 {
		t.Fatalf("崩溃后下一次 Invoke 应重启新进程，pid 未变: %d", pid1)
	}
}

func TestProcessConcurrentInvokeShareOneStart(t *testing.T) {
	count := filepath.Join(t.TempDir(), "starts")
	p := helperProcess(t, "slow", count, nil)
	const n = 8
	var wg sync.WaitGroup
	pids := make([]int, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var out struct {
				PID int `json:"pid"`
			}
			errs[i] = p.Call(ctx, "echo", nil, &out)
			pids[i] = out.PID
		}(i)
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("并发 Invoke #%d 失败: %v", i, errs[i])
		}
		if pids[i] != pids[0] {
			t.Fatalf("并发 Invoke 应共享同一进程: %v", pids)
		}
	}
	raw, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	if starts := strings.Count(string(raw), "start\n"); starts != 1 {
		t.Fatalf("并发 Invoke 应只启动一次，实际 %d 次", starts)
	}
}

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"0.2.0", "0.2.0", 0, true},
		{"0.2.1", "0.2.0", 1, true},
		{"0.1.9", "0.2.0", -1, true},
		{"v1.2", "1.2.0", 0, true},
		{"1.0.0-beta", "1.0.0", 0, true},
		{"", "1.0.0", 0, false},
		{"dev", "1.0.0", 0, false},
		{"1.x.0", "1.0.0", 0, false},
	}
	for _, c := range cases {
		got, ok := compareVersion(c.a, c.b)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("compareVersion(%q,%q)=%d,%v 期望 %d,%v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
}

// TestProcessGracefulShutdownRunsHook 守住优雅停机：Close 先发
// proc.shutdown、等清理钩子跑完 ack 后进程自行退出，不 Kill、
// 不触发 OnExit，状态回到 idle 且无崩溃账。
func TestProcessGracefulShutdownRunsHook(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	exits := make(chan error, 4)
	p := helperProcess(t, "echo", marker, func(o *ProcessOptions) {
		o.OnExit = func(err error, _ int) { exits <- err }
	})
	_ = echoPID(t, p)
	start := time.Now()
	p.Close()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("优雅停机应快速 ack 后退出，实际 %v", elapsed)
	}
	raw, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(raw), "shutdown\n") {
		t.Fatalf("清理钩子应被调用并落标记: %q err=%v", raw, err)
	}
	if _, ok := p.PID(); ok {
		t.Fatal("Close 后进程应已退出")
	}
	select {
	case err := <-exits:
		t.Fatalf("优雅停机不应触发 OnExit: %v", err)
	default:
	}
	if st := p.Status(); st.State != "idle" || st.ConsecutiveCrashes != 0 || st.RestartCount != 0 {
		t.Fatalf("优雅停机后状态应 idle 无崩溃账: %+v", st)
	}
	// Close 后下一次调用按需重启（钩子只跑一次/进程代）。
	_ = echoPID(t, p)
	p.Close()
	raw, _ = os.ReadFile(marker)
	if got := strings.Count(string(raw), "shutdown\n"); got != 2 {
		t.Fatalf("两代进程应各跑一次钩子，实际 %d 次: %q", got, raw)
	}
}

// TestProcessCrashBackoffAndRecovery 守住崩溃退避：启动即崩连续
// 两次后进退避，后续请求快速失败明示且不再 spawn；退避期满且
// sidecar 修好后自动恢复。OnExit 收到连续崩溃计数。
func TestProcessCrashBackoffAndRecovery(t *testing.T) {
	state := filepath.Join(t.TempDir(), "mode")
	if err := os.WriteFile(state, []byte("crash"), 0o644); err != nil {
		t.Fatal(err)
	}
	type exitInfo struct {
		err   error
		count int
	}
	exits := make(chan exitInfo, 8)
	p := helperProcess(t, "flaky", state, func(o *ProcessOptions) {
		o.BackoffBase = 400 * time.Millisecond
		o.BackoffMax = 2 * time.Second
		o.OnExit = func(err error, count int) { exits <- exitInfo{err, count} }
	})
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		if err := p.Ensure(ctx); err == nil {
			t.Fatalf("第 %d 次启动即崩应失败", i)
		}
	}
	st := p.Status()
	if st.State != "backoff" || !st.InBackoff || st.ConsecutiveCrashes != 2 || st.LastExitError == "" {
		t.Fatalf("连续崩溃两次后应进退避且状态可查: %+v", st)
	}
	// 退避期内快速失败：明示退避、不再 spawn（starts 计数不变）。
	start := time.Now()
	err := p.Ensure(ctx)
	if err == nil || !strings.Contains(err.Error(), "退避中") || !strings.Contains(err.Error(), "连续崩溃 2 次") {
		t.Fatalf("退避期应快速失败明示: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("退避期快速失败不应付启动代价，实际 %v", elapsed)
	}
	raw, _ := os.ReadFile(state + ".starts")
	if got := strings.Count(string(raw), "start\n"); got != 2 {
		t.Fatalf("退避期不应再 spawn，实际启动 %d 次", got)
	}
	// OnExit 两次，连续计数 1、2。
	for want := 1; want <= 2; want++ {
		select {
		case info := <-exits:
			if info.count != want || info.err == nil {
				t.Fatalf("OnExit #%d 不符: %+v", want, info)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("OnExit #%d 未触发", want)
		}
	}
	// 修好 sidecar 并等退避期满：自动恢复。
	if err := os.WriteFile(state, []byte("echo"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "退避期满", func() bool { return !p.Status().InBackoff })
	if err := p.Ensure(ctx); err != nil {
		t.Fatalf("退避后应可恢复: %v", err)
	}
	if st := p.Status(); st.State != "running" || !st.Running || st.PID == 0 {
		t.Fatalf("恢复后状态应 running: %+v", st)
	}
}

// TestProcessEventFloodDoesNotBlockResponse 守住事件背压：慢消费者
// 堵住分发时，事件洪泛不堵响应帧（flood 调用照常返回），队列
// drop-oldest 并计数。
func TestProcessEventFloodDoesNotBlockResponse(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	p := helperProcess(t, "echo", "", func(o *ProcessOptions) {
		o.EventQueueSize = 16
		o.OnEvent = func(string, json.RawMessage) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate // 慢消费者：堵住分发 goroutine
		}
	})
	_ = echoPID(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := p.Invoke(ctx, "flood", nil); err != nil {
		t.Fatalf("事件洪泛下 flood 响应不应被堵: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("flood 响应被慢消费者拖住: %v", elapsed)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("事件分发未启动")
	}
	waitFor(t, "丢弃计数增长", func() bool { return p.Status().DroppedEvents > 0 })
	// 响应通道在洪泛后仍可用（echo 不受影响）。
	_ = echoPID(t, p)
	close(gate) // 放行消费者，队列排空
}

// TestProcessWatchdogKillsWedgedProcess 守住心跳看门狗：hello 后
// 挂死（ping 无应答）的进程被杀并走 OnExit/退避账本，修好后
// 下一次请求重启成功。
func TestProcessWatchdogKillsWedgedProcess(t *testing.T) {
	state := filepath.Join(t.TempDir(), "mode")
	if err := os.WriteFile(state, []byte("wedge"), 0o644); err != nil {
		t.Fatal(err)
	}
	exits := make(chan error, 4)
	p := helperProcess(t, "flaky", state, func(o *ProcessOptions) {
		o.PingInterval = 50 * time.Millisecond
		o.PingTimeout = 100 * time.Millisecond
		o.OnExit = func(err error, _ int) { exits <- err }
	})
	if err := p.Ensure(context.Background()); err != nil {
		t.Fatalf("wedge 进程 hello 应成功: %v", err)
	}
	select {
	case err := <-exits:
		if err == nil || !strings.Contains(err.Error(), "心跳超时") {
			t.Fatalf("OnExit 应明示心跳超时挂死: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("看门狗未杀掉挂死进程")
	}
	waitFor(t, "挂死进程 PID 消失", func() bool { _, ok := p.PID(); return !ok })
	if st := p.Status(); st.ConsecutiveCrashes != 1 || !strings.Contains(st.LastExitError, "心跳超时") {
		t.Fatalf("挂死应记进崩溃账本: %+v", st)
	}
	// 第一次崩溃不进退避：修好后立即重启成功。
	if err := os.WriteFile(state, []byte("echo"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = echoPID(t, p)
}

// TestProcessRequestTimeoutFromOptions 守住请求超时进
// ProcessOptions：MethodTimeouts 覆盖默认，block 方法按声明
// 超时被取消（cancel 帧传播），进程本身不被杀。
func TestProcessRequestTimeoutFromOptions(t *testing.T) {
	p := helperProcess(t, "echo", "", func(o *ProcessOptions) {
		o.RequestTimeout = 5 * time.Second
		o.MethodTimeouts = map[string]time.Duration{"block": 150 * time.Millisecond}
	})
	pid := echoPID(t, p)
	start := time.Now()
	if _, err := p.Invoke(context.Background(), "block", nil); err == nil {
		t.Fatal("block 应按 MethodTimeouts 超时")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("超时应由 Options 声明值决定，实际 %v", elapsed)
	}
	if got := echoPID(t, p); got != pid {
		t.Fatalf("请求超时不应杀进程: pid %d -> %d", pid, got)
	}
}
