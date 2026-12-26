package app

import (
	"strings"
	"testing"
)

func TestModelRolesPreambleAndReport(t *testing.T) {
	if modelRolesPreamble(&Bot{}) != "" {
		t.Fatal("未配置分工应为空")
	}
	pre := modelRolesPreamble(&Bot{PlannerModel: "strong", ExecutorModel: "fast"})
	if !strings.Contains(pre, `role="planner"`) || !strings.Contains(pre, "fast") {
		t.Fatalf("preamble: %s", pre)
	}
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
