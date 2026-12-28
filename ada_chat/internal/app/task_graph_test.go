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

// 批 E:会话级任务图合并——跨轮引用上轮 taskId 不报未声明、
// 跨轮重声明=更新同一节点(留空保留旧依赖)、状态认最新声明、
// 同轮重复仍报且之后单声明合并回一个、未声明节点 U 兜底不合并。
func TestSessionTaskGraphMerge(t *testing.T) {
	turn1 := &Message{ID: 11, Role: RoleAssistant, Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"调研","taskId":"T1","expectedOutput":"结论"}`},
		{Name: "subagent", State: ToolFailed, Args: `{"description":"实现","taskId":"T2","dependsOn":["T1"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"没声明"}`},
	}}
	turn2 := &Message{ID: 22, Role: RoleAssistant, Streaming: true, Tools: []*ToolCall{
		// 跨轮引用上轮 T1/T2:不重声明上游。
		{Name: "subagent", State: ToolRunning, Args: `{"description":"文档","taskId":"T3","dependsOn":["T1"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"汇合","taskId":"T4","dependsOn":["T2"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"也没声明"}`},
	}}
	s := &Session{ID: 1, Messages: []*Message{
		{ID: 10, Role: RoleUser, Text: "做"}, turn1,
		{ID: 21, Role: RoleUser, Text: "继续"}, turn2,
	}}
	nodes := SessionTaskGraph(s)
	if len(nodes) != 6 {
		t.Fatalf("合并节点数应为 6(T1-T4+2 未声明): %+v", nodes)
	}
	byID := map[string]TaskNode{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	if byID["T1"].State != "done" || byID["T3"].State != "running" {
		t.Fatalf("上轮已完成保持、下游依赖已满足应运行中: %+v", nodes)
	}
	if byID["T4"].State != "done" {
		t.Fatalf("已完成节点不因依赖失败改状态: %+v", byID["T4"])
	}
	if byID["U1"].Declared || byID["U2"].Declared || byID["U1"].Label == byID["U2"].Label {
		t.Fatalf("未声明节点应 U 兜底且不合并: %+v", nodes)
	}
	// 跨轮引用不再报未声明;T2 失败是上轮问题,本轮风险不重复刷。
	probs := strings.Join(SessionTaskGraphProblems(s, turn2), ";")
	if strings.Contains(probs, "未声明") {
		t.Fatalf("跨轮引用上轮 taskId 不应报未声明: %s", probs)
	}
	// 合并到 turn1 为止不含后续节点(回看旧轮口径)。
	if got := SessionTaskGraphThrough(s, turn1); len(got) != 3 {
		t.Fatalf("through turn1 应只有 3 节点: %+v", got)
	}
	// 调度建议:已完成勿重派 + 失败待处理;全完成时为空。
	advice := TaskGraphAdvice(nodes)
	for _, want := range []string{"已完成勿重派", "T1", "失败待处理", "T2"} {
		if !strings.Contains(advice, want) {
			t.Fatalf("调度建议应含 %q: %s", want, advice)
		}
	}
	if TaskGraphAdvice([]TaskNode{{ID: "T1", State: "done"}}) != "" {
		t.Fatal("全完成不应给调度建议占上下文")
	}
	// preamble 现状:带合并现状与建议,首轮无图只带静态口径。
	pre := taskGraphPreambleFor(s)
	for _, want := range []string{"本会话任务图现状", "调度建议", "可直接引用上轮声明的"} {
		if !strings.Contains(pre, want) {
			t.Fatalf("preamble 应含 %q:\n%s", want, pre)
		}
	}
	if pre := taskGraphPreambleFor(&Session{}); strings.Contains(pre, "现状") {
		t.Fatalf("无图不应带现状段: %s", pre)
	}
	lines := strings.Join(TaskGraphLines(nodes), "\n")
	if !strings.Contains(lines, "第1轮") || !strings.Contains(lines, "未声明 taskId") {
		t.Fatalf("图行应明示合并来源轮次与未声明:\n%s", lines)
	}
}

// 批 E:跨轮重声明更新口径——状态/标签认最新,dependsOn 留空
// 保留旧值、非空覆盖;同轮重复保留并报,之后单声明合并回一个。
func TestSessionTaskGraphRedeclareAndDuplicate(t *testing.T) {
	mk := func(id int, tools ...*ToolCall) *Message {
		return &Message{ID: id, Role: RoleAssistant, Tools: tools}
	}
	s := &Session{Messages: []*Message{
		mk(1,
			&ToolCall{Name: "subagent", State: ToolDone, Args: `{"description":"上游","taskId":"T1"}`},
			&ToolCall{Name: "subagent", State: ToolFailed, Args: `{"description":"实现","taskId":"T2","dependsOn":["T1"],"joinCondition":"T1 结论"}`},
		),
		// 重试 T2:不重申 dependsOn/joinCondition,应保留。
		mk(2, &ToolCall{Name: "subagent", State: ToolRunning, Args: `{"description":"实现重试","taskId":"T2"}`}),
	}}
	s.Messages[1].Streaming = true // 重试轮正在生成,T2 才算运行中
	nodes := SessionTaskGraph(s)
	if len(nodes) != 2 || nodes[1].ID != "T2" || nodes[1].State != "running" ||
		nodes[1].Label != "实现重试" || len(nodes[1].DependsOn) != 1 || nodes[1].DependsOn[0] != "T1" ||
		nodes[1].JoinCondition != "T1 结论" || nodes[1].Turns != 2 || nodes[1].TurnSeq != 2 {
		t.Fatalf("跨轮重声明应更新同一节点且留空保留旧值: %+v", nodes)
	}
	if p := strings.Join(SessionTaskGraphProblems(s, s.Messages[1]), ";"); strings.Contains(p, "重复") {
		t.Fatalf("跨轮重声明不是重复: %s", p)
	}
	// 下游等重试中的 T2;T2 再失败则下游新阻塞进本轮风险。
	s.Messages = append(s.Messages,
		mk(3, &ToolCall{Name: "subagent", State: ToolDone, Args: `{"description":"汇合","taskId":"T3","dependsOn":["T2"]}`}),
		mk(4, &ToolCall{Name: "subagent", State: ToolFailed, Args: `{"description":"实现再试","taskId":"T2"}`}),
	)
	// T3 已完成不改状态;换一个未完成下游验证新阻塞。
	s.Messages[2].Tools[0].State = ToolRunning
	nodes = SessionTaskGraph(s)
	var t3 TaskNode
	for _, n := range nodes {
		if n.ID == "T3" {
			t3 = n
		}
	}
	if t3.State != "blocked" {
		t.Fatalf("依赖本轮新失败应阻塞旧下游: %+v", nodes)
	}
	if p := strings.Join(SessionTaskGraphProblems(s, s.Messages[3]), ";"); !strings.Contains(p, "被失败的依赖阻塞") {
		t.Fatalf("新阻塞应进本轮风险: %s", p)
	}
	// 同轮重复:保留两个并报;下一轮单声明合并回一个不再报。
	dup := &Session{Messages: []*Message{
		mk(1,
			&ToolCall{Name: "subagent", State: ToolDone, Args: `{"description":"甲","taskId":"T1"}`},
			&ToolCall{Name: "subagent", State: ToolDone, Args: `{"description":"乙","taskId":"T1"}`},
		),
	}}
	if got := SessionTaskGraph(dup); len(got) != 2 {
		t.Fatalf("同轮重复两节点都保留: %+v", got)
	}
	if p := strings.Join(SessionTaskGraphProblems(dup, dup.Messages[0]), ";"); !strings.Contains(p, "taskId 重复") {
		t.Fatalf("同轮重复应报: %s", p)
	}
	dup.Messages = append(dup.Messages,
		mk(2, &ToolCall{Name: "subagent", State: ToolDone, Args: `{"description":"甲定版","taskId":"T1"}`}))
	got := SessionTaskGraph(dup)
	if len(got) != 1 || got[0].Label != "甲定版" {
		t.Fatalf("之后单声明应合并回一个节点: %+v", got)
	}
	if p := strings.Join(SessionTaskGraphProblems(dup, dup.Messages[1]), ";"); strings.Contains(p, "重复") {
		t.Fatalf("合并后旧重复不重复报: %s", p)
	}
	// 续跑提示带调度建议;无未完成节点不加。
	text := appendTaskGraphAdvice(s, s.Messages[3], "继续")
	if !strings.Contains(text, "【会话任务图】") || !strings.Contains(text, "调度建议") {
		t.Fatalf("续跑提示应带调度建议: %s", text)
	}
	if got := appendTaskGraphAdvice(dup, dup.Messages[1], "继续"); got != "继续" {
		t.Fatalf("图全完成续跑提示不加建议: %s", got)
	}
}

// 派发修复批2:schema 失败派发不建节点,同轮同 taskId 重试
// 只留一次不报重复;真失败后重派合并同一节点。
func TestTaskGraphFailedDispatchNoNode(t *testing.T) {
	m := &Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolFailed, Result: "ESCHEMA: $.agent 不在枚举范围内",
			Args: `{"description":"克隆","taskId":"T1","agent":"executor"}`},
		{Name: "subagent", State: ToolDone, Details: `{"subagent":{"childSessionId":"c1"}}`,
			Args: `{"description":"克隆","taskId":"T1","agent":"execute"}`},
	}}
	nodes := TaskGraph(m)
	if len(nodes) != 1 || nodes[0].State != "done" {
		t.Fatalf("失败派发不应建节点: %+v", nodes)
	}
	if probs := strings.Join(TaskGraphProblems(nodes, nil), ";"); strings.Contains(probs, "重复") {
		t.Fatalf("重试不应报重复: %s", probs)
	}
	m2 := &Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolFailed, Result: "子代理失败", Details: `{"subagent":{"childSessionId":"c1"}}`,
			Args: `{"description":"克隆","taskId":"T1"}`},
		{Name: "subagent", State: ToolDone, Details: `{"subagent":{"childSessionId":"c2"}}`,
			Args: `{"description":"克隆重试","taskId":"T1"}`},
	}}
	nodes = TaskGraph(m2)
	if len(nodes) != 1 || nodes[0].Label != "克隆重试" || nodes[0].State != "done" {
		t.Fatalf("真失败后同 id 重派应合并: %+v", nodes)
	}
}
