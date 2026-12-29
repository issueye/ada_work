package agentloop_test

// agent/turn-finalize waterfall 扩展点契约守卫：
// 1. 未挂载小结插件时循环自身不追加【完成核对】段；
// 2. 插件返回的 Text 被采纳，但 Usage/Steps 等记账字段不被外部篡改；
// 3. waterfall 报错不否决已完成的轮次；
// 4. 空正文 【未完成】 兜底保留（subagent-local 判失败的契约信号）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func TestLoopWithoutCompletionAuditKeepsRawTextAndEmptyPrefix(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), id, nil)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        []replay.Step{finalStep("正常结论", 10, 5), finalStep("   ", 1, 1)},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})
	// 扩展点改写 Text + 试图改 Usage + 第二次调用直接报错（验证报错不否决轮次）。
	app.Root().OnWaterfall(seamagent.EventTurnFinalize, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		r := input.(*seamagent.Result)
		out := *r
		out.Text = r.Text + "\nPLUGIN_NOTE"
		out.Usage.InputTokens = 999999
		return next(&out)
	}, contract.WithPriority(10))
	app.Root().OnWaterfall(seamagent.EventTurnFinalize, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		return nil, errors.New("模拟小结插件故障")
	}, contract.WithPriority(1))

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "第一问")
	// priority 10 的 next 会调用 priority 1 并报错：整个 waterfall 返回 err，
	// finish 记 warn 并保留原文本。
	kernaltest.NoErr(t, err)
	if strings.Contains(res.Text, "【完成核对】") || strings.Contains(res.Text, "PLUGIN_NOTE") {
		t.Fatalf("无插件小结且 waterfall 报错时应保留模型原文: %q", res.Text)
	}
	if res.Usage.InputTokens != 10 {
		t.Fatalf("Usage 记账不应受外部覆盖影响: %+v", res.Usage)
	}

	// 无故障场景验证 Text 被采纳而 Usage 不被覆盖；第二问为空白正文时仍有【未完成】前缀。
	app2 := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app2, builtins.Plugins(), id, nil)
	}
	kernaltest.MountByIDReady(t, ctx, app2, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        []replay.Step{finalStep("结论A", 7, 3), finalStep("", 2, 2)},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app2, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})
	app2.Root().OnWaterfall(seamagent.EventTurnFinalize, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		r := input.(*seamagent.Result)
		out := *r
		out.Text = r.Text + "\n[核对]"
		out.Usage.InputTokens = 0
		return next(&out)
	})
	ag2 := kernaltest.Service[*agentloop.Agent](t, app2, "agent")
	s2, err := ag2.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	r1, err := ag2.Run(ctx, s2, "q1")
	kernaltest.NoErr(t, err)
	if r1.Text != "结论A\n[核对]" || r1.Usage.InputTokens != 7 {
		t.Fatalf("Text 应被采纳而 Usage 保持原账: %+v", r1)
	}
	r2, err := ag2.Run(ctx, s2, "q2")
	kernaltest.NoErr(t, err)
	if !strings.HasPrefix(strings.TrimSpace(r2.Text), "【未完成】本轮无正文产出") || !strings.HasSuffix(r2.Text, "[核对]") {
		t.Fatalf("空正文兜底前缀应保留且小结挂在其后: %q", r2.Text)
	}
}
