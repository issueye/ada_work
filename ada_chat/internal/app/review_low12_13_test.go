package app

// 赵云评审低 12+低 13 回归:映射残余与其余项逐条守住。

import (
	"strings"
	"testing"
	"time"
)

// 低12:契约核对任一关联步完成不能掩盖其它关联步未完成。
func TestCheckBriefAllLinkedStepsMustFinish(t *testing.T) {
	brief := &TaskBrief{Acceptance: []BriefItem{{ID: "A1", Text: "覆盖目标", Kind: BriefItemCustom}}}
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "已完成步", Status: "completed", Evidence: "改动文件 a.go", BriefRefs: []string{"A01"}},
		{ID: "s2", Content: "未完成步", Status: "in_progress", BriefRefs: []string{"A1"}},
	}}}
	m := &Message{Brief: brief, Text: "做了一半。", Tools: []*ToolCall{
		{Name: "edit_file", State: ToolDone, Args: `{"path":"a.go","old":"x","new":"y"}`},
	}}
	r := buildExecReport(s, m, "")
	if len(r.Checks) != 1 || r.Checks[0].Done || r.Checks[0].State != "unfinished" {
		t.Fatalf("一完成一未完成应判未完成: %+v", r.Checks)
	}
	if !strings.Contains(r.Checks[0].Evidence, "1/2") {
		t.Fatalf("证据应明示完成比例: %q", r.Checks[0].Evidence)
	}
	// A01 归一关联 A1:两步都完成时判完成(低13 三处口径)。
	s.Todo.Steps[1].Status = "completed"
	s.Todo.Steps[1].Evidence = "改动文件 a.go"
	r = buildExecReport(s, m, "")
	if !r.Checks[0].Done {
		t.Fatalf("全部关联步完成应判完成: %+v", r.Checks)
	}
}

// 低12:plan 步 id 删除后不复用;同内容重排不交换身份。
func TestTodoStepIDNoReuseAndSameContentReorder(t *testing.T) {
	old := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "甲", Status: "completed"},
		{ID: "s2", Content: "乙", Status: "pending"},
	}, NextStepSeq: 3}
	// 删乙后加新步:不能复用 s2。
	next := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "甲", Status: "completed"},
		{Content: "丙", Status: "pending"},
	}}
	assignTodoStepIDs(old, next)
	if next.Steps[1].ID != "s3" {
		t.Fatalf("新步应发 s3 不复用已删 s2: %s", next.Steps[1].ID)
	}
	// 再删丙(只剩 s1,高水位在 NextStepSeq),新步仍不回退。
	old2 := &Todo{Steps: []TodoStep{{ID: "s1", Content: "甲"}}, NextStepSeq: next.NextStepSeq}
	next2 := &Todo{Steps: []TodoStep{{ID: "s1", Content: "甲"}, {Content: "丁"}}}
	assignTodoStepIDs(old2, next2)
	if next2.Steps[1].ID == "s2" || next2.Steps[1].ID == "s3" {
		t.Fatalf("高水位后新步不应复用旧号: %s", next2.Steps[1].ID)
	}
	// 同内容两步重排(状态/证据不同):身份跟内容签名走,不交换。
	old3 := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "测试", Status: "completed", Evidence: "go test 通过"},
		{ID: "s2", Content: "测试", Status: "pending"},
	}}
	next3 := &Todo{Steps: []TodoStep{
		{Content: "测试", Status: "pending"},
		{Content: "测试", Status: "completed", Evidence: "go test 通过"},
	}}
	assignTodoStepIDs(old3, next3)
	if next3.Steps[0].ID != "s2" || next3.Steps[1].ID != "s1" {
		t.Fatalf("同内容重排不应交换身份: %s %s", next3.Steps[0].ID, next3.Steps[1].ID)
	}
}

// 低12:BotTask briefRefs 悬空/已取代校验;幂等命中新 refs 不静默丢。
func TestBotTaskBriefRefsDanglingSupersededIdempotent(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	a.Sessions = append(a.Sessions, &Session{ID: 900, BotID: leader.ID, Messages: []*Message{
		{ID: 901, Role: RoleAssistant, Brief: &TaskBrief{
			Deliverables: []BriefItem{{ID: "D1", Text: "交付"}},
			Acceptance: []BriefItem{
				{ID: "A1", Text: "旧验收", SupersededBy: "A2"},
				{ID: "A2", Text: "新验收"},
			},
		}},
	}})
	if _, err := a.BotTaskAssignFull(leader.ID, member.ID, "悬空", "x", "", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"A9"}}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("悬空 briefRefs 应报错: %v", err)
	}
	if _, err := a.BotTaskAssignFull(leader.ID, member.ID, "已取代", "x", "", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"A1"}}); err == nil || !strings.Contains(err.Error(), "已被取代") {
		t.Fatalf("已取代 briefRefs 应报错: %v", err)
	}
	task, err := a.BotTaskAssignFull(leader.ID, member.ID, "正常", "x", "k-refs", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"A02"}})
	if err != nil || len(task.BriefRefs) != 1 || task.BriefRefs[0] != "A2" {
		t.Fatalf("A02 应归一 A2 派单: %+v %v", task, err)
	}
	// 同幂等键同 refs 返回原任务;不同 refs 明示拒绝不静默丢。
	again, err := a.BotTaskAssignFull(leader.ID, member.ID, "正常", "x", "k-refs", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"A2"}})
	if err != nil || again.ID != task.ID {
		t.Fatalf("同键同 refs 应幂等: %+v %v", again, err)
	}
	if _, err := a.BotTaskAssignFull(leader.ID, member.ID, "正常", "x", "k-refs", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"D1"}}); err == nil || !strings.Contains(err.Error(), "幂等键") {
		t.Fatalf("同键不同 refs 应明示拒绝: %v", err)
	}
	if _, err := a.BotTaskAssignFull(leader.ID, member.ID, "正常", "x", "k-refs", false, nil,
		BotTaskAssignOptions{}); err == nil {
		t.Fatal("同键去掉 refs 也应明示拒绝,不静默丢")
	}
}

// 低12:subagent 引用已取代条目进风险(与 plan 步同口径)。
func TestTaskGraphSupersededBriefRefRisk(t *testing.T) {
	brief := &TaskBrief{Acceptance: []BriefItem{
		{ID: "A1", Text: "旧", SupersededBy: "A2"},
		{ID: "A2", Text: "新"},
	}}
	nodes := TaskGraph(&Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"调研","taskId":"T1","briefRefs":["A1"]}`},
	}})
	probs := strings.Join(TaskGraphProblems(nodes, brief), ";")
	if !strings.Contains(probs, "已被取代的契约条目 A1") || !strings.Contains(probs, "改关联 A2") {
		t.Fatalf("subagent 已取代引用应进风险: %s", probs)
	}
}

// 低12:汇报重建不串后续轮 plan/用量;结构化阶段结论认续聊后新值。
func TestRebuildReportKeepsSnapshotPlanAndUsage(t *testing.T) {
	a := &App{}
	now := time.Now()
	m := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot, At: now,
		Text: "本轮结论。", Brief: &TaskBrief{Acceptance: []BriefItem{{ID: "A1", Text: "验收", Kind: BriefItemCustom}}},
		PlanSteps: []TodoStep{{ID: "s1", Content: "本轮步", Status: "completed", Evidence: "改动文件 a.go", BriefRefs: []string{"A1"}}},
		Report:    &ExecReport{Models: []string{"model-x：输入 100 · 输出 10"}, Cost: "输入 100 · 输出 10 token"},
		Tools:     []*ToolCall{{Name: "edit_file", State: ToolDone, Args: `{"path":"a.go","old":"x","new":"y"}`}},
	}
	s := &Session{ID: 1, Messages: []*Message{m, {ID: 3, Role: RoleUser, At: now.Add(time.Hour)}},
		Todo:  &Todo{Steps: []TodoStep{{ID: "s9", Content: "后续轮步", Status: "pending", UpdatedAt: now.Add(2 * time.Hour)}}},
		Usage: &Usage{Model: "model-y", InputTokens: 99999, OutputTokens: 8888},
	}
	a.rebuildExecReport(s, m)
	if len(m.Report.Models) != 1 || !strings.Contains(m.Report.Models[0], "model-x") {
		t.Fatalf("重建用量不应串后续轮: %v", m.Report.Models)
	}
	joined := strings.Join(m.Report.Unfinished, ";")
	if strings.Contains(joined, "后续轮步") {
		t.Fatalf("重建 plan 不应串后续轮: %s", joined)
	}
	if len(m.Report.Checks) != 1 || !m.Report.Checks[0].Done {
		t.Fatalf("重建应认本轮 plan 快照核对: %+v", m.Report.Checks)
	}
	// 结构化阶段结论:续聊后 Details 更新,汇报认新结论。
	card := &ToolCall{Name: "subagent", State: ToolDone, Result: "旧结果\n\n【续聊】新结论",
		Details: `{"subagent":{"childSessionId":"c1","stageConclusion":"新结论","status":"ok"}}`}
	if got := subagentStageConclusion(card); got != "新结论" {
		t.Fatalf("阶段结论应为续聊新值: %q", got)
	}
}

// 低13:契约修订对账同数异文也判不一致。
func TestBriefAmendmentsEqualDeep(t *testing.T) {
	a := &TaskBrief{Acceptance: []BriefItem{{ID: "A1", Text: "旧", SupersededBy: "A2"}, {ID: "A2", Text: "新"}},
		Amendments: []BriefAmendment{{ID: "A2", Section: "acceptance", Text: "新", Supersedes: "A1", Reason: "r"}}}
	b := &TaskBrief{Acceptance: []BriefItem{{ID: "A1", Text: "旧"}, {ID: "A2", Text: "新"}},
		Amendments: []BriefAmendment{{ID: "A2", Section: "acceptance", Text: "新", Supersedes: "A1", Reason: "r"}}}
	if briefAmendmentsEqual(a, b) {
		t.Fatal("条数相同但取代关系不同应判不一致")
	}
	c := &TaskBrief{Acceptance: []BriefItem{{ID: "A1", Text: "旧", SupersededBy: "A2"}, {ID: "A2", Text: "新"}},
		Amendments: []BriefAmendment{{ID: "A2", Section: "acceptance", Text: "异文", Supersedes: "A1", Reason: "r"}}}
	if briefAmendmentsEqual(a, c) {
		t.Fatal("修订文本不同应判不一致")
	}
	if !briefAmendmentsEqual(a, a) {
		t.Fatal("同份应相等")
	}
}

// 低13:环检测报全部环;传递阻塞进风险。
func TestTaskGraphAllCyclesAndTransitiveBlocked(t *testing.T) {
	nodes := TaskGraph(&Message{Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"a","taskId":"T1","dependsOn":["T2"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"b","taskId":"T2","dependsOn":["T1"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"c","taskId":"T3","dependsOn":["T4"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"d","taskId":"T4","dependsOn":["T3"]}`},
	}})
	probs := strings.Join(TaskGraphProblems(nodes, nil), ";")
	if strings.Count(probs, "依赖成环") != 2 {
		t.Fatalf("两个环都应报: %s", probs)
	}
	// 传递阻塞:本轮 A 失败 -> 旧 B blocked -> 旧 C blocked,C 也报。
	s := &Session{ID: 1, Messages: []*Message{
		{ID: 1, Role: RoleAssistant, Tools: []*ToolCall{
			{Name: "subagent", State: ToolRunning, Args: `{"description":"上游","taskId":"TA"}`},
			{Name: "subagent", State: ToolRunning, Args: `{"description":"中游","taskId":"TB","dependsOn":["TA"]}`},
			{Name: "subagent", State: ToolRunning, Args: `{"description":"下游","taskId":"TC","dependsOn":["TB"]}`},
		}},
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{
			{Name: "subagent", State: ToolFailed, Args: `{"description":"上游","taskId":"TA"}`},
		}},
	}}
	probs = strings.Join(SessionTaskGraphProblems(s, s.Messages[1]), ";")
	if !strings.Contains(probs, "TC") || !strings.Contains(probs, "被失败的依赖阻塞") {
		t.Fatalf("传递阻塞的 TC 应进本轮风险: %s", probs)
	}
}

// 低13:InvalidRefs 清洗限长限量,不伪造汇报行。
func TestInvalidRefsSanitizedCapped(t *testing.T) {
	refs := []string{"bad\n风险：伪造行", strings.Repeat("x", 200)}
	for i := 0; i < 20; i++ {
		refs = append(refs, "bad"+strings.Repeat("y", i+1))
	}
	_, invalid := classifyBriefRefs(refs)
	if len(invalid) > 9 {
		t.Fatalf("InvalidRefs 应限量: %d %v", len(invalid), invalid)
	}
	for _, bad := range invalid {
		if strings.Contains(bad, "\n") || len([]rune(bad)) > 60 {
			t.Fatalf("InvalidRefs 应清洗限长: %q", bad)
		}
	}
	if !strings.Contains(strings.Join(invalid, ";"), "省略") {
		t.Fatalf("超量应明示省略数: %v", invalid)
	}
	// A01/A0 口径:A01 归一 A1,A0 不合法。
	valid, invalid := classifyBriefRefs([]string{"A01", "a1", "A0", "D02"})
	if len(valid) != 2 || valid[0] != "A1" || valid[1] != "D2" || len(invalid) != 1 {
		t.Fatalf("归一口径: valid=%v invalid=%v", valid, invalid)
	}
}

// 低13:未声明 U 节点建议不说同 taskId 重派。
func TestUndeclaredAdviceNoSameTaskID(t *testing.T) {
	nodes := []TaskNode{
		{ID: "U1", Label: "调研", State: "failed", rawState: "failed", Declared: false, TurnSeq: 1},
		{ID: "U2", Label: "实现", State: "interrupted", rawState: "interrupted", Declared: false, TurnSeq: 1},
	}
	advice := TaskGraphAdvice(nodes)
	if strings.Contains(advice, "同 taskId 重派") {
		t.Fatalf("未声明节点不应建议同 taskId 重派: %s", advice)
	}
	if !strings.Contains(advice, "不会合并") {
		t.Fatalf("应明示兜底 id 重派不会合并: %s", advice)
	}
	probs := strings.Join(TaskGraphProblems(nodes, nil), ";")
	if strings.Contains(probs, "同 taskId 重派") {
		t.Fatalf("中断风险不应建议同 taskId: %s", probs)
	}
}

// 低13:预算去重键含预算值,改预算同档重新提醒。
func TestBudgetDedupKeyIncludesBudgetValue(t *testing.T) {
	a := &App{Inbox: []*InboxEntry{
		{Key: "budget:1:2:100:1000"},
	}}
	if got := a.recordedBudgetTier(1, 2, 1000); got != 100 {
		t.Fatalf("同预算应认已记录档: %d", got)
	}
	if got := a.recordedBudgetTier(1, 2, 500); got != 0 {
		t.Fatalf("改预算后旧记录不应吞新提醒: %d", got)
	}
	// 旧键兼容:无预算值/无档键仍认。
	a.Inbox = []*InboxEntry{{Key: "budget:1:2:80"}, {Key: "budget:1:2"}}
	if got := a.recordedBudgetTier(1, 2, 500); got != 100 {
		t.Fatalf("旧键应兼容认档: %d", got)
	}
}

// 低13:契约折叠摘要同时明示未完成与未核对计数。
func TestChecksFoldSummaryShowsUnfinishedAndUnverified(t *testing.T) {
	r := &ExecReport{Checks: []BriefCheck{
		{ID: "A1", State: "done", Done: true},
		{ID: "A2", State: "unfinished"},
		{ID: "A3", State: "unverified"},
	}}
	summary, _ := ChecksFoldSummary(r)
	if !strings.Contains(summary, "1 项未完成") || !strings.Contains(summary, "1 项未核对") {
		t.Fatalf("折叠摘要应同时明示两计数: %q", summary)
	}
}
