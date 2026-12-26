package app

import (
	"strings"
	"testing"
)

func TestTaskGraphStatesAndProblems(t *testing.T) {
	m := &Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolFailed, Args: `{"description":"调研","taskId":"T1"}`},
		{Name: "subagent", State: ToolRunning, Args: `{"description":"实现","taskId":"T2","dependsOn":["T1"],"joinCondition":"T1 给出结论"}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"文档","taskId":"T3","dependsOn":["TX"]}`},
	}}
	nodes := TaskGraph(m)
	if len(nodes) != 3 || nodes[1].State != "blocked" {
		t.Fatalf("依赖失败应 blocked: %+v", nodes)
	}
	probs := strings.Join(TaskGraphProblems(nodes), ";")
	if !strings.Contains(probs, "被失败的依赖阻塞") || !strings.Contains(probs, "未声明的 TX") {
		t.Fatalf("问题清单: %s", probs)
	}
	lines := strings.Join(TaskGraphLines(nodes), "\n")
	if !strings.Contains(lines, "T2 实现") || !strings.Contains(lines, "汇合") {
		t.Fatalf("图行: %s", lines)
	}
	cycle := TaskGraph(&Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"a","taskId":"T1","dependsOn":["T2"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"b","taskId":"T2","dependsOn":["T1"]}`},
	}})
	if p := strings.Join(TaskGraphProblems(cycle), ";"); !strings.Contains(p, "成环") {
		t.Fatalf("应检出环: %s", p)
	}
	if TaskGraph(nil) != nil || TaskGraph(&Message{}) != nil {
		t.Fatal("无子任务图为空")
	}
}
