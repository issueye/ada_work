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
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-subagent", nil)
	if _, err := app.Plugin(contract.Func("test-agent-runner", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("agent.runner", runner, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("agent.runner"), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "subagent-local", cfg)
	return app
}

func TestLocalCreatesChildSession(t *testing.T) {
	runner := &fakeRunner{}
	app := newApp(t, map[string]any{"maxDepth": 1}, runner)
	reg := kernaltest.Service[*subagent.Registry](t, app, "subagent")
	res, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "parent-1", Agent: "explore", Description: "查代码", Prompt: "找函数",
		Workspace: "ws", Depth: 1,
	})
	if err != nil || res.Status != tools.StatusOK || res.ChildSessionID == "" {
		t.Fatalf("Run = %+v %v", res, err)
	}
	if runner.seen.Parent != "parent-1" || runner.seen.RootSessionID != "parent-1" || runner.seen.Agent != "explore" || runner.seen.Depth != 1 || runner.seen.Workspace != "ws" {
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
	if !strings.Contains(res.Summary, "最后进展") || !strings.Contains(res.Summary, "【阶段结论】子代理超时") {
		t.Fatalf("超时摘要应带阶段结论与最后进展: %q", res.Summary)
	}
	if len(res.Transcript) == 0 {
		t.Fatal("应保留子会话回放")
	}
	// 批 4:阶段结论走结构化字段,宿主不再靠文本标记清洗。
	if !res.Limited || !strings.Contains(res.StageConclusion, "子代理超时") ||
		!strings.Contains(res.StageConclusion, "最后进展") ||
		strings.Contains(res.StageConclusion, "【阶段结论】") {
		t.Fatalf("结构化阶段结论不对: limited=%v stage=%q", res.Limited, res.StageConclusion)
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

// 续派同一子会话:childSessionId 复用既有会话(上下文保留),
// 范围事件落盘供桌面直发续聊;父子不匹配拒绝,不串话。
func TestLocalContinueChildSession(t *testing.T) {
	runner := &fakeRunner{}
	app := newApp(t, map[string]any{"maxDepth": 1}, runner)
	reg := kernaltest.Service[*subagent.Registry](t, app, "subagent")
	first, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "parent-1", Agent: "explore", Prompt: "第一问", Depth: 1,
		Tools: tools.Scope{Allow: []string{"read_file"}},
	})
	if err != nil || first.ChildSessionID == "" {
		t.Fatalf("首次 Run = %+v %v", first, err)
	}
	second, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "parent-1", Agent: "explore", Prompt: "追问",
		ChildSessionID: first.ChildSessionID, Depth: 1,
		Tools: tools.Scope{Allow: []string{"read_file"}},
	})
	if err != nil || second.ChildSessionID != first.ChildSessionID {
		t.Fatalf("续派应复用同一子会话: %+v %v", second, err)
	}
	sessions := kernaltest.Service[*session.Registry](t, app, "session")
	prov, err := sessions.Provider("")
	if err != nil {
		t.Fatal(err)
	}
	child, err := prov.(session.Resumer).OpenID(context.Background(), first.ChildSessionID, session.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := child.Events(0, 0)
	scopes := 0
	for _, ev := range evs {
		if ev.Type == subagent.ScopeEventType {
			scopes++
		}
	}
	if scopes == 0 {
		t.Fatal("子会话应落盘档案范围事件")
	}
	if _, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "other-parent", Agent: "explore", Prompt: "串话",
		ChildSessionID: first.ChildSessionID, Depth: 1,
	}); err == nil {
		t.Fatal("父子不匹配续派应拒绝")
	}
}

// failRunner 模拟上游错误中止:最后一步只有中间文本。
type failRunner struct{ text string }

func (f *failRunner) Open(context.Context, session.Meta) (session.Session, error) {
	return nil, nil
}
func (f *failRunner) Run(context.Context, session.Session, string) (seamagent.Result, error) {
	return seamagent.Result{}, nil
}
func (f *failRunner) RunScoped(_ context.Context, _ session.Session, _ string, _ seamagent.RunOptions) (seamagent.Result, error) {
	if f.text == "【未完成】本轮无正文产出" {
		return seamagent.Result{Text: f.text, Steps: 52, ToolCalls: 40}, nil
	}
	return seamagent.Result{Text: f.text, Steps: 44, ToolCalls: 38},
		seamerr.New(seamerr.ErrUnavailable, "llm", "上游 502", true)
}

// 通用失败回阶段结论:原因在前、中间文本标注非结论,不冒充结论;
// 无正文收尾转失败不标 ok。
func TestLocalFailureStageConclusion(t *testing.T) {
	app := newApp(t, map[string]any{"maxDepth": 1},
		&failRunner{text: "我来验证裁剪机制。"})
	reg := kernaltest.Service[*subagent.Registry](t, app, "subagent")
	res, err := reg.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "p", Agent: "explore", Prompt: "x", Depth: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != tools.StatusError ||
		!strings.Contains(res.StageConclusion, "子代理失败:44 步/38 次工具") ||
		!strings.Contains(res.StageConclusion, "上游 502") ||
		!strings.Contains(res.StageConclusion, "最后进展(非结论):我来验证裁剪机制。") ||
		!strings.HasPrefix(res.Summary, "【阶段结论】") {
		t.Fatalf("失败阶段结论不对: %+v", res)
	}
	app2 := newApp(t, map[string]any{"maxDepth": 1},
		&failRunner{text: "【未完成】本轮无正文产出"})
	reg2 := kernaltest.Service[*subagent.Registry](t, app2, "subagent")
	res2, err := reg2.Run(context.Background(), "", subagent.Request{
		ParentSessionID: "p", Agent: "explore", Prompt: "x", Depth: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Status != tools.StatusError ||
		!strings.Contains(res2.StageConclusion, "无正文产出") {
		t.Fatalf("无正文应转失败: %+v", res2)
	}
}
