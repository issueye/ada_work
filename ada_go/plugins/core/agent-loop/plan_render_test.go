package agentloop_test

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"

	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// recordProvider 记录最后一次请求,用于断言计划被注入且位置正确。
type recordProvider struct {
	mu   sync.Mutex
	last llm.Request
}

func (p *recordProvider) Name() string { return "record" }
func (p *recordProvider) Version() int { return 1 }
func (p *recordProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "record", ContextWindow: 8192}}, nil
}

func (p *recordProvider) response() llm.Response {
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
		Finish:  llm.FinishStop,
	}
}

func (p *recordProvider) capture(req llm.Request) {
	p.mu.Lock()
	p.last = req
	p.mu.Unlock()
}

func (p *recordProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.capture(req)
	return p.response(), nil
}

func (p *recordProvider) Stream(_ context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	p.capture(req)
	if onDelta != nil {
		_ = onDelta(llm.Delta{Kind: llm.DeltaText, Text: "ok"})
	}
	return p.response(), nil
}

func (p *recordProvider) messages() []llm.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.Message(nil), p.last.Messages...)
}

func TestPlanInjectedAtTail(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mount := func(p contract.Plugin) {
		t.Helper()
		f, err := app.Plugin(p, contract.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	mount(session.Plugin())
	mount(memory.Plugin())
	mount(prompts.Plugin())
	mount(llm.Plugin())
	mount(tools.Plugin())
	mount(agentloop.Plugin())

	rawLLM, err := app.Root().Service("llm")
	if err != nil {
		t.Fatal(err)
	}
	provider := &recordProvider{}
	if _, err := rawLLM.(*llm.Registry).Register(provider); err != nil {
		t.Fatal(err)
	}

	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatal(err)
	}
	ag := raw.(*agentloop.Agent)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	p := planseam.Plan{
		Title: "验证",
		Steps: []planseam.Step{
			{Content: "第一步", Status: planseam.StatusPending, Priority: planseam.PriorityHigh},
			{Content: "第二步", Status: planseam.StatusInProgress},
		},
	}
	if _, err := sess.Append(session.Event{
		Type: planseam.EventUpdated, Data: planseam.Encode(p), Source: "test", Ignorable: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(ctx, sess, "开始执行"); err != nil {
		t.Fatalf("run 失败: %v", err)
	}

	msgs := provider.messages()
	planIdx, userIdx, planCount := -1, -1, 0
	for i, m := range msgs {
		if m.Role == llm.RoleSystem && strings.Contains(m.Text(), "# 当前计划") {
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
	if !strings.Contains(msgs[planIdx].Text(), "2. [~] 第二步") {
		t.Fatalf("计划文本不符: %q", msgs[planIdx].Text())
	}
}

// TestPlanSurvivesCompactionBoundary 覆盖计划事件早于压缩边界的情况:
// 计划是跨轮状态,不能因为 compaction 而从 system prompt 消失。
func TestPlanSurvivesCompactionBoundary(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mount := func(p contract.Plugin) {
		t.Helper()
		f, err := app.Plugin(p, contract.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	mount(session.Plugin())
	mount(memory.Plugin())
	mountSessionStats(t, app)
	mount(prompts.Plugin())
	mount(llm.Plugin())
	mount(tools.Plugin())
	mount(agentloop.Plugin())

	rawLLM, err := app.Root().Service("llm")
	if err != nil {
		t.Fatal(err)
	}
	provider := &recordProvider{}
	if _, err := rawLLM.(*llm.Registry).Register(provider); err != nil {
		t.Fatal(err)
	}
	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatal(err)
	}
	ag := raw.(*agentloop.Agent)
	sess, err := ag.Open(ctx, session.Meta{Title: "plan-compact"})
	if err != nil {
		t.Fatal(err)
	}
	plan := planseam.Plan{
		Title: "跨压缩",
		Steps: []planseam.Step{{Content: "仍然记得", Status: planseam.StatusInProgress}},
	}
	if _, err := sess.Append(session.Event{
		Type: planseam.EventUpdated, Data: planseam.Encode(plan), Source: "test", Ignorable: true,
	}); err != nil {
		t.Fatal(err)
	}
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
	msgs := provider.messages()
	found := false
	for _, m := range msgs {
		if m.Role == llm.RoleSystem && strings.Contains(m.Text(), "仍然记得") {
			found = true
		}
	}
	if !found {
		t.Fatalf("压缩边界之后仍应注入计划: %+v", msgs)
	}
}
