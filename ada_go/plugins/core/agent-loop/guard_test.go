package agentloop_test

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountGuarded(t *testing.T, loopCfg map[string]any, steps []replay.Step) (*agentloop.Agent, *kernaltest.App) {
	t.Helper()
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), contract.NewConfig(cfg))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", id, err)
		}
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("等待 %s 就绪失败: %v", id, err)
		}
	}
	mount("seam-session", nil)
	mount("session-memory", nil)
	mount("seam-prompts", nil)
	mount("seam-llm", nil)
	mount("llm-replay", map[string]any{
		"steps":        steps,
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	mount("seam-tools", nil)
	if loopCfg == nil {
		loopCfg = map[string]any{}
	}
	if _, ok := loopCfg["model"]; !ok {
		loopCfg = cloneMap(loopCfg)
		loopCfg["model"] = "replay"
	}
	mount("agent-loop", loopCfg)
	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatal(err)
	}
	return raw.(*agentloop.Agent), app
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
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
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
// 每步用量很小，不触发默认上下文压缩阈值。
func TestNoModelCallLimitAfter64(t *testing.T) {
	steps := make([]replay.Step, 0, 71)
	for i := 0; i < 70; i++ {
		steps = append(steps, toolStep(fmt.Sprintf("c%d", i), "ok_tool", 1, 1))
	}
	steps = append(steps, finalStep("done-after-70", 1, 1))
	ag, app := mountGuarded(t, nil, steps)
	okTool(t, app)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "no-step-limit"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || res.Text != "done-after-70" || res.Steps != 71 || res.ToolCalls != 70 {
		t.Fatalf("不应再有 64 步上限: res=%+v err=%v", res, err)
	}
	// 累计 Token 上限也已移除：原始用量仍完整统计供展示。
	if res.Usage.InputTokens != 71 || res.Usage.OutputTokens != 71 {
		t.Fatalf("用量累计不正确: %+v", res.Usage)
	}
}

// 同一工具连续返回同类失败达到阈值：当前步结果写完后熔断，不进入下一步模型调用。
func TestRepeatedToolFailureCircuitBreaker(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "always_broken", 10, 1),
		toolStep("c2", "always_broken", 20, 1),
		toolStep("c3", "always_broken", 30, 1),
		finalStep("must-not-run", 999, 999),
	}
	ag, app := mountGuarded(t, nil, steps)
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(tools.ToolDef{
		Name: "always_broken",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{
				Status:  tools.StatusError,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "(无输出)\n[exit 3221225495]"}},
				Details: []byte(`{"exitCode":3221225495}`),
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "breaker"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "go")
	if !seamerr.Is(err, seamerr.ErrLimit) {
		t.Fatalf("连续失败应返回 ELIMIT,实际 %v", err)
	}
	if !strings.Contains(err.Error(), "always_broken") || !strings.Contains(err.Error(), "连续 3 次") ||
		!strings.Contains(err.Error(), "熔断") {
		t.Fatalf("错误应说明熔断工具与次数: %v", err)
	}
	if res.Steps != 3 || res.ToolCalls != 3 || res.Text == "must-not-run" {
		t.Fatalf("熔断应恰好发生在第三次失败之后: %+v", res)
	}
	if res.Usage.InputTokens != 60 || res.Usage.OutputTokens != 3 {
		t.Fatalf("应保留已发生三次调用用量: %+v", res.Usage)
	}
	evs, err := sess.Events(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	results := 0
	for _, e := range evs {
		if e.Type == session.TypeToolResult {
			results++
		}
	}
	if results != 3 {
		t.Fatalf("熔断前三次工具结果都应落盘,实际 %d", results)
	}
}

// 中间一次成功会清零该工具的连续失败计数；两次失败还不到阈值，不应误熔断。
func TestRepeatedFailureResetsOnSuccess(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "flaky", 1, 1),
		toolStep("c2", "flaky", 1, 1),
		toolStep("c3", "flaky", 1, 1),
		toolStep("c4", "flaky", 1, 1),
		toolStep("c5", "flaky", 1, 1),
		finalStep("done", 1, 1),
	}
	ag, app := mountGuarded(t, nil, steps)
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	attempt := 0
	if _, err := reg.Register(tools.ToolDef{
		Name: "flaky",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			attempt++
			if attempt == 3 {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "recovered"}}}, nil
			}
			return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: "same failure"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "reset"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "go")
	if err != nil {
		t.Fatalf("第 3 次成功应清零计数,不应熔断: %v", err)
	}
	if res.Steps != 6 || res.ToolCalls != 5 || res.Text != "done" {
		t.Fatalf("恢复后应正常收尾: %+v", res)
	}
}

// 失败熔断只在本次 Run（当前用户消息这一轮）生效：同一会话的下一次用户消息重新计数。
func TestRepeatedFailureResetsOnNextTurn(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "always_broken", 10, 1),
		toolStep("c2", "always_broken", 20, 1),
		toolStep("c3", "always_broken", 30, 1),
		finalStep("fresh-turn-ok", 10, 2),
	}
	ag, app := mountGuarded(t, nil, steps)
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(tools.ToolDef{
		Name: "always_broken",
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: "same failure"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "turn-reset"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(ctx, sess, "第一轮"); !seamerr.Is(err, seamerr.ErrLimit) {
		t.Fatalf("第一轮连续失败应熔断: %v", err)
	}
	res, err := ag.Run(ctx, sess, "第二轮")
	if err != nil || res.Text != "fresh-turn-ok" || res.Steps != 1 || res.ToolCalls != 0 {
		t.Fatalf("下一条用户消息应解除上一轮熔断: res=%+v err=%v", res, err)
	}
}
