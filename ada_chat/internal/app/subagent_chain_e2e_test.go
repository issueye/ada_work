package app

// 子代理↔主代理对接全链端到端回归(对接审计批,真机
// T9:任务弹窗有完整汇报含契约核对,主代理侧断裂):
// 派发(契约关联/预期产出落卡)→进度快照(旧版不带派发
// 字段也不冲掉)→计划回送(计划投影→收件箱+主队列待消费)→
// 用户 steer(子代理送达+主轮感知+主对话气泡)→完成
// 回送(结构化:结论+契约条目原文+预期产出+计划完成
// 情况+核对指令进主队列待消费,idle 消费轮 preamble
// 真读真核对,派发轮汇报收敛)。

import (
	"strings"
	"testing"
)

func TestSubagentChainDispatchPlanSteerComplete(t *testing.T) {
	eng := &fakeSteerEngine{delivery: "delivered"}
	a := activateMailbox(t, &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员", State: BotRunning}},
		ActiveID: 7, nextID: 100})
	card := &ToolCall{ID: "call-t9", Name: "subagent", State: ToolRunning,
		LiveSubagent: true,
		Args:         `{"description":"T9 评审对接","taskId":"T9","briefRefs":["D1","A1"]}`,
		Details: `{"subagent":{"childSessionId":"sess-9","agent":"execute",` +
			`"description":"T9 评审对接","taskId":"T9","briefRefs":["D1","A1"],` +
			`"expectedOutput":"结论+逐项核对+风险","role":"executor",` +
			`"status":"running","async":true,"handle":"call-t9"}}`}
	m := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Text: "已派出执行子代理 T9（异步运行中）。",
		Brief: &TaskBrief{Goal: "对接评审",
			Deliverables: []BriefItem{{ID: "D1", Text: "交付断点清单"}},
			Acceptance:   []BriefItem{{ID: "A1", Text: "逐项核对有证据"}}},
		PlanSteps: []TodoStep{{ID: "s1", Content: "T9 评审对接",
			Status: "in_progress", BriefRefs: []string{"D1", "A1"}}},
		Tools: []*ToolCall{card}}
	m.Report = buildExecReport(nil, m, "")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot,
		Todo: &Todo{Steps: []TodoStep{{ID: "s1", Content: "T9 评审对接",
			Status: "in_progress", BriefRefs: []string{"D1", "A1"}}}},
		Messages: []*Message{{ID: 1, Role: RoleUser, Text: "评审对接"}, m}}
	a.Sessions = []*Session{sess}

	// 进度快照(旧版 hostmod 形态:不带派发字段)+计划投影。
	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-t9",
		Status: "running",
		Details: `{"subagent":{"childSessionId":"sess-9","agent":"execute",` +
			`"description":"T9 评审对接","status":"running","async":true,` +
			`"handle":"call-t9","planSteps":[{"id":"p1","content":"盘点链路","status":"in_progress"},` +
			`{"id":"p2","content":"逐项核对","status":"pending"}],"transcript":[]}}`})
	d, ok := subagentDetailsOf(card)
	if !ok || len(d.Subagent.BriefRefs) != 2 ||
		d.Subagent.ExpectedOutput != "结论+逐项核对+风险" ||
		d.Subagent.TaskID != "T9" {
		t.Fatalf("进度快照不应冲掉派发字段: %+v", d.Subagent)
	}
	pending := strings.Join(mainNoteTexts(a, sess), "\n")
	if !strings.Contains(pending, "计划/方向") ||
		!strings.Contains(pending, "盘点链路") {
		t.Fatalf("计划应回送主队列待消费: %q", pending)
	}

	// 用户 steer:送达子代理+主轮感知+主对话气泡。
	if _, err := a.SteerSubagent(7, 2, "call-t9", "先看完成回送那环"); err != nil {
		t.Fatalf("steer 应成功: %v", err)
	}
	pending = strings.Join(mainNoteTexts(a, sess), "\n")
	if !strings.Contains(pending, "用户已 steer") ||
		!strings.Contains(pending, "先看完成回送那环") {
		t.Fatalf("steer 应同步主轮感知: %q", pending)
	}
	if len(sess.UserSent) != 1 ||
		!strings.Contains(sess.UserSent[0].Route, "发给子代理") {
		t.Fatalf("steer 应落主对话发送记录: %+v", sess.UserSent)
	}

	// 完成回送(同样不带派发字段的旧形态终态)。
	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-t9",
		Status: "running",
		Details: `{"subagent":{"childSessionId":"sess-9","agent":"execute",` +
			`"description":"T9 评审对接","status":"ok","async":true,"final":true,` +
			`"handle":"call-t9","summary":"结论：断点在完成回送，已定位三处。\n\n核对：D1 完成、A1 完成。\n\n风险：旧卡片字段靠合并兜底。",` +
			`"planSteps":[{"id":"p1","content":"盘点链路","status":"completed"},` +
			`{"id":"p2","content":"逐项核对","status":"completed"}],"transcript":[]}}`})
	if card.State != ToolDone {
		t.Fatalf("卡片应终态: %v", card.State)
	}
	pending = strings.Join(mainNoteTexts(a, sess), "\n")
	for _, want := range []string{
		"完成汇报", "断点在完成回送", "D1：交付断点清单",
		"A1：逐项核对有证据", "预期产出: 结论+逐项核对+风险",
		"子代理计划: 2/2 步完成", "核对要求", "不要只报「已完成」",
		"子会话: sess-9",
	} {
		if !strings.Contains(pending, want) {
			t.Fatalf("完成回送应结构化进主队列待消费,缺 %q: %q", want, pending)
		}
	}
	// idle 消费轮 preamble 真读到待消费批,不拼假汇报。
	if len(consumeMessages(sess)) != 1 {
		t.Fatalf("完成回送后 idle 应开一轮消费轮: messages=%v", sess.Messages)
	}
	for _, msg := range sess.Messages {
		if strings.Contains(msg.Text, "【后台任务汇报】") {
			t.Fatalf("不应再拼假 assistant 汇报: %q", msg.Text)
		}
	}
	if pre := finishConsumeTurn(t, a, sess, "已核对：断点在完成回送。"); !strings.Contains(pre, "核对要求") ||
		!strings.Contains(pre, "断点在完成回送") {
		t.Fatalf("消费轮 preamble 应带完成核对与结论: %q", pre)
	}
	if len(mainNoteTexts(a, sess)) != 0 || a.InboxPending() != 0 {
		t.Fatalf("消费轮收尾应 ack 待消费批并标记已汇报: notes=%v pending=%d", mainNoteTexts(a, sess), a.InboxPending())
	}
	if strings.Contains(m.Report.Conclusion, "异步运行中") ||
		!strings.Contains(m.Report.Conclusion, "断点在完成回送") {
		t.Fatalf("派发轮结论应收敛为完成结论: %q", m.Report.Conclusion)
	}
	if sess.Todo.Steps[0].Status != "completed" {
		t.Fatalf("委派 plan 步应标完成: %+v", sess.Todo.Steps[0])
	}
}

// 弹窗续聊对接:受理进主轮感知,结论进主队列待消费+收件箱,
// 不只回写卡片 transcript。
func TestContinueSubagentSyncsMainContext(t *testing.T) {
	eng := &fakeSubagentEngine{}
	a := activateMailbox(t, &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员", State: BotRunning}},
		ActiveID: 7, nextID: 100})
	card := &ToolCall{ID: "call-t9", Name: "subagent", State: ToolDone,
		Details: `{"subagent":{"childSessionId":"sess-9","agent":"execute",` +
			`"description":"T9 评审对接","status":"ok","transcript":[]}}`,
		Result: "[ok] T9\n结论：断点在完成回送。"}
	m := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Text: "已完成。", Tools: []*ToolCall{card}}
	m.Report = buildExecReport(nil, m, "")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot,
		Messages: []*Message{{ID: 1, Role: RoleUser, Text: "评审"}, m}}
	a.Sessions = []*Session{sess}
	if err := a.ContinueSubagent(7, 2, "call-t9", "风险那条再确认"); err != nil {
		t.Fatalf("续聊应受理: %v", err)
	}
	pending := strings.Join(mainNoteTexts(a, sess), "\n")
	if !strings.Contains(pending, "用户已续聊子代理") ||
		!strings.Contains(pending, "风险那条再确认") ||
		!strings.Contains(pending, "续聊结论:已确认") {
		t.Fatalf("续聊内容与结论应同步主轮: %q", pending)
	}
	found := false
	for _, e := range a.Inbox {
		if e != nil && strings.Contains(e.Title, "续聊完成") &&
			strings.Contains(e.Detail, "已确认") {
			found = true
		}
	}
	if !found {
		t.Fatalf("续聊完成应进收件箱带结论: %+v", a.Inbox)
	}
	if len(consumeMessages(sess)) != 1 {
		t.Fatalf("续聊完成 idle 应开消费轮: messages=%v", sess.Messages)
	}
	finishConsumeTurn(t, a, sess, "续聊结论已核对汇报")
	if a.InboxPending() != 0 {
		t.Fatalf("消费轮收尾后续聊条目应已汇报: %+v", a.Inbox)
	}
}
