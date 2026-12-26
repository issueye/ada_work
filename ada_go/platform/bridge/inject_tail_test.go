package bridge_test

// 注入位置决定缓存命中:容易变的那几块(记忆召回等)必须排在历史对话之后。
// 这里把记忆召回放进一条带历史的请求,钉住「易变块只能在历史之后」这条约定。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// mountVolatileInjectors 挂上易变注入替身(固定记忆段)。
// 记忆本身已改由宿主统一服务提供,这里只验证「易变块排在历史之后」。
func mountVolatileInjectors(t *testing.T) *kernaltest.App {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountStubMemory(t, app)
	return app
}

// TestVolatileInjectionsSitAtTail 守住缓存前提:
//
//	[system, 稳定注入块…, 历史对话…, 记忆召回]
//
// 记忆召回每次可能变,它排在对话之后 → 变动只让自身重算;
// 前面的 system / 技能 / 工具索引 / 整段历史对话仍在缓存前缀里。
func TestVolatileInjectionsSitAtTail(t *testing.T) {
	app := mountVolatileInjectors(t)

	req := &seamllm.Request{SessionID: "sess-tail", TurnID: "turn-1", Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "你是助手"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史第一轮"}}},
		{Role: seamllm.RoleAssistant, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "历史回复"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "请用中文回答这个问题"}}},
	}}
	out, err := app.Root().Waterfall(context.Background(), seamllm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	msgs := out.(*seamllm.Request).Messages

	memAt, lastUserAt := -1, -1
	for i, m := range msgs {
		text := m.Text()
		if strings.Contains(text, "【长期记忆】") {
			memAt = i
		}
		// 尾部注入本身是 user 角色(防网关合并 system 提起头部),所以
		// 「最后一条用户消息」按问题原文定位,不按角色找。
		if m.Role == seamllm.RoleUser && strings.Contains(text, "请用中文回答这个问题") {
			lastUserAt = i
		}
	}
	if memAt < 0 || lastUserAt < 0 {
		t.Fatalf("两块都要存在(mem=%d user=%d): %+v", memAt, lastUserAt, msgs)
	}
	if memAt <= lastUserAt {
		t.Fatalf("记忆召回(%d)必须排在最后一条用户消息(%d)之后: %+v", memAt, lastUserAt, msgs)
	}
	if memAt != len(msgs)-1 {
		t.Fatalf("记忆召回应是最后一块(实际 %d / 共 %d 条): %+v", memAt, len(msgs), msgs)
	}
	if msgs[memAt].Role != seamllm.RoleUser {
		t.Fatalf("尾部注入必须用 user 角色,system 会被网关合并提起头部废掉缓存: %+v", msgs[memAt])
	}
}
