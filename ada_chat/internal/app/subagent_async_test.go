package app

// 批3 桌面侧:异步派发释放会话后完成回送(卡片/收件箱/
// 待注入/绑定排队触发)、steer 送达明示、路由五类判定与
// 改道、孤儿完成记收件箱。

import (
	"strings"
	"testing"
)

type fakeSteerEngine struct {
	fakeSubagentEngine
	delivery  string
	steerErr  error
	stopped   bool
	steerText string
	sent      []string
}

func (f *fakeSteerEngine) SteerSubagent(_ *Bot, _, _, text string) (string, error) {
	f.steerText = text
	if f.steerErr != nil {
		return "", f.steerErr
	}
	if f.delivery == "" {
		return "delivered", nil
	}
	return f.delivery, nil
}

func (f *fakeSteerEngine) StopSubagent(_ *Bot, _, _ string) (bool, error) {
	f.stopped = true
	return true, nil
}

func (f *fakeSteerEngine) Send(_ *Bot, _ int, text string, _ int) error {
	f.sent = append(f.sent, text)
	return nil
}

func asyncCard(id, desc string) *ToolCall {
	return &ToolCall{ID: id, Name: "subagent", State: ToolRunning, LiveSubagent: true,
		Args:    `{"description":"` + desc + `","taskId":"T1"}`,
		Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"` + desc + `","taskId":"T1","status":"running","async":true,"handle":"` + id + `"}}`}
}

func TestAsyncCompletionDeliversInboxPendingAndBoundQueue(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7}
	card := asyncCard("call-1", "前端分析")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "分析前端"},
			{ID: 2, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{card}},
		}}
	// 依赖结果的排队消息绑定 T1。
	sess.enqueueBound("基于结果写汇总", 0, "T1")
	a.Sessions = []*Session{sess}

	// 进度快照:父轮已结束仍落卡保持运行。
	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-1", Status: "running",
		Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"前端分析","taskId":"T1","status":"running","async":true,"handle":"call-1","steps":3,"transcript":[{"kind":"assistant","text":"进展"}]}}`})
	if card.State != ToolRunning || !card.LiveSubagent {
		t.Fatalf("进度后应保持运行: %+v", card)
	}
	if len(eng.sent) != 0 {
		t.Fatal("绑定排队消息不应在完成前发送")
	}

	// 完成回送:卡片终态+收件箱+待注入结论+绑定触发。
	a.NoteAsyncSubagentProgress(1, 2, ToolEvent{ID: "call-1", Status: "running",
		Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"前端分析","taskId":"T1","status":"ok","async":true,"final":true,"handle":"call-1","summary":"前端结论正文","steps":5,"toolCalls":4,"usage":{"inputTokens":100,"outputTokens":50},"transcript":[{"kind":"assistant","text":"前端结论正文"}]}}`})
	if card.State != ToolDone || card.LiveSubagent ||
		!strings.Contains(card.Result, "前端结论正文") {
		t.Fatalf("完成应收尾卡片: state=%v result=%q", card.State, card.Result)
	}
	foundInbox := false
	for _, e := range a.Inbox {
		if strings.Contains(e.Title, "前端分析") && e.Kind == InboxDone {
			foundInbox = true
		}
	}
	if !foundInbox {
		t.Fatalf("完成应记收件箱: %+v", a.Inbox)
	}
	pending := strings.Join(sess.PendingContext, "\n")
	// 绑定消息已触发发送,待注入被本轮取走或仍在队列,二者
	// 之一必须带结论;发送文本经引擎记录核对触发本身。
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "基于结果写汇总") {
		t.Fatalf("绑定排队消息应在完成时触发: sent=%v queue=%v", eng.sent, sess.Queue)
	}
	if !strings.Contains(pending, "前端结论正文") &&
		!strings.Contains(strings.Join(sess.PendingContextTaken, "\n"), "前端结论正文") {
		t.Fatalf("结论应进待注入上下文: pending=%q taken=%v", pending, sess.PendingContextTaken)
	}
}

func TestSteerSubagentDeliveryAndFailure(t *testing.T) {
	eng := &fakeSteerEngine{delivery: "queued"}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7}
	card := asyncCard("call-1", "前端分析")
	a.Sessions = []*Session{{ID: 7, BotID: 1, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{card}},
	}}}
	delivery, err := a.SteerSubagent(7, 2, "call-1", "重点看移动端")
	if err != nil || delivery != "queued" {
		t.Fatalf("steer = %q %v", delivery, err)
	}
	if note := a.SubagentSteerNote(7, "call-1"); !strings.Contains(note, "已排入") {
		t.Fatalf("送达状态应明示已排入: %q", note)
	}
	if !strings.Contains(card.Details, "重点看移动端") {
		t.Fatalf("卡片应记 steer 明示: %s", card.Details)
	}
	// 已结束不能 steer,明示续聊。
	card.State = ToolDone
	if _, err := a.SteerSubagent(7, 2, "call-1", "迟到"); err == nil {
		t.Fatal("已结束 steer 应报错")
	}
	// 单独停止。
	card.State = ToolRunning
	stopped, err := a.StopSubagent(7, 2, "call-1")
	if err != nil || !stopped || !eng.stopped {
		t.Fatalf("stop = %v %v", stopped, err)
	}
	if note := a.SubagentSteerNote(7, "call-1"); !strings.Contains(note, "已请求停止") {
		t.Fatalf("停止状态应明示: %q", note)
	}
}

func TestRouteFiveKindsAndOverride(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7}
	running := asyncCard("call-1", "前端分析")
	done := &ToolCall{ID: "call-0", Name: "subagent", State: ToolDone,
		Args:    `{"description":"后端分析"}`,
		Details: `{"subagent":{"childSessionId":"child-0","agent":"explore","description":"后端分析","status":"ok"}}`}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 1, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{done, running}},
	}}}
	cases := []struct {
		draft string
		kind  RouteKind
	}{
		{"补充一下,重点看移动端适配", RouteSteer},
		{"继续后端分析,追问接口部分", RouteContinue},
		{"帮我分析一下数据库的慢查询问题并给出优化方案", RouteNewTask},
		{"这个项目用的什么语言?", RouteDirect},
		{"等它完成后基于结果写汇总", RouteQueueWait},
		{"嗯", RouteQueue},
	}
	for _, tc := range cases {
		a.Draft = tc.draft
		a.ClearRouteOverride()
		d, show := a.RouteFor()
		if !show || d.Kind != tc.kind {
			t.Fatalf("draft %q 路由 = %v show=%v,期望 %v", tc.draft, d.Kind, show, tc.kind)
		}
		if d.Reason == "" || d.Label() == "" {
			t.Fatalf("判定应可解释: %+v", d)
		}
	}
	// 改道:补充口吻改成排队等完成,Send 走绑定队列不 steer。
	a.Draft = "补充一下,重点看移动端适配"
	for _, opt := range a.RouteOptions() {
		if opt.Kind == RouteQueueWait {
			a.SetRouteOverride(opt)
		}
	}
	if d, _ := a.RouteFor(); d.Kind != RouteQueueWait || !d.Overridden {
		t.Fatalf("改道应生效: %+v", d)
	}
	a.Send()
	if eng.steerText != "" {
		t.Fatal("改道后不应 steer")
	}
	sess := a.Sessions[0]
	if len(sess.Queue) != 1 || len(sess.QueueTaskIDs) != 1 || sess.QueueTaskIDs[0] != "T1" {
		t.Fatalf("改道应绑定排队: queue=%v bindings=%v", sess.Queue, sess.QueueTaskIDs)
	}
	// 草稿变化后改道失效。
	a.Draft = "补充一下,换个说法"
	if d, _ := a.RouteFor(); d.Overridden {
		t.Fatalf("草稿变化改道应失效: %+v", d)
	}
}

func TestRouteSteerSendClearsDraft(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	a.Draft = "不对,应该看桌面端"
	a.Send()
	if eng.steerText != "不对,应该看桌面端" || a.Draft != "" {
		t.Fatalf("steer 发送应送达并清草稿: text=%q draft=%q", eng.steerText, a.Draft)
	}
	if len(eng.sent) != 0 {
		t.Fatal("steer 不应开新一轮")
	}
}

func TestAsyncOrphanCompletionRecordsInbox(t *testing.T) {
	a := &App{Engine: &fakeSteerEngine{}, Bots: []*Bot{{ID: 1, Name: "研究员"}}}
	a.NoteAsyncSubagentProgress(1, 99, ToolEvent{ID: "call-x", Status: "running",
		Details: `{"subagent":{"childSessionId":"child-x","description":"孤儿任务","status":"ok","async":true,"final":true,"summary":"孤儿结论"}}`})
	if len(a.Inbox) != 1 || !strings.Contains(a.Inbox[0].Title, "原会话已删") {
		t.Fatalf("孤儿完成应记收件箱明示: %+v", a.Inbox)
	}
}
