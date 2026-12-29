package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// 同题一致:接活契约、先回复、preamble、plan 关联、汇报核对引用
// 同一目标与同一组条目 id。
func TestTaskBriefSameTopicAcrossAckPlanReport(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	main.ExecMode = ExecModeRobot
	a.ActiveID = main.ID
	a.Draft = "修托盘退出残留。验收：退出后无残留进程"
	a.Send() // 无引擎当场失败,但契约/先回复/preamble 已生成
	last := main.Messages[len(main.Messages)-1]
	if last.Brief == nil || !strings.Contains(last.Brief.Goal, "托盘退出") {
		t.Fatalf("接活应生成契约且目标同题: %+v", last.Brief)
	}
	for _, want := range []string{"目标：", "托盘退出", "交付：", "验收："} {
		if !strings.Contains(last.Ack, want) {
			t.Fatalf("先回复应按契约确认,缺 %q: %q", want, last.Ack)
		}
	}
	for _, want := range []string{"任务契约", last.Brief.Goal, "A1", "D1", "briefRefs", "expectedOutput", "退出后无残留进程"} {
		if !strings.Contains(main.PendingPreamble, want) {
			t.Fatalf("preamble 应带契约全文,缺 %q", want)
		}
	}
	// 用户明说的验收并入契约。
	found := false
	for _, it := range last.Brief.Acceptance {
		if strings.Contains(it.Text, "退出后无残留进程") {
			found = true
		}
	}
	if !found {
		t.Fatalf("明说验收应并入契约: %+v", last.Brief.Acceptance)
	}
	// plan 关联同一条目 id 后,汇报逐项核对同一组 id。
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "修退出链路", Status: "completed", Evidence: "go test ./... 通过", BriefRefs: []string{"A1", "D1"}},
		{Content: "跑全量验证", Status: "completed", Evidence: "go vet ./... 通过", BriefRefs: []string{"A2"}},
	}}}
	m := &Message{
		Brief: last.Brief,
		Text:  "托盘退出残留已修复。",
		Tools: []*ToolCall{
			{Name: "edit_file", State: ToolDone, Args: `{"path":"tray.go","old":"a\nb","new":"a\nc\nd"}`},
			{Name: "write_file", State: ToolDone, Args: `{"path":"your_files/ada-chat-windows-amd64.exe","content":"bin"}`},
			{Name: "run_shell", State: ToolDone, Args: `{"command":"go test ./... -count=1"}`, Result: "ok  ada_chat/internal/ui  1.2s"},
		},
	}
	r := buildExecReport(s, m, "")
	if len(r.Checks) != len(last.Brief.items()) {
		t.Fatalf("汇报应逐项核对全部契约条目: %+v", r.Checks)
	}
	byID := map[string]BriefCheck{}
	for _, ck := range r.Checks {
		byID[ck.ID] = ck
	}
	if !byID["A1"].Done || !strings.Contains(byID["A1"].Evidence, "plan") {
		t.Fatalf("A1 应由关联 plan 证据核对完成: %+v", byID["A1"])
	}
	if !byID["D1"].Done || byID["D1"].Evidence == "" {
		t.Fatalf("D1 应有可追溯证据: %+v", byID["D1"])
	}
	if !byID["A2"].Done || !strings.Contains(byID["A2"].Evidence, "go vet") {
		t.Fatalf("A2 应追溯到真实验证命令: %+v", byID["A2"])
	}
	if len(r.Changes) != 2 || !strings.Contains(r.DiffStat, "2 个文件") || !strings.Contains(r.DiffStat, "+") {
		t.Fatalf("改动/diff stat 不符: changes=%v diff=%q", r.Changes, r.DiffStat)
	}
	if len(r.Artifacts) != 1 || !strings.Contains(r.Artifacts[0], ".exe") {
		t.Fatalf("产物应含交付 exe: %v", r.Artifacts)
	}
	if len(r.Validation) == 0 || !strings.Contains(r.Validation[0], "go test ./...") ||
		!strings.Contains(r.Validation[0], "ok") {
		t.Fatalf("验证应含真实命令与结果: %v", r.Validation)
	}
}

// 无改动不伪造:分析轮没有写入工具,改动/diff 为空;无证据条目标
// 未核对以 Checks 状态明示,不冒充完成、不进未完成触发一键继续。
func TestTaskBriefNoChangesNoFabrication(t *testing.T) {
	b := newTaskBrief("分析 ada_kaki 还有哪些值得优化的地方")
	if b == nil || len(b.Deliverables) != 1 {
		t.Fatalf("分析任务契约不符: %+v", b)
	}
	m := &Message{Brief: b, Text: "结论:索引可增量。", Tools: []*ToolCall{
		{Name: "read_file", State: ToolDone, Args: `{"path":"index.go"}`},
	}}
	r := buildExecReport(nil, m, "")
	if len(r.Changes) != 0 || r.DiffStat != "" || len(r.Artifacts) != 0 {
		t.Fatalf("无改动不应伪造改动段: %+v", r)
	}
	for _, ck := range r.Checks {
		if ck.ID == "A1" && (ck.Done || ck.State != "unverified") {
			t.Fatalf("无证据验收应未核对而非完成: %+v", ck)
		}
	}
	if len(r.Unfinished) != 0 {
		t.Fatalf("未核对不应进未完成: %v", r.Unfinished)
	}
	// 未核对由 Checks 的 unverified 状态明示(界面折叠行琥珀点+
	// 计数),不再另写一条同源风险重复。
	if strings.Contains(strings.Join(r.Risks, "\n"), "未核对") {
		t.Fatalf("未核对不应再与契约核对同源重复进风险: %v", r.Risks)
	}
	if r.Qualifier != "未改文件" {
		t.Fatalf("无改动定性应为未改文件: %q", r.Qualifier)
	}
}

// AGENT 模式不强制契约;继续未完成复用同一契约;旧 JSON 兼容。
func TestTaskBriefAgentLightContinueInheritLegacy(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	main.ExecMode = ExecModeAgent
	a.ActiveID = main.ID
	a.Draft = "修托盘退出"
	a.Send()
	last := main.Messages[len(main.Messages)-1]
	if last.Brief != nil || strings.Contains(main.PendingPreamble, "任务契约") {
		t.Fatalf("AGENT 不应强制契约: brief=%+v", last.Brief)
	}

	brief := newTaskBrief("修托盘退出")
	s := &Session{Messages: []*Message{{Role: RoleAssistant, Brief: brief,
		Report: &ExecReport{Unfinished: []string{"真机验"}}}}}
	text := ContinueUnfinishedText(s.Messages[0])
	// 批 G：inherit 返回深拷贝（同题同条目 id，但修订不串改上一轮）。
	inherited := inheritBrief(s, text)
	if !strings.Contains(text, "沿用同一任务契约") || inherited == nil ||
		inherited == brief || inherited.Goal != brief.Goal ||
		len(inherited.Acceptance) != len(brief.Acceptance) {
		t.Fatalf("继续未完成应复用同一契约（深拷贝）: %q %+v", text, inherited)
	}

	var legacy Message
	if err := json.Unmarshal([]byte(`{"id":1,"role":1,"text":"旧","report":{"conclusion":"好","changes":["x.go"]}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Brief != nil || legacy.Report == nil || len(legacy.Report.Checks) != 0 {
		t.Fatalf("旧会话应兼容无契约汇报: %+v", legacy)
	}
	raw, err := json.Marshal(&Message{Brief: brief, Report: &ExecReport{Checks: []BriefCheck{{ID: "A1", Done: true, State: "done"}}}})
	if err != nil || !strings.Contains(string(raw), `"brief"`) || !strings.Contains(string(raw), `"checks"`) {
		t.Fatalf("契约/核对落盘字段缺失: %s %v", raw, err)
	}
}

// 明说「交付：」并入契约 D 条目(批 A):续号、custom 类别、分号
// 断句不与验收互相污染;与默认条目同文不重复加。
func TestTaskBriefExplicitDeliverable(t *testing.T) {
	b := newTaskBrief("修托盘退出。交付：Windows 版 exe；验收：退出后无残留进程")
	var d *BriefItem
	for i := range b.Deliverables {
		if b.Deliverables[i].Text == "Windows 版 exe" {
			d = &b.Deliverables[i]
		}
	}
	if d == nil || d.ID != "D3" || d.Kind != BriefItemCustom {
		t.Fatalf("明说交付应并入 D 条目: %+v", b.Deliverables)
	}
	found := false
	for _, it := range b.Acceptance {
		if it.Text == "退出后无残留进程" {
			found = true
		}
		if strings.Contains(it.Text, "交付") {
			t.Fatalf("验收条目被交付污染: %+v", b.Acceptance)
		}
	}
	if !found {
		t.Fatalf("明说验收应并入: %+v", b.Acceptance)
	}
	// 与默认 D1 同文不重复。
	b2 := newTaskBrief("改东西。交付：完成目标对应的改动并落盘")
	if len(b2.Deliverables) != 2 {
		t.Fatalf("同文交付不应重复并入: %+v", b2.Deliverables)
	}
	// 先回复与 preamble 带明说交付,同题一致。
	if ack := briefAck(b); !strings.Contains(ack, "Windows 版 exe") {
		t.Fatalf("先回复应确认明说交付: %q", ack)
	}
	if pre := briefPreamble(b, RobotPolicyStatus{Dispatch: RobotPolicyPresent, ToolFace: RobotPolicyPresent, CompletionAudit: RobotPolicyPresent, Source: "caps"}); !strings.Contains(pre, "交付 D3：Windows 版 exe") {
		t.Fatalf("preamble 应带 D3: %q", pre)
	}
}

// 批C:checkBrief 验收/证据对照——步级 acceptance 进核对,省略时
// 以契约条目为验收口径;plan 步 briefRefs 悬空进风险;preamble
// 明示带 briefRefs 时 acceptance 可省略。
func TestCheckBriefAcceptanceEvidenceAndDanglingRefs(t *testing.T) {
	b := newTaskBrief("修托盘退出残留")
	if pre := briefPreamble(b, RobotPolicyStatus{Dispatch: RobotPolicyPresent, ToolFace: RobotPolicyPresent, CompletionAudit: RobotPolicyPresent, Source: "caps"}); !strings.Contains(pre, "acceptance 可省略") ||
		!strings.Contains(pre, "bot_task_assign 也可带 briefRefs") {
		t.Fatalf("preamble 应明示书写减负: %s", pre)
	}
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "修退出链路", Status: "completed",
			Acceptance: "退出后无残留进程", Evidence: "go test ./internal/ui/ 通过",
			BriefRefs: []string{"A1"}},
		{ID: "s2", Content: "跑验证", Status: "completed",
			Evidence: "go vet ./... 通过", BriefRefs: []string{"A2", "A9"}},
	}}}
	m := &Message{Brief: b, Text: "已修复。", Tools: []*ToolCall{
		{Name: "run_shell", State: ToolDone, Args: `{"command":"go test ./internal/ui/ -count=1"}`, Result: "ok"},
		{Name: "run_shell", State: ToolDone, Args: `{"command":"go vet ./..."}`, Result: "ok"},
	}}
	r := buildExecReport(s, m, "")
	byID := map[string]BriefCheck{}
	for _, ck := range r.Checks {
		byID[ck.ID] = ck
	}
	if byID["A1"].Acceptance != "退出后无残留进程" ||
		!strings.Contains(byID["A1"].Evidence, "plan s1") {
		t.Fatalf("A1 应带步级验收与步 id 证据: %+v", byID["A1"])
	}
	if byID["A2"].Acceptance != byID["A2"].Text {
		t.Fatalf("省略 acceptance 时应以契约条目为验收口径: %+v", byID["A2"])
	}
	if !strings.Contains(strings.Join(r.Risks, ";"), "不存在的契约条目 A9") {
		t.Fatalf("plan 步悬空 briefRefs 应进风险: %v", r.Risks)
	}
}
