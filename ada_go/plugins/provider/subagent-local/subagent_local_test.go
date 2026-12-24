package subagentlocal_test

// provider/subagent-local 的边界:子会话 Meta、深度、超时与并发。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeRunner struct {
	seen  session.Meta
	opts  seamagent.RunOptions
	block chan struct{}
}

func (f *fakeRunner) Open(context.Context, session.Meta) (session.Session, error) { return nil, nil }
func (f *fakeRunner) Run(context.Context, session.Session, string) (seamagent.Result, error) {
	return seamagent.Result{Text: "ok"}, nil
}
func (f *fakeRunner) RunScoped(ctx context.Context, sess session.Session, _ string, opts seamagent.RunOptions) (seamagent.Result, error) {
	f.seen = sess.Meta()
	f.opts = opts
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return seamagent.Result{Text: "partial"}, ctx.Err()
		}
	}
	return seamagent.Result{Text: "child done", Steps: 2, ToolCalls: 1,
		Usage: llm.Usage{InputTokens: 5, OutputTokens: 2}}, nil
}

func newApp(t *testing.T, cfg map[string]any, runner seamagent.ScopedRunner) *kernaltest.App {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(id string, c map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), contract.NewConfig(c))
		if err != nil {
			t.Fatalf("挂载 %s: %v", id, err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("等待 %s: %v", id, err)
		}
	}
	mount("seam-session", nil)
	mount("session-memory", nil)
	mount("seam-subagent", nil)
	if _, err := app.Plugin(contract.Func("test-agent-runner", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("agent.runner", runner, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("agent.runner"), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	mount("subagent-local", cfg)
	return app
}

func TestLocalCreatesChildSession(t *testing.T) {
	runner := &fakeRunner{}
	app := newApp(t, map[string]any{"maxDepth": 1}, runner)
	raw, err := app.Root().Service("subagent")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*subagent.Registry)
	res, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "parent-1", Agent: "explore", Description: "查代码", Prompt: "找函数",
		Workspace: "ws", Depth: 1,
	})
	if err != nil || res.Status != tools.StatusOK || res.ChildSessionID == "" {
		t.Fatalf("Run = %+v %v", res, err)
	}
	if runner.seen.Parent != "parent-1" || runner.seen.Agent != "explore" || runner.seen.Depth != 1 || runner.seen.Workspace != "ws" {
		t.Fatalf("子会话 Meta 不对: %+v", runner.seen)
	}
	if res.Summary != "child done" {
		t.Fatalf("摘要 = %q", res.Summary)
	}
}

// fallbackRunner 模拟「超时且没有最终正文」:只写一条助手进展,然后返回空文本+超时错误。
type fallbackRunner struct{}

func (f *fallbackRunner) Open(context.Context, session.Meta) (session.Session, error) {
	return nil, nil
}
func (f *fallbackRunner) Run(context.Context, session.Session, string) (seamagent.Result, error) {
	return seamagent.Result{}, nil
}
func (f *fallbackRunner) RunScoped(_ context.Context, sess session.Session, _ string, _ seamagent.RunOptions) (seamagent.Result, error) {
	msg := llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "最后进展:已定位到传输层"}}}
	data, _ := json.Marshal(map[string]any{"message": msg})
	if _, err := sess.Append(session.Event{Type: session.TypeAssistantMessage, Data: data}); err != nil {
		return seamagent.Result{}, err
	}
	return seamagent.Result{}, context.DeadlineExceeded
}

// TestLocalTimeoutKeepsPartialSummary 守住超时摘要:没有最终正文时,用回放里的最后进展补摘要。
func TestLocalTimeoutKeepsPartialSummary(t *testing.T) {
	app := newApp(t, map[string]any{"maxDepth": 1}, &fallbackRunner{})
	raw, _ := app.Root().Service("subagent")
	reg := raw.(*subagent.Registry)
	res, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "p", Agent: "explore", Prompt: "x", Depth: 1,
	})
	if err != nil {
		t.Fatalf("Run 应把错误放进 Result: %v", err)
	}
	if res.Status != tools.StatusTimeout {
		t.Fatalf("状态 = %s", res.Status)
	}
	if !strings.Contains(res.Summary, "最后进展") || !strings.Contains(res.Summary, "运行未完成") {
		t.Fatalf("超时摘要应带最后进展: %q", res.Summary)
	}
	if len(res.Transcript) == 0 {
		t.Fatal("应保留子会话回放")
	}
}

func TestLocalDepthLimit(t *testing.T) {
	runner := &fakeRunner{}
	app := newApp(t, map[string]any{"maxDepth": 1}, runner)
	raw, _ := app.Root().Service("subagent")
	reg := raw.(*subagent.Registry)
	res, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "p", Agent: "explore", Prompt: "x", Depth: 2,
	})
	if err == nil || !seamerr.Is(err, seamerr.ErrDenied) || res.Status != tools.StatusDenied {
		t.Fatalf("超深应拒绝: %+v %v", res, err)
	}
	if runner.seen.Parent != "" {
		t.Fatal("超深时不应创建子会话")
	}
}

func TestLocalTimeout(t *testing.T) {
	runner := &fakeRunner{block: make(chan struct{})}
	app := newApp(t, map[string]any{"maxDepth": 1, "defaultTimeoutSeconds": 1}, runner)
	raw, _ := app.Root().Service("subagent")
	reg := raw.(*subagent.Registry)
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	res, err := reg.Run(ctx, "", subagent.Request{
		ParentSessionID: "p", Agent: "explore", Prompt: "x", Depth: 1,
	})
	if err == nil && res.Status != tools.StatusTimeout {
		t.Fatalf("父 ctx 超时应是 timeout: %+v", res)
	}
}
