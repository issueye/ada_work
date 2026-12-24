package agentloop_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// mountTurn 搭一个只回一句「ok」的最小 agent,并把 agent/turn-end 收进通道。
func mountTurn(t *testing.T, steps []replay.Step) (*agentloop.Agent, <-chan seamagent.TurnEndEvent, <-chan seamagent.UsageEvent) {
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
	mountSessionStats(t, app)
	mount("seam-prompts", nil)
	mount("seam-llm", nil)
	mount("llm-replay", map[string]any{
		"steps":        steps,
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	mount("seam-tools", nil)
	mount("agent-loop", map[string]any{"model": "replay"})

	events := make(chan seamagent.TurnEndEvent, 4)
	app.Root().On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
			events <- ev
		}
		return nil, nil
	})
	usageEvents := make(chan seamagent.UsageEvent, 8)
	app.Root().On(seamagent.EventUsage, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if ev, ok := args[0].(seamagent.UsageEvent); ok {
			usageEvents <- ev
		}
		return nil, nil
	})

	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatalf("取 agent 服务失败: %v", err)
	}
	ag, ok := raw.(*agentloop.Agent)
	if !ok {
		t.Fatalf("agent 服务类型不对: %T", raw)
	}
	return ag, events, usageEvents
}

// 一轮正常结束必须广播 agent/turn-end:回顾类插件只有这一个起点。
func TestTurnEndEventOnDone(t *testing.T) {
	oneStep := []replay.Step{{Response: llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
		Finish:  llm.FinishStop,
		Usage:   llm.Usage{InputTokens: 12, OutputTokens: 3},
	}}}
	ag, events, usage := mountTurn(t, oneStep)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "turn-end"})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	if _, err := ag.Run(ctx, sess, "你好"); err != nil {
		t.Fatalf("跑一轮失败: %v", err)
	}
	select {
	case ev := <-events:
		if ev.State != string(session.TurnDone) {
			t.Fatalf("state 应为 done,实际 %q", ev.State)
		}
		if ev.SessionID != sess.ID() || ev.TurnID == "" {
			t.Fatalf("坐标不完整: %+v", ev)
		}
		if ev.UserText != "你好" || ev.AssistantText != "ok" {
			t.Fatalf("文本不正确: %+v", ev)
		}
		if ev.Model != "replay" || ev.Steps != 1 {
			t.Fatalf("模型/步数不正确: %+v", ev)
		}
		if ev.Usage.InputTokens != 12 || ev.Usage.OutputTokens != 3 {
			t.Fatalf("用量没有透传: %+v", ev.Usage)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 agent/turn-end")
	}

	// 同一次模型调用后还要广播 agent/usage:宿主用量行据此实时刷新。
	select {
	case ev := <-usage:
		if ev.SessionID != sess.ID() || ev.TurnID == "" || ev.Step != 1 {
			t.Fatalf("用量事件坐标不完整: %+v", ev)
		}
		if ev.Usage.InputTokens != 12 || ev.Usage.OutputTokens != 3 {
			t.Fatalf("用量事件 token 不符: %+v", ev.Usage)
		}
		if ev.ContextUsed != 15 || ev.ContextWindow != 8192 || ev.Model != "replay" {
			t.Fatalf("用量事件上下文/模型不符: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 agent/usage")
	}
}

// 中止的一轮也要广播,并带上 aborted:驱动据此跳过回顾,避免把错误当教训。
func TestTurnEndEventOnAbort(t *testing.T) {
	// 回放脚本为空:模型调用失败,这一轮走 abort 路径。
	ag, events, _ := mountTurn(t, nil)
	ctx := context.Background()
	sess, err := ag.Open(context.Background(), session.Meta{Title: "aborted"})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	if _, err := ag.Run(ctx, sess, "你好"); err == nil {
		t.Fatal("已取消的上下文应当中止这一轮")
	}
	select {
	case ev := <-events:
		if ev.State != string(session.TurnAborted) {
			t.Fatalf("state 应为 aborted,实际 %q", ev.State)
		}
		if ev.UserText != "你好" || ev.AssistantText != "" {
			t.Fatalf("中止事件的文本不正确: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到中止的 agent/turn-end")
	}
}
