package agentloop_test

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountLoop(t *testing.T, loopCfg map[string]any, steps []replay.Step) (*agentloop.Agent, *kernaltest.App) {
	t.Helper()
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        steps,
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	if loopCfg == nil {
		loopCfg = map[string]any{}
	}
	if _, ok := loopCfg["model"]; !ok {
		loopCfg = cloneMap(loopCfg)
		loopCfg["model"] = "replay"
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", loopCfg)
	// 完成核对小结抽离为 policy/completion-audit 后，原循环测试经显式挂载插件保持同口径。
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "completion-audit", nil)
	return kernaltest.Service[*agentloop.Agent](t, app, "agent"), app
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func toolStep(id, name string, in, out int) replay.Step {
	return replay.Step{Response: llm.Response{
		Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "calling " + name}}},
		ToolCalls: []llm.ToolCall{{ID: id, Name: name}},
		Finish:    llm.FinishToolCalls,
		Usage:     llm.Usage{InputTokens: in, OutputTokens: out},
	}}
}

func finalStep(text string, in, out int) replay.Step {
	return replay.Step{Response: llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}},
		Finish:  llm.FinishStop,
		Usage:   llm.Usage{InputTokens: in, OutputTokens: out},
	}}
}

func okTool(t *testing.T, app *kernaltest.App) {
	t.Helper()
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	if _, err := reg.Register(tools.ToolDef{
		Name: "ok_tool",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
}

// 步数上限已移除：连续 70 次模型调用（超过旧上限 64）仍可继续到最终回答。
// 完成核对只明示不打回,探索型回合一次收尾。
func TestNoModelCallLimitAfter64(t *testing.T) {
	steps := make([]replay.Step, 0, 71)
	for i := 0; i < 70; i++ {
		steps = append(steps, toolStep(fmt.Sprintf("c%d", i), "ok_tool", 1, 1))
	}
	steps = append(steps, finalStep("done-after-70", 1, 1))
	ag, app := mountLoop(t, nil, steps)
	okTool(t, app)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "no-step-limit"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || !strings.HasPrefix(res.Text, "done-after-70") || res.Steps != 71 || res.ToolCalls != 70 {
		t.Fatalf("不应再有 64 步上限/完成打回: res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Text, "【完成核对】") || !strings.Contains(res.Text, "未完成/不符") {
		t.Fatalf("探索型回合小结应明示未完成: %s", res.Text)
	}
	if res.Usage.InputTokens != 71 || res.Usage.OutputTokens != 71 {
		t.Fatalf("用量累计不正确: %+v", res.Usage)
	}
}

// 同类失败连击不再熔断:模型可继续调用,错误结果附换策略提示。
func TestRepeatedToolFailureDoesNotBreakTurn(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "always_broken", 10, 1),
		toolStep("c2", "always_broken", 20, 1),
		toolStep("c3", "always_broken", 30, 1),
		toolStep("c4", "always_broken", 40, 1),
		finalStep("recovered-by-model", 1, 1),
	}
	ag, app := mountLoop(t, nil, steps)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	calls := 0
	if _, err := reg.Register(tools.ToolDef{
		Name: "always_broken",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			calls++
			return tools.Result{
				Status:  tools.StatusError,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "EINVALID: 未命中"}},
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "no-breaker"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || res.Text != "recovered-by-model" || calls != 4 {
		t.Fatalf("连败不应熔断停轮: res=%+v err=%v calls=%d", res, err, calls)
	}
	evs, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	hints := 0
	for _, e := range evs {
		if e.Type == session.TypeToolResult && strings.Contains(string(e.Data), "【换策略】") {
			hints++
		}
	}
	if hints != 3 {
		t.Fatalf("第 2/3/4 次失败结果应附换策略提示,实际 %d 条", hints)
	}
}

// 相同失败调用不再短路:原样重试真执行(文件状态可能已变)。
func TestSameFailedCallNotShortCircuited(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "flaky", 1, 1),
		toolStep("c2", "flaky", 1, 1),
		finalStep("done", 1, 1),
	}
	ag, app := mountLoop(t, nil, steps)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	attempt := 0
	if _, err := reg.Register(tools.ToolDef{
		Name: "flaky",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			attempt++
			if attempt == 2 {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			}
			return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: "EINVALID: 未命中"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "no-short-circuit"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || res.Text != "done" || attempt != 2 {
		t.Fatalf("相同调用应真执行不短路: res=%+v err=%v attempt=%d", res, err, attempt)
	}
}

// 步数到限经 agent/turn-abort 追加续跑快照（下沉批B）：正文带
// 快照，error 只报到限事实不内嵌快照。
func TestStepLimitAbortSnapshot(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "ok_tool", 1, 1),
		toolStep("c2", "ok_tool", 1, 1),
		finalStep("done", 1, 1),
	}
	ag, app := mountLoop(t, nil, steps)
	okTool(t, app)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "step-limit"})
	kernaltest.NoErr(t, err)
	res, err := ag.RunScoped(ctx, sess, "go", seamagent.RunOptions{MaxSteps: 1})
	if err == nil || !strings.Contains(err.Error(), "ELIMIT") {
		t.Fatalf("到限应回 ELIMIT: res=%+v err=%v", res, err)
	}
	if strings.Contains(err.Error(), "【续跑快照】") {
		t.Fatalf("error 不应内嵌快照: %v", err)
	}
	if !strings.Contains(res.Text, "【续跑快照】") {
		t.Fatalf("到限正文应带续跑快照: %s", res.Text)
	}
}

// 空正文正常收尾：【未完成】前缀后先续跑快照再完成核对。
func TestEmptyFinalizeSnapshotOrder(t *testing.T) {
	steps := []replay.Step{finalStep("", 1, 1)}
	ag, _ := mountLoop(t, nil, steps)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "empty"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "go")
	kernaltest.NoErr(t, err)
	snap := strings.Index(res.Text, "【续跑快照】")
	if !strings.HasPrefix(res.Text, "【未完成】本轮无正文产出") || snap < 0 {
		t.Fatalf("空正文应带前缀+快照: %s", res.Text)
	}
}
