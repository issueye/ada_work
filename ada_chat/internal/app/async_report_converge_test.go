package app

// 真机截图回归(T8):异步子代理已完成、任务弹窗有完整
// 汇报,但主对话汇报只有「子任务完成 — 子会话 sess-…」
// 一行无结论,派发轮还挂「继续未完成」+待办状态行未清。
// 完成回送后:消费轮待消费批带结论首句+关键结果,派发轮汇报
// 收敛(结论更新/待办清/继续入口消失),运行中不挂继续
// 入口(状态只在任务体系报一处),失败保留继续续派。

import (
	"strings"
	"testing"
)

func asyncDispatchApp(t *testing.T) (*App, *Session, *Message, *ToolCall) {
	eng := &fakeSteerEngine{}
	a := activateMailbox(t, &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员", State: BotRunning}}, ActiveID: 7, nextID: 100})
	card := &ToolCall{ID: "call-t8", Name: "subagent", State: ToolRunning,
		LiveSubagent: true,
		Args:         `{"description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8"}`,
		Details:      `{"subagent":{"childSessionId":"sess-1","agent":"execute","description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8","status":"running","async":true,"handle":"call-t8"}}`}
	m := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Text: "已派出执行子代理 T8（异步运行中）：把前端项目拷贝到工作区。完成后再契约核对汇报。\n\n待办：s7 T8 拷贝前端项目 web-v3 到工作区并验证",
		PlanSteps: []TodoStep{
			{ID: "s7", Content: "T8 拷贝前端项目 web-v3 到工作区并验证",
				Status: "in_progress"},
		},
		Tools: []*ToolCall{card}}
	m.Report = buildExecReport(nil, m, "")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot,
		Todo: &Todo{Steps: []TodoStep{
			{ID: "s7", Content: "T8 拷贝前端项目 web-v3 到工作区并验证",
				Status: "in_progress"},
		}},
		Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "拷贝前端项目"},
			m,
		}}
	a.Sessions = []*Session{sess}
	return a, sess, m, card
}

func TestAsyncCompletionConvergesMainReport(t *testing.T) {
	a, sess, m, card := asyncDispatchApp(t)
	// 运行中:不挂继续入口/阻塞行,状态只在任务体系报。
	if plan := a.ContinuePlanFor(sess, m); plan.Kind != ContinueNone {
		t.Fatalf("异步运行中不应挂继续入口: %+v", plan)
	}
	if len(ReportTodos(m.Report)) == 0 {
		t.Fatalf("前置:派发轮应有待办: %+v", m.Report)
	}

	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-t8", Status: "running",
		Details: `{"subagent":{"childSessionId":"sess-1","agent":"execute","description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8","status":"ok","async":true,"final":true,"handle":"call-t8","summary":"T8 完成汇报\n\n结论：已把 web-v3 拷贝到 /workspace/web-v3（229 文件 / 49 目录 / 13.17 MB），源目录与目标的文件清单完全一致。报告已写入 T8-report.md。\n\n拷贝统计与排除项\n\n- 排除 node_modules/dist/.git","transcript":[{"kind":"assistant","text":"T8 完成汇报"}]}}`})

	if card.State != ToolDone || card.LiveSubagent {
		t.Fatalf("卡片应终态: state=%v live=%v", card.State, card.LiveSubagent)
	}
	// idle 消费轮待消费批带结论首句+关键结果,不拼假汇报。
	notes := strings.Join(mainNoteTexts(a, sess), "\n")
	if len(consumeMessages(sess)) != 1 ||
		!strings.Contains(notes, "已把 web-v3 拷贝到 /workspace/web-v3") ||
		!strings.Contains(notes, "229 文件") {
		t.Fatalf("消费轮应带结论关键结果: consumes=%d notes=%q", len(consumeMessages(sess)), notes)
	}
	for _, msg := range sess.Messages {
		if strings.Contains(msg.Text, "【后台任务汇报】") {
			t.Fatalf("不应拼假 assistant 汇报: %q", msg.Text)
		}
	}
	finishConsumeTurn(t, a, sess, "已核对拷贝完成")
	if a.InboxPending() != 0 {
		t.Fatalf("消费轮收尾后应已汇报: %+v", a.Inbox)
	}
	// 派发轮汇报收敛:结论更新、待办清、继续入口消失。
	if !strings.Contains(m.Report.Conclusion, "已把 web-v3 拷贝到") ||
		strings.Contains(m.Report.Conclusion, "异步运行中") {
		t.Fatalf("派发轮结论应更新为完成结论: %q", m.Report.Conclusion)
	}
	if todos := ReportTodos(m.Report); len(todos) != 0 {
		t.Fatalf("完成后待办应清: %v unfinished=%v", todos, m.Report.Unfinished)
	}
	if plan := a.ContinuePlanFor(sess, m); plan.Kind != ContinueNone {
		t.Fatalf("完成后继续入口应消失: %+v", plan)
	}
	if sess.Todo.Steps[0].Status != "completed" ||
		m.PlanSteps[0].Status != "completed" {
		t.Fatalf("委派 plan 步应标完成: todo=%+v snapshot=%+v",
			sess.Todo.Steps[0], m.PlanSteps[0])
	}
}

// 异步失败:消费轮待消费批带失败原因,未完成/继续入口保留续派,
// plan 步不标完成不假成功。
func TestAsyncFailureKeepsContinueAndReason(t *testing.T) {
	a, sess, m, _ := asyncDispatchApp(t)
	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-t8", Status: "running",
		Details: `{"subagent":{"childSessionId":"sess-1","agent":"execute","description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8","status":"error","async":true,"final":true,"handle":"call-t8","error":"robocopy 退出码 8,源目录不可读","transcript":[]}}`})
	notes := strings.Join(mainNoteTexts(a, sess), "\n") + consumePromptText(a)
	if len(consumeMessages(sess)) != 1 || !strings.Contains(notes, "robocopy 退出码 8") {
		t.Fatalf("失败消费轮应带原因: consumes=%d notes=%q", len(consumeMessages(sess)), notes)
	}
	if sess.Todo.Steps[0].Status == "completed" {
		t.Fatal("失败不应标 plan 步完成")
	}
	if plan := a.ContinuePlanFor(sess, m); plan.Label == "" {
		t.Fatalf("失败后应保留继续入口: %+v unfinished=%v",
			plan, m.Report.Unfinished)
	}
	if strings.Contains(m.Report.Conclusion, "异步运行中") {
		t.Fatalf("失败后结论不应仍报运行中: %q", m.Report.Conclusion)
	}
	finishConsumeTurn(t, a, sess, "失败原因已核对汇报")
	if a.InboxPending() != 0 {
		t.Fatalf("消费轮收尾后失败条目应已汇报: %+v", a.Inbox)
	}
}
