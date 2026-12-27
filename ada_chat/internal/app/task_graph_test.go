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
	probs := strings.Join(TaskGraphProblems(nodes, nil), ";")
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
	if p := strings.Join(TaskGraphProblems(cycle, nil), ";"); !strings.Contains(p, "成环") {
		t.Fatalf("应检出环: %s", p)
	}
	if TaskGraph(nil) != nil || TaskGraph(&Message{}) != nil {
		t.Fatal("无子任务图为空")
	}
}

// 批C:briefRefs/expectedOutput 解析并渲染;重复 taskId 两节点都保留
// 且进风险(不静默覆盖);briefRefs 悬空/形态不对、自依赖进风险;
// 兜底 id 避开已声明 id 不假报重复。
func TestTaskGraphBriefRefsExpectedAndValidation(t *testing.T) {
	brief := &TaskBrief{
		Deliverables: []BriefItem{{ID: "D1", Text: "改动"}},
		Acceptance:   []BriefItem{{ID: "A1", Text: "覆盖目标"}},
	}
	m := &Message{Brief: brief, Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"调研","taskId":"T1","briefRefs":["a1","D1"],"expectedOutput":"结论+文件:行证据"}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"复查","taskId":"T1","briefRefs":["A9","bogus"]}`},
		{Name: "subagent", State: ToolRunning, Args: `{"description":"自环","taskId":"T3","dependsOn":["T3","T1","T1"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"没声明 id"}`},
	}}
	nodes := TaskGraph(m)
	if len(nodes) != 4 {
		t.Fatalf("重复 taskId 两节点都应保留: %+v", nodes)
	}
	if len(nodes[0].BriefRefs) != 2 || nodes[0].BriefRefs[0] != "A1" || nodes[0].Expected != "结论+文件:行证据" {
		t.Fatalf("briefRefs/expectedOutput 应解析进节点: %+v", nodes[0])
	}
	if nodes[3].ID == "T1" || nodes[3].ID == "T3" {
		t.Fatalf("兜底 id 应避开已声明 id: %s", nodes[3].ID)
	}
	if len(nodes[2].DependsOn) != 2 {
		t.Fatalf("依赖应去重且保留自依赖: %v", nodes[2].DependsOn)
	}
	lines := strings.Join(TaskGraphLines(nodes), "\n")
	for _, want := range []string{"契约 A1,D1", "预期：结论+文件:行证据"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("图行应呈现 %q:\n%s", want, lines)
		}
	}
	probs := strings.Join(TaskGraphProblems(nodes, brief), ";")
	for _, want := range []string{"taskId 重复：T1", "不存在的契约条目 A9", "「bogus」形态不对", "依赖自己"} {
		if !strings.Contains(probs, want) {
			t.Fatalf("风险应含 %q: %s", want, probs)
		}
	}
	if strings.Count(probs, "taskId 重复") != 1 {
		t.Fatalf("重复只报一次: %s", probs)
	}
	// 无契约时悬空无从判定,只报形态,不误报 A9。
	probsNoBrief := strings.Join(TaskGraphProblems(nodes, nil), ";")
	if strings.Contains(probsNoBrief, "A9") || !strings.Contains(probsNoBrief, "bogus") {
		t.Fatalf("无契约只报形态: %s", probsNoBrief)
	}
	// 汇报风险接入:buildExecReport 把图校验带进 Risks。
	r := buildExecReport(nil, m, "")
	if !strings.Contains(strings.Join(r.Risks, ";"), "taskId 重复") {
		t.Fatalf("汇报风险应含任务图校验: %v", r.Risks)
	}
}
