package app

import (
	"strings"
	"testing"
)

// 分工提示文本下沉 robot-dispatch 后宿主只守用量汇总与实例键;
// 提示注入的等价/降级三态在插件测试与降级登记测试里守。
func TestModelRolesReport(t *testing.T) {
	s := &Session{Usage: &Usage{Model: "strong", InputTokens: 100, OutputTokens: 10, CacheRead: 80}}
	m := &Message{Tools: []*ToolCall{{Name: "subagent", State: ToolDone,
		Details: `{"subagent":{"model":"fast","role":"executor","usage":{"inputTokens":50,"outputTokens":5}}}`}}}
	lines := reportModelUsage(s, m)
	joined := strings.Join(lines, ";")
	if !strings.Contains(joined, "strong") || !strings.Contains(joined, "executor · fast") {
		t.Fatalf("按模型汇总: %v", lines)
	}
	if InstanceKey(&Bot{Workspace: "/tmp/x"}) == InstanceKey(&Bot{Workspace: "/tmp/x", PlannerModel: "strong"}) {
		t.Fatal("分工模型应进实例键,换分工换进程")
	}
}
