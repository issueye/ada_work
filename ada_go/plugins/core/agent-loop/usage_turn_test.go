package agentloop_test

import (
	"context"
	"testing"
	"time"

	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// TestUsageLatestCallIsSeparateFromTurnTotal 守住「本轮累计」与「最近一次调用」
// 的区分：多次模型调用阶段，Result/UsageEvent 的 Usage 是累计，Last* 只反映末次。
func TestUsageLatestCallIsSeparateFromTurnTotal(t *testing.T) {
	steps := []replay.Step{
		{Response: llm.Response{
			Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "先查一下"}}},
			ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "not_mounted_tool"}},
			Finish:    llm.FinishToolCalls,
			Usage:     llm.Usage{InputTokens: 12, OutputTokens: 3, CacheRead: 5},
		}},
		{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
			Finish:  llm.FinishStop,
			Usage:   llm.Usage{InputTokens: 20, OutputTokens: 4, CacheRead: 15},
		}},
	}
	ag, _, usageEvents := mountTurn(t, steps)
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{Title: "usage-latest"})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	res, err := ag.Run(ctx, sess, "继续")
	if err != nil {
		t.Fatalf("跑一轮失败: %v", err)
	}
	if res.Usage.InputTokens != 32 || res.Usage.OutputTokens != 7 || res.Usage.CacheRead != 20 {
		t.Fatalf("Usage 应累计两次调用: %+v", res.Usage)
	}
	if res.LastInputTokens != 20 || res.LastCacheRead != 15 {
		t.Fatalf("Last* 应只保留最近一次调用: %+v", res)
	}

	var last seamagent.UsageEvent
	for i := 0; i < 2; i++ {
		select {
		case ev := <-usageEvents:
			if ev.Usage.InputTokens == 12 && (ev.LastInputTokens != 12 || ev.LastCacheRead != 5) {
				t.Fatalf("第一次 UsageEvent 的 Last* 不对: %+v", ev)
			}
			if ev.Usage.InputTokens == 32 && (ev.LastInputTokens != 20 || ev.LastCacheRead != 15) {
				t.Fatalf("第二次 UsageEvent 的 Last* 不对: %+v", ev)
			}
			last = ev
		case <-time.After(2 * time.Second):
			t.Fatal("没有收到第二次 agent/usage")
		}
	}
	if last.Usage.InputTokens != 32 || last.LastInputTokens != 20 || last.LastCacheRead != 15 {
		t.Fatalf("最后的 UsageEvent 应为累计 32、最近一次 20/15: %+v", last)
	}
}
