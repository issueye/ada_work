package hostmod

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// fakeTimeoutShell 按命令 Timeout 模拟挂死:超时返回带输出尾段
// 的结构化 Result+ETIMEOUT,与 shell-local 同形。
type fakeTimeoutShell struct{ lastTimeout time.Duration }

func (f *fakeTimeoutShell) Run(_ context.Context, cmd seamshell.Command) (seamshell.Result, error) {
	f.lastTimeout = cmd.Timeout
	if strings.Contains(strings.Join(cmd.Args, " "), "hang") {
		return seamshell.Result{
			Stdout: []byte("before-hang"), ExitCode: -1,
			Duration: cmd.Timeout, Timeout: cmd.Timeout, TimedOut: true,
		}, seamshell.Timeout("命令超时被终止(进程树已杀)", nil)
	}
	return seamshell.Result{
		Stdout: []byte("ok"), Duration: time.Millisecond, Timeout: cmd.Timeout,
	}, nil
}

func (f *fakeTimeoutShell) Stream(ctx context.Context, cmd seamshell.Command, _ func(seamshell.Chunk) error) (seamshell.Result, error) {
	return f.Run(ctx, cmd)
}

func (f *fakeTimeoutShell) Open(_ context.Context, _ seamshell.Command) (seamshell.Session, error) {
	return nil, seamshell.Denied("sandbox", "fake 没有会话实现")
}

func (f *fakeTimeoutShell) Env() seamshell.Env { return nil }

func timeoutChain(t *testing.T, fake *fakeTimeoutShell) *seamshell.Chain {
	t.Helper()
	chain := seamshell.NewChain()
	if _, err := chain.Install(fake); err != nil {
		t.Fatal(err)
	}
	return chain
}

// TestExecJSONTimeoutStructured 超时不丢结果:timedOut、实际
// 超时上限、已运行、输出尾段随 JSON 返回,不只剩错误串。
func TestExecJSONTimeoutStructured(t *testing.T) {
	fake := &fakeTimeoutShell{}
	out, err := execJSON(context.Background(), timeoutChain(t, fake),
		"sh", []string{"-c", "hang"}, "", json.RawMessage(`{"timeoutMs":1500}`))
	if err != nil {
		t.Fatalf("超时应返回结构化结果而不是抛错: %v", err)
	}
	var res shellExecResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || res.TimeoutMs != 1500 || res.DurationMs != 1500 {
		t.Fatalf("应明示 timedOut/上限/已运行: %+v", res)
	}
	if !strings.Contains(res.Stdout, "before-hang") || res.Error == "" {
		t.Fatalf("应保留输出尾段与错误文案: %+v", res)
	}
}

// TestExecJSONTimeoutDefaultAndClamp 不给走宿主默认、给过大
// 钳制,实际值与标记明示。
func TestExecJSONTimeoutDefaultAndClamp(t *testing.T) {
	fake := &fakeTimeoutShell{}
	chain := timeoutChain(t, fake)
	out, err := execJSON(context.Background(), chain, "echo", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var res shellExecResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if !res.TimeoutDefaulted || res.TimeoutMs != seamshell.DefaultTimeout.Milliseconds() {
		t.Fatalf("不给超时应默认 %s 并明示: %+v", seamshell.DefaultTimeout, res)
	}
	out, err = execJSON(context.Background(), chain, "echo", nil, "",
		json.RawMessage(`{"timeoutMs":999999999}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if !res.TimeoutClamped || res.TimeoutMs != seamshell.MaxTimeout.Milliseconds() {
		t.Fatalf("过大超时应钳制 %s 并明示: %+v", seamshell.MaxTimeout, res)
	}
	if fake.lastTimeout != seamshell.MaxTimeout {
		t.Fatalf("实际下发超时应为钳制值: %s", fake.lastTimeout)
	}
}

// TestJobsTimeoutStructuredAndClamp background 同口径:启动即
// 明示实际超时上限(默认/钳制),超时终态带结构化文案。
func TestJobsTimeoutStructuredAndClamp(t *testing.T) {
	fake := &fakeTimeoutShell{}
	chain := timeoutChain(t, fake)
	m := newJobManager()
	out, err := m.run(context.Background(), chain,
		`{"command":"hang","timeoutMs":200}`, "s1")
	if err != nil {
		t.Fatal(err)
	}
	var started jobJSON
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatal(err)
	}
	if started.TimeoutMs != 200 {
		t.Fatalf("启动应明示实际超时上限 200ms: %+v", started)
	}
	done, err := m.wait(context.Background(), started.ID, "s1", 5000)
	if err != nil {
		t.Fatal(err)
	}
	var job jobJSON
	if err := json.Unmarshal([]byte(done), &job); err != nil {
		t.Fatal(err)
	}
	if job.Status != "timeout" || job.TimeoutMs != 200 {
		t.Fatalf("终态应为 timeout 且带上限: %+v", job)
	}
	for _, want := range []string{"超时上限", "已运行", "命令:", "最后输出尾段", "before-hang", "不要原样重试"} {
		if !strings.Contains(job.Error, want) {
			t.Fatalf("background 超时文案应含 %q: %s", want, job.Error)
		}
	}
	// 不给默认、给过大钳制。
	out, err = m.run(context.Background(), chain, `{"command":"echo ok"}`, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatal(err)
	}
	if !started.TimeoutDefaulted || started.TimeoutMs != jobsDefaultTimeout.Milliseconds() {
		t.Fatalf("不给超时应默认并明示: %+v", started)
	}
	out, err = m.run(context.Background(), chain,
		`{"command":"echo ok","timeoutMs":999999999}`, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatal(err)
	}
	if !started.TimeoutClamped || started.TimeoutMs != jobsMaxTimeout.Milliseconds() {
		t.Fatalf("过大超时应钳制并明示: %+v", started)
	}
}
