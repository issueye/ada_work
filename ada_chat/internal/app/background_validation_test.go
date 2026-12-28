package app

import (
	"strings"
	"testing"
)

// 派发修复批5:后台验证未回标未完成;wait 拿到终态后不标。
func TestPendingBackgroundValidations(t *testing.T) {
	run := &ToolCall{Name: "background_run", State: ToolDone,
		Args:   `{"command":"go vet ./... && go test ./..."}`,
		Result: "已启动后台任务 job-1\n命令: go vet ./..."}
	m := &Message{Tools: []*ToolCall{run}}
	pending := pendingBackgroundValidations(m)
	if len(pending) != 1 || !strings.Contains(pending[0], "job-1") {
		t.Fatalf("未回后台验证应检出: %v", pending)
	}
	m.Tools = append(m.Tools, &ToolCall{Name: "background_wait", State: ToolDone,
		Args: `{"id":"job-1"}`, Result: "job-1 done · exit=0"})
	if pending := pendingBackgroundValidations(m); len(pending) != 0 {
		t.Fatalf("wait 终态后不应再标未回: %v", pending)
	}
	// 非验证后台任务不进清单。
	m2 := &Message{Tools: []*ToolCall{{Name: "background_run", State: ToolDone,
		Args: `{"command":"sleep 60"}`, Result: "已启动后台任务 job-2"}}}
	if pending := pendingBackgroundValidations(m2); len(pending) != 0 {
		t.Fatalf("非验证任务不应进清单: %v", pending)
	}
}
