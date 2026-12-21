package agentloop_test

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountGuarded(t *testing.T, loopCfg map[string]any, steps []replay.Step) (*agentloop.Agent, *kernel.App) {
	t.Helper()
	ctx := context.Background()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), kernel.NewConfig(cfg))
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

// 达到 maxSteps 后不再发起下一次模型调用,保留已完成步骤与用量,返回 ELIMIT。
func TestMaxStepsAbortsWithELIMIT(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "ghost", 10, 2),
		toolStep("c2", "ghost", 20, 3),
		finalStep("must-not-run", 999, 999),
	}
	ag, _ := mountGuarded(t, map[string]any{"maxSteps": 2, "maxRepeatedFailures": -1}, steps)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "steps"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "go")
	if !seamerr.Is(err, seamerr.ErrLimit) || !strings.Contains(err.Error(), "maxSteps=2") {
		t.Fatalf("应返回 maxSteps 的 ELIMIT,实际 %v", err)
	}
	if res.Steps != 2 || res.ToolCalls != 2 {
		t.Fatalf("超限后应保留前两步: %+v", res)
	}
	if res.Usage.InputTokens != 30 || res.Usage.OutputTokens != 5 {
		t.Fatalf("只能累加已发生的两次调用(不能包含第 3 步): %+v", res.Usage)
	}
	if res.Text == "must-not-run" {
		t.Fatal("达到步数上限后仍调用了模型")
	}
}

// 累计 Token 到上限后,下一步模型调用前中止;单次 final 即使超出也不再产生新调用。
func TestMaxTurnTokensAbortsBeforeNextCall(t *testing.T) {
	ag, _, _ := mountTurn(t, []replay.Step{
		toolStep("c1", "ghost", 100, 20),
		finalStep("must-not-run", 999, 999),
	})
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "tokens"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.RunScoped(ctx, sess, "go", seamagent.RunOptions{
		MaxTurnTokens: 100, MaxRepeatedFailures: -1,
	})
	if !seamerr.Is(err, seamerr.ErrLimit) || !strings.Contains(err.Error(), "maxTurnTokens=100") {
		t.Fatalf("应返回 maxTurnTokens 的 ELIMIT,实际 %v", err)
	}
	if res.Steps != 1 || res.ToolCalls != 1 || res.Text == "must-not-run" {
		t.Fatalf("预算到顶后不应再调用模型: %+v", res)
	}
	if res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 20 {
		t.Fatalf("已发生用量必须保留用于计费/展示: %+v", res.Usage)
	}
}

// 同一工具连续返回同类失败达到阈值:当前步结果写完后熔断,不进入下一步模型调用。
func TestRepeatedToolFailureCircuitBreaker(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "always_broken", 10, 1),
		toolStep("c2", "always_broken", 20, 1),
		toolStep("c3", "always_broken", 30, 1),
		finalStep("must-not-run", 999, 999),
	}
	ag, app := mountGuarded(t, nil, steps)
	reg, err := kernel.Service[*tools.Registry](app.Root(), "tools")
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
	// 三次失败的 tool/result 都已写入会话,模型可见历史完整。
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

// 中间一次成功会清零该工具的连续失败计数;两次失败还不到阈值,不应误熔断。
func TestRepeatedFailureResetsOnSuccess(t *testing.T) {
	steps := []replay.Step{
		toolStep("c1", "flaky", 1, 1),
		toolStep("c2", "flaky", 1, 1),
		toolStep("c3", "flaky", 1, 1),
		toolStep("c4", "flaky", 1, 1),
		toolStep("c5", "flaky", 1, 1),
		finalStep("done", 1, 1),
	}
	ag, app := mountGuarded(t, map[string]any{"maxSteps": 10}, steps)
	reg, err := kernel.Service[*tools.Registry](app.Root(), "tools")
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

// 长会话里每步重发的大前缀主要命中缓存，只按未缓存输入 + 缓存命中的 10% + 输出计费；
// 不能因原始 input 累计超过额度而打断正常的工具验证。真正未命中的大输入仍会触发熔断。
func TestMaxTurnTokensWeightsCachedInput(t *testing.T) {
	first := toolStep("c1", "ghost", 1_000_000, 100)
	first.Response.Usage.CacheRead = 900_000
	finish := finalStep("done", 10, 1)
	finish.Response.Usage.CacheRead = 5
	ag, _ := mountGuarded(t, map[string]any{"maxSteps": 5, "maxTurnTokens": 200_000, "maxRepeatedFailures": -1}, []replay.Step{first, finish})
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "cached-budget"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || res.Text != "done" || res.Steps != 2 {
		t.Fatalf("缓存命中应按折扣计费，不应误熔断: res=%+v err=%v", res, err)
	}
	// 第一步折算=100,000 未缓存 + 90,000 缓存 + 100 输出 = 190,100 < 200,000；
	// 第二步新增折算=10 + 0 + 1，仍应放行。
	if res.Usage.InputTokens != 1_000_010 || res.Usage.CacheRead != 900_005 {
		t.Fatalf("原始用量仍须如实累计供界面展示: %+v", res.Usage)
	}

	miss := toolStep("c2", "ghost", 300_000, 10)
	ag, _ = mountGuarded(t, map[string]any{"maxSteps": 5, "maxTurnTokens": 200_000, "maxRepeatedFailures": -1}, []replay.Step{miss, finalStep("must-not-run", 1, 1)})
	sess, err = ag.Open(ctx, session.Meta{Title: "cache-miss-budget"})
	if err != nil {
		t.Fatal(err)
	}
	res, err = ag.Run(ctx, sess, "go")
	if !seamerr.Is(err, seamerr.ErrLimit) || !strings.Contains(err.Error(), "maxTurnTokens=200000") || !strings.Contains(err.Error(), "未缓存输入 300000") {
		t.Fatalf("未缓存大输入应触发折算预算 ELIMIT: res=%+v err=%v", res, err)
	}
	if res.Steps != 1 || res.Text == "must-not-run" {
		t.Fatalf("预算到限后不应再调用模型: %+v", res)
	}
}
