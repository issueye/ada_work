package bridge_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type hangShell struct {
	hang  bool
	delay time.Duration
}

func (f *hangShell) Run(ctx context.Context, cmd seamshell.Command) (seamshell.Result, error) {
	if f.hang {
		<-ctx.Done()
		return seamshell.Result{Stdout: []byte("before-hang"), ExitCode: -1, TimedOut: true, Timeout: cmd.Timeout},
			seamshell.Timeout("命令超时被终止", nil)
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return seamshell.Result{Stdout: []byte("out"), ExitCode: 0}, nil
}
func (f *hangShell) Stream(ctx context.Context, cmd seamshell.Command, _ func(seamshell.Chunk) error) (seamshell.Result, error) {
	return f.Run(ctx, cmd)
}
func (f *hangShell) Open(context.Context, seamshell.Command) (seamshell.Session, error) {
	return nil, seamshell.Denied("sandbox", "fake")
}
func (f *hangShell) Env() seamshell.Env { return fakeEnv{} }

// run_shell 超时后不阻断后续:policy 按工具名收紧的通用工具超时先返回,
// 下一次 run_shell 立即执行成功,不被僵尸 handler/单 worker 排队挡住;
// 并行 run_shell 也不串行排队(shell-helper pool 8,长命令不堵其它会话)。
func TestShellTimeoutThenNextAndParallel(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, tools.Plugin(), nil)
	mountReadyOK(t, app, seamshell.Plugin(), nil)
	fake := &hangShell{hang: true}
	mountReadyOK(t, app, contract.Func("fake-shell2", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		return chain.Install(fake)
	}).WithInject("shell"), nil)
	manifest, err := plugin.Load("../../plugins/tool/shell-helper")
	if err != nil {
		t.Fatal(err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatal(err)
	}
	mountReadyOK(t, app, p, nil)
	mountInto(t, app, "../../plugins/policy/tool-timeout", map[string]any{"tools": map[string]any{"run_shell": 200}})
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	start := time.Now()
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "run_shell",
		Args: json.RawMessage(`{"command":"sleep 999","title":"挂死","timeoutSeconds":30}`)})
	if err != nil || res.Status != tools.StatusTimeout {
		t.Fatalf("挂死 run_shell 应超时返回: %+v %v", res, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("工具超时没有及时返回: %s", elapsed)
	}
	fake.hang = false
	start = time.Now()
	res2, err2 := reg.Invoke(context.Background(), tools.CallInfo{Name: "run_shell",
		Args: json.RawMessage(`{"command":"echo hi","title":"后续","timeoutSeconds":30}`)})
	if err2 != nil || res2.Status != tools.StatusOK {
		t.Fatalf("超时后下一次 run_shell 应立即成功: %+v %v", res2, err2)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超时后后续被阻断: %s", elapsed)
	}
	// 并行:两条各挂 150ms 的命令并发进,pool 多槽不应串行成 300ms+。
	fake.delay = 150 * time.Millisecond
	defer func() { fake.delay = 0 }()
	start = time.Now()
	done := make(chan tools.Result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			r, _ := reg.Invoke(context.Background(), tools.CallInfo{Name: "run_shell",
				Args: json.RawMessage(`{"command":"sleep 1","title":"并行","timeoutSeconds":30}`)})
			done <- r
		}()
	}
	for i := 0; i < 2; i++ {
		if r := <-done; r.Status != tools.StatusOK {
			t.Fatalf("并行 run_shell 应成功: %+v", r)
		}
	}
	if elapsed := time.Since(start); elapsed > 260*time.Millisecond {
		t.Fatalf("并行 run_shell 被单 worker 串行阻断: %s", elapsed)
	}
}
