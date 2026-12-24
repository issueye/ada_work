package shellobserve_test

import (
	"context"
	"errors"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"io"
	"os/exec"
	"testing"

	shellobserve "github.com/issueye/ada_go_v2/plugins/policy/shell-observe"
	shelllocal "github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

type fakeShell struct {
	opens   int
	session seamshell.Session
	runErr  error
	result  seamshell.Result
}

func (f *fakeShell) Run(context.Context, seamshell.Command) (seamshell.Result, error) {
	return f.result, f.runErr
}
func (f *fakeShell) Stream(_ context.Context, _ seamshell.Command, _ func(seamshell.Chunk) error) (seamshell.Result, error) {
	return f.result, f.runErr
}
func (f *fakeShell) Open(_ context.Context, _ seamshell.Command) (seamshell.Session, error) {
	f.opens++
	if f.session == nil {
		return nil, seamshell.Invalid("fake 没有会话")
	}
	return f.session, f.runErr
}

func (f *fakeShell) Env() seamshell.Env { return nil }

// 1. Run 成功记录 program/exit/bytes/plugin。
func TestRecordsRun(t *testing.T) {
	fake := &fakeShell{result: seamshell.Result{ExitCode: 0, Stdout: []byte("ok")}}
	var rec shellobserve.Record
	shell := shellobserve.New(fake, func(_ context.Context, r shellobserve.Record) { rec = r }, nil)
	ctx := contract.WithPrincipal(context.Background(), "p1")
	if _, err := shell.Run(ctx, seamshell.Command{Program: "echo"}); err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if rec.Op != "run" || rec.Program != "echo" || rec.Bytes != 2 || rec.Plugin != "p1" {
		t.Fatalf("记录不正确: %+v", rec)
	}
}

// 2. 失败也记录。
func TestRecordsError(t *testing.T) {
	fake := &fakeShell{runErr: errors.New("boom")}
	var rec shellobserve.Record
	shell := shellobserve.New(fake, func(_ context.Context, r shellobserve.Record) { rec = r }, nil)
	if _, err := shell.Run(context.Background(), seamshell.Command{Program: "bad"}); err == nil {
		t.Fatalf("应返回错误")
	}
	if rec.Err != "boom" || rec.Program != "bad" {
		t.Fatalf("失败记录不正确: %+v", rec)
	}
}

// 3. Stream 记录 op=stream。
func TestRecordsStream(t *testing.T) {
	fake := &fakeShell{result: seamshell.Result{ExitCode: 1}}
	var rec shellobserve.Record
	shell := shellobserve.New(fake, func(_ context.Context, r shellobserve.Record) { rec = r }, nil)
	if _, err := shell.Stream(context.Background(), seamshell.Command{Program: "cat"}, func(seamshell.Chunk) error { return nil }); err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if rec.Op != "stream" || rec.Program != "cat" {
		t.Fatalf("stream 记录不正确: %+v", rec)
	}
}

// 4. skipOps 跳过 run、保留 stream。
func TestSkipOps(t *testing.T) {
	fake := &fakeShell{}
	var ops []string
	shell := shellobserve.New(fake, func(_ context.Context, r shellobserve.Record) { ops = append(ops, r.Op) }, []string{"run"})
	_, _ = shell.Run(context.Background(), seamshell.Command{Program: "echo"})
	_, _ = shell.Stream(context.Background(), seamshell.Command{Program: "cat"}, func(seamshell.Chunk) error { return nil })
	if len(ops) != 1 || ops[0] != "stream" {
		t.Fatalf("run 应被跳过: %v", ops)
	}
}

// 5. 内核集成:消费者执行 go version → shell/observe 含身份。
func TestKernelIntegration(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("环境中没有 go 可执行文件")
	}
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	dir := t.TempDir()

	mount := func(name string, p contract.Plugin, cfg map[string]any) {
		t.Helper()
		if _, err := app.Plugin(p, contract.NewConfig(cfg)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", name, err)
		}
	}
	mount("seam/shell", seamshell.Plugin(), nil)
	mount("shell-local", shelllocal.Plugin(), map[string]any{"workspace": dir})
	mount("shell-observe", shellobserve.Plugin(), nil)

	var payload map[string]any
	mount("listener", contract.Func("listener", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		ctx.On(seamshell.EventObserve, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if m, ok := args[0].(map[string]any); ok {
					payload = m
				}
			}
			return nil, nil
		})
		return nil, nil
	}), nil)

	mount("consumer", contract.Func("consumer", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		sh, err := chain.Get()
		if err != nil {
			return nil, err
		}
		_, err = sh.Run(ctx.Context(), seamshell.Command{Program: "go", Args: []string{"version"}})
		return nil, err
	}).WithInject("shell"), nil)

	if payload == nil || payload["op"] != "run" || payload["program"] != "go" || payload["plugin"] != "consumer" {
		t.Fatalf("shell/observe payload 不正确: %+v", payload)
	}
}

// fakeSession 是最小会话实现:Wait/Close 只回固定结果。
type fakeSession struct{ res seamshell.Result }

func (s *fakeSession) Write(context.Context, []byte) (int, error)     { return 0, nil }
func (s *fakeSession) Read(context.Context, []byte) (int, error)      { return 0, io.EOF }
func (s *fakeSession) Stderr() []byte                                 { return nil }
func (s *fakeSession) Wait(context.Context) (seamshell.Result, error) { return s.res, nil }
func (s *fakeSession) Kill() error                                    { return nil }
func (s *fakeSession) Close() error                                   { return nil }

// 会话:Open 只记一条结束记录(等待/关闭先到者),字段与一次性命令一致。
func TestObservesOpen(t *testing.T) {
	fake := &fakeShell{session: &fakeSession{res: seamshell.Result{ExitCode: 2}}}
	var recs []shellobserve.Record
	shell := shellobserve.New(fake, func(_ context.Context, r shellobserve.Record) {
		recs = append(recs, r)
	}, nil)
	sess, err := shell.Open(context.Background(), seamshell.Command{Program: "svc"})
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if _, werr := sess.Wait(context.Background()); werr != nil {
		t.Fatalf("Wait 失败: %v", werr)
	}
	// Close 之后不应再记一条。
	if err := sess.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("应只记一条会话记录,实际 %d: %+v", len(recs), recs)
	}
	if recs[0].Op != "open" || recs[0].Program != "svc" || recs[0].ExitCode != 2 {
		t.Fatalf("记录字段不对: %+v", recs[0])
	}
}
