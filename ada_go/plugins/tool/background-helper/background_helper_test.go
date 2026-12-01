package backgroundhelper

import (
	"context"
	"strings"
	"testing"
	"time"

	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeShell struct {
	started chan seamshell.Command
	release chan struct{}
	result  seamshell.Result
	err     error
}

func (f *fakeShell) Run(ctx context.Context, cmd seamshell.Command) (seamshell.Result, error) {
	f.started <- cmd
	select {
	case <-f.release:
		return f.result, f.err
	case <-ctx.Done():
		return seamshell.Result{}, ctx.Err()
	}
}

func (f *fakeShell) Stream(context.Context, seamshell.Command, func(seamshell.Chunk) error) (seamshell.Result, error) {
	return seamshell.Result{}, nil
}

func (f *fakeShell) Env() seamshell.Env { return fakeEnv{} }

type fakeEnv struct{}

func (fakeEnv) Get(string) (string, bool)   { return "", false }
func (fakeEnv) Snapshot() map[string]string { return nil }

func newTestManager() (*manager, *fakeShell) {
	fake := &fakeShell{
		started: make(chan seamshell.Command, 1),
		release: make(chan struct{}),
		result:  seamshell.Result{ExitCode: 0, Stdout: []byte("done"), Duration: time.Second},
	}
	chain := seamshell.NewChain()
	if _, err := chain.Install(fake); err != nil {
		panic(err)
	}
	return newManager(chain, config{}), fake
}

func TestBackgroundRunWaitsAndDelivers(t *testing.T) {
	m, sh := newTestManager()
	res, err := m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"echo hi","label":"构建"}`)})
	if err != nil || res.Status != tools.StatusOK || !strings.Contains(text(res), "job-1") {
		t.Fatalf("启动后台任务失败: %v %+v", err, res)
	}
	select {
	case cmd := <-sh.started:
		if cmd.Timeout != 10*time.Minute || len(cmd.Args) == 0 {
			t.Fatalf("命令参数不符: %+v", cmd)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("后台命令没有启动")
	}
	close(sh.release)
	time.Sleep(50 * time.Millisecond)
	if got := m.takeCompleted("s1"); !strings.Contains(got, "done") || !strings.Contains(got, "job-1") {
		t.Fatalf("完成结果未注入: %q", got)
	}
	if got := m.takeCompleted("s1"); got != "" {
		t.Fatalf("完成结果不应重复注入: %q", got)
	}
}

func TestBackgroundStatusMarksDelivered(t *testing.T) {
	m, sh := newTestManager()
	_, _ = m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"echo hi"}`)})
	close(sh.release)
	time.Sleep(50 * time.Millisecond)
	res, _ := m.status(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"id":"job-1"}`)})
	if !strings.Contains(text(res), "completed") || !strings.Contains(text(res), "done") {
		t.Fatalf("status 结果不符: %q", text(res))
	}
	if got := m.takeCompleted("s1"); got != "" {
		t.Fatalf("status 已返回结果,不应再注入: %q", got)
	}
}

func TestBackgroundCancel(t *testing.T) {
	m, _ := newTestManager()
	_, _ = m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"sleep"}`)})
	time.Sleep(20 * time.Millisecond)
	res, _ := m.cancelJob(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"id":"job-1"}`)})
	if !strings.Contains(text(res), "已请求取消") {
		t.Fatalf("取消失败: %q", text(res))
	}
}

func TestBackgroundConcurrencyLimit(t *testing.T) {
	m, _ := newTestManager()
	m.maxConc = 1
	_, _ = m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"one"}`)})
	res, _ := m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"two"}`)})
	if res.Status != tools.StatusError || !strings.Contains(text(res), "上限") {
		t.Fatalf("并发上限未生效: %+v", res)
	}
}

func TestBackgroundInjectAddsSystemMessage(t *testing.T) {
	m, sh := newTestManager()
	_, _ = m.run(context.Background(), tools.CallInfo{SessionID: "s1", Args: []byte(`{"command":"echo hi"}`)})
	close(sh.release)
	time.Sleep(50 * time.Millisecond)
	req := &seamllm.Request{SessionID: "s1", Messages: []seamllm.Message{{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "system"}}}}}
	next := func(v any) (any, error) { return v, nil }
	if _, err := m.injectResults(context.Background(), nil, req, next); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) != 2 || req.Messages[1].Role != seamllm.RoleSystem ||
		!strings.Contains(req.Messages[1].Content[0].Text, "后台任务完成") {
		t.Fatalf("后台结果未注入 system: %+v", req.Messages)
	}
	if got := m.takeCompleted("s1"); got != "" {
		t.Fatalf("注入后不应重复: %q", got)
	}
}

func text(r tools.Result) string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}
