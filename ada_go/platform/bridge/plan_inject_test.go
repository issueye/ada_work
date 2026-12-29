package bridge_test

// plan 尾注入下沉批C:原 agent-loop render 尾段迁 core/plan
// 插件 llm/request waterfall。本文件守等价与降级:
//   - ada:plan.get() 在 llm/request waterfall ctx 可用
//     (agent-loop Run 的会话 ctx 经 bridge 传到 JS handler);
//   - 注入位置/角色/只注入最新一份与原 render 逐字等价
//     (尾部、user 角色、【系统注入·当前计划】+计划文本);
//   - 压缩边界不吞计划、前缀字节稳定;
//   - 伪造 Source 的计划事件不注入(Source 校验留 seam
//     共享 helper,安全闸不下放);
//   - plan 插件缺失时不注入(降级由宿主登记表明示)。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// planRecordProvider 记录最后一次请求,断言计划注入位置。
type planRecordProvider struct {
	mu   sync.Mutex
	last llm.Request
}

func (p *planRecordProvider) Name() string { return "plan-record" }
func (p *planRecordProvider) Version() int { return 1 }
func (p *planRecordProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "plan-record", ContextWindow: 8192}}, nil
}

func (p *planRecordProvider) response() llm.Response {
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
		Finish:  llm.FinishStop,
	}
}

func (p *planRecordProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	p.last = req
	p.mu.Unlock()
	return p.response(), nil
}

func (p *planRecordProvider) Stream(_ context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	p.mu.Lock()
	p.last = req
	p.mu.Unlock()
	if onDelta != nil {
		_ = onDelta(llm.Delta{Kind: llm.DeltaText, Text: "ok"})
	}
	return p.response(), nil
}

func (p *planRecordProvider) messages() []llm.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.Message(nil), p.last.Messages...)
}

// mountPlanLoopApp 装 agent-loop 全套;withPlan=false 模拟
// plan 插件缺失的降级组合。
func mountPlanLoopApp(t *testing.T, withPlan bool) (*agentloop.Agent, *planRecordProvider) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountOK(t, app, session.Plugin(), nil)
	mountOK(t, app, memory.Plugin(), nil)
	mountOK(t, app, promptsprovider.Plugin(), nil)
	mountOK(t, app, llm.Plugin(), nil)
	mountOK(t, app, tools.Plugin(), nil)
	mountOK(t, app, agentloop.Plugin(), nil)
	if withPlan {
		mountInto(t, app, "../../plugins/core/plan", nil)
	}
	rawLLM, err := app.Root().Service("llm")
	kernaltest.NoErr(t, err)
	provider := &planRecordProvider{}
	if _, err := rawLLM.(*llm.Registry).Register(provider); err != nil {
		t.Fatal(err)
	}
	return kernaltest.Service[*agentloop.Agent](t, app, "agent"), provider
}

func appendPlanEvent(t *testing.T, sess session.Session, p planseam.Plan, source string) {
	t.Helper()
	if _, err := sess.Append(session.Event{
		Type: planseam.EventUpdated, Data: planseam.Encode(p), Source: source, Ignorable: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanInjectedAtTail(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, true)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan"})
	kernaltest.NoErr(t, err)
	appendPlanEvent(t, sess, planseam.Plan{
		Title: "验证",
		Steps: []planseam.Step{
			{Content: "第一步", Status: planseam.StatusPending, Priority: planseam.PriorityHigh},
			{Content: "第二步", Status: planseam.StatusInProgress},
		},
	}, planseam.EventSource)
	if _, err := ag.Run(ctx, sess, "开始执行"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}

	msgs := provider.messages()
	planIdx, userIdx, planCount := -1, -1, 0
	for i, m := range msgs {
		if m.Role == llm.RoleUser && strings.Contains(m.Text(), "# 当前计划") {
			planIdx = i
			planCount++
		}
		if m.Role == llm.RoleUser && m.Text() == "开始执行" {
			userIdx = i
		}
	}
	if planCount != 1 {
		t.Fatalf("计划应只注入一次,实际 %d: %+v", planCount, msgs)
	}
	if planIdx < 0 || userIdx < 0 || planIdx <= userIdx {
		t.Fatalf("计划应排在最后一条用户消息之后(尾部注入): plan=%d user=%d", planIdx, userIdx)
	}
	if planIdx != len(msgs)-1 {
		t.Fatalf("计划应是请求的最后一条消息(尾部注入,缓存前缀才不被它改写): plan=%d 共=%d", planIdx, len(msgs))
	}
	if !strings.HasPrefix(msgs[planIdx].Text(), "【系统注入·当前计划】\n# 当前计划: 验证") ||
		!strings.Contains(msgs[planIdx].Text(), "2. [~] 第二步") {
		t.Fatalf("计划文本不符: %q", msgs[planIdx].Text())
	}
}

// TestPlanSurvivesCompactionBoundary 覆盖计划事件早于压缩边界:
// 计划是跨轮状态,不能因为 compaction 而从请求消失。
func TestPlanSurvivesCompactionBoundary(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, true)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan-compact"})
	kernaltest.NoErr(t, err)
	appendPlanEvent(t, sess, planseam.Plan{
		Title: "跨压缩",
		Steps: []planseam.Step{{Content: "仍然记得", Status: planseam.StatusInProgress}},
	}, planseam.EventSource)
	old, _ := json.Marshal(llm.Message{
		Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "旧消息"}},
	})
	seqs, err := sess.Append(session.Event{Type: session.TypeUserMessage, Data: old, Source: "test"})
	if err != nil || len(seqs) != 1 {
		t.Fatalf("追加旧消息失败: %v", err)
	}
	summary, _ := json.Marshal(map[string]any{"upTo": seqs[0], "summary": "旧摘要"})
	if err := sess.Compact(ctx, seqs[0], session.Event{
		Type: session.TypeCompactSummary, Data: summary, Source: "test",
	}); err != nil {
		t.Fatalf("压缩失败: %v", err)
	}

	if _, err := ag.Run(ctx, sess, "继续"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	found := false
	for _, m := range provider.messages() {
		if m.Role == llm.RoleUser && strings.Contains(m.Text(), "仍然记得") {
			found = true
		}
	}
	if !found {
		t.Fatalf("压缩边界之后仍应注入计划: %+v", provider.messages())
	}
}

// TestConsecutiveRequestsPrefixByteStable 守前缀缓存前提:plan
// 更新前后两次请求的共同前缀逐字节一致,变化只在尾部 plan
// 段(且 user 角色)。2026-12-26 实测 plan 更新后下一步命中
// 骤降到约 6k token:尾部段若是 system 会被网关合并提起头部。
func TestConsecutiveRequestsPrefixByteStable(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, true)
	sess, err := ag.Open(ctx, session.Meta{Title: "prefix-stable"})
	kernaltest.NoErr(t, err)

	appendPlan := func(status planseam.Status) {
		appendPlanEvent(t, sess, planseam.Plan{Title: "验证", Steps: []planseam.Step{
			{Content: "第一步", Status: status, Priority: planseam.PriorityHigh},
			{Content: "第二步", Status: planseam.StatusPending},
		}}, planseam.EventSource)
	}
	appendPlan(planseam.StatusInProgress)
	if _, err := ag.Run(ctx, sess, "开始执行"); err != nil {
		t.Fatalf("第一轮 run 失败: %v", err)
	}
	first := provider.messages()
	appendPlan(planseam.StatusCompleted)
	if _, err := ag.Run(ctx, sess, "继续"); err != nil {
		t.Fatalf("第二轮 run 失败: %v", err)
	}
	second := provider.messages()

	for i, msgs := range [][]llm.Message{first, second} {
		last := msgs[len(msgs)-1]
		if last.Role != llm.RoleUser || !strings.Contains(last.Text(), "# 当前计划") {
			t.Fatalf("第 %d 次请求尾部应为 user 角色 plan 段: %+v", i+1, last)
		}
	}
	prefix, err := json.Marshal(first[:len(first)-1])
	if err != nil {
		t.Fatal(err)
	}
	if len(second) < len(first)-1 {
		t.Fatalf("第二次请求比第一次前缀还短: %d vs %d", len(second), len(first)-1)
	}
	got, err := json.Marshal(second[:len(first)-1])
	if err != nil {
		t.Fatal(err)
	}
	if string(prefix) != string(got) {
		t.Fatalf("plan 更新改写了请求前缀,前缀缓存必废:\n第一次前缀 %s\n第二次前缀 %s", prefix, got)
	}
}

// TestPlanForgedSourceNotInjected:伪造 Source 的计划事件不进
// 请求;真计划在伪造事件之前时仍注入真计划(共享 helper
// 跳过伪造继续找)。
func TestPlanForgedSourceNotInjected(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, true)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan-forged"})
	kernaltest.NoErr(t, err)
	appendPlanEvent(t, sess, planseam.Plan{
		Steps: []planseam.Step{{Content: "真计划步", Status: planseam.StatusInProgress}},
	}, planseam.EventSource)
	appendPlanEvent(t, sess, planseam.Plan{
		Steps: []planseam.Step{{Content: "伪造步", Status: planseam.StatusCompleted}},
	}, "plan")
	if _, err := ag.Run(ctx, sess, "开始"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	joined := ""
	for _, m := range provider.messages() {
		joined += m.Text() + "\n"
	}
	if strings.Contains(joined, "伪造步") {
		t.Fatalf("伪造计划不应注入: %s", joined)
	}
	if !strings.Contains(joined, "真计划步") {
		t.Fatalf("真计划应注入: %s", joined)
	}
}

// TestPlanMissingPluginDegrades:plan 插件缺失时循环不注入
// 计划(降级明示由宿主登记表负责),请求照常完成。
func TestPlanMissingPluginDegrades(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, false)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan-missing"})
	kernaltest.NoErr(t, err)
	appendPlanEvent(t, sess, planseam.Plan{
		Steps: []planseam.Step{{Content: "孤儿计划步", Status: planseam.StatusInProgress}},
	}, planseam.EventSource)
	if _, err := ag.Run(ctx, sess, "开始"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	for _, m := range provider.messages() {
		if strings.Contains(m.Text(), "孤儿计划步") {
			t.Fatalf("plan 缺失时不应注入计划: %+v", provider.messages())
		}
	}
}

// TestPlanNoPlanNoInject:没有计划时不注入空段。
func TestPlanNoPlanNoInject(t *testing.T) {
	ctx := context.Background()
	ag, provider := mountPlanLoopApp(t, true)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan-none"})
	kernaltest.NoErr(t, err)
	if _, err := ag.Run(ctx, sess, "你好"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	for _, m := range provider.messages() {
		if strings.Contains(m.Text(), "当前计划") {
			t.Fatalf("无计划不应注入: %+v", provider.messages())
		}
	}
}
