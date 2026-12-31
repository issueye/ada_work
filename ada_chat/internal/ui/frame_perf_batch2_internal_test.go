package ui

// 卡顿修复批2 守卫:行快照缓存命中指针稳定、编辑/状态变化
// 失效更新、流式尾行不拿旧行冒充、易变覆写(确认/展开/
// 冒泡)随状态走、子代理轻量汇总与全量投影同口径。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func batch2Fixture(t *testing.T) (*UI, *app.Session, *app.Message, *app.Message) {
	t.Helper()
	isolateStatePath(t)
	now := time.Now()
	report := &app.Message{
		ID: 4, Role: app.RoleAssistant, At: now,
		ExecMode: app.ExecModeRobot,
		Text:     "结论:已完成修复。\n\n下一步建议:\n\n- 真机复测\n- 确认推送\n\n" + strings.Repeat("细节说明段落,核对调用链与状态投影。\n\n", 6),
		Report: &app.ExecReport{
			Conclusion: "已完成修复。",
			Todos:      []string{"真机复测"},
			Unfinished: []string{"真机复测"},
		},
	}
	agent := &app.Message{
		ID: 2, Role: app.RoleAssistant, At: now, ExecMode: app.ExecModeAgent,
		Text: "代理轮结论", Elapsed: time.Minute,
		Parts: []app.Part{
			{Kind: app.PartTool, ToolID: "c1"},
			{Kind: app.PartText, Text: "代理轮结论"},
		},
		Tools: []*app.ToolCall{{
			ID: "c1", Name: "run_shell", State: app.ToolDone,
			Args: `{"command":"go test ./..."}`, Result: "ok",
		}},
	}
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeAgent, Updated: now,
		Messages: []*app.Message{
			{ID: 1, Role: app.RoleUser, Text: "推进这一项", At: now},
			agent,
			{ID: 3, Role: app.RoleUser, Text: "继续", At: now},
			report,
		},
		UserSent: []app.UserSentRecord{
			{ID: 9, Text: "补充说明", At: now, AnchorTurnID: 4,
				Route: "已插话当前轮"},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	a.Prefs.Onboarded = true
	return New(a), sess, report, agent
}

func batch2Row(t *testing.T, snap *transcriptSnapshot, id int) *messageSnap {
	t.Helper()
	for _, row := range snap.Rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("行 %d 不在快照中", id)
	return nil
}

// 缓存命中:未变行跨帧同一指针,快照等值(桥跳过依据)。
func TestRowCacheHitPointerStable(t *testing.T) {
	u, sess, _, _ := batch2Fixture(t)
	c := &hostui.Context{}
	first, _, _ := u.transcriptSnapshotOf(c, sess)
	second, _, _ := u.transcriptSnapshotOf(c, sess)
	if !first.Equal(second) {
		t.Fatal("未变帧快照应等值")
	}
	for i := range first.Rows {
		if first.Rows[i] != second.Rows[i] {
			t.Fatalf("行 %d 未变应同一指针", first.Rows[i].ID)
		}
	}
}

// 编辑/状态变化失效:正文、汇报、工具状态、失败标记、
// 过程展开、UserSent 去向变化都必须反映到行,不拿旧行冒充。
func TestRowCacheInvalidatesOnEditAndState(t *testing.T) {
	u, sess, report, agent := batch2Fixture(t)
	c := &hostui.Context{}
	snap, _, _ := u.transcriptSnapshotOf(c, sess)
	reportRow := batch2Row(t, snap, 4)
	if reportRow.Report == nil ||
		!strings.Contains(reportRow.Report.Conclusion, "已完成修复") {
		t.Fatalf("汇报行结论不符: %+v", reportRow.Report)
	}
	if reportRow.Continue == nil {
		t.Fatal("有未完成项应有继续入口")
	}
	sentRow := batch2Row(t, snap, -9)

	// 汇报编辑 + 正文编辑。
	report.Report.Conclusion = "已完成修复并复测通过。"
	report.Report.Todos = []string{"确认推送"}
	report.Text = "结论:已完成修复并复测通过。\n\n" +
		strings.Repeat("新的细节说明段落。\n\n", 6)
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, 4); got == reportRow ||
		!strings.Contains(got.Report.Conclusion, "复测通过") ||
		len(got.Report.Todos) != 1 || got.Report.Todos[0] != "确认推送" {
		t.Fatalf("汇报编辑未失效更新: %+v", got.Report)
	}
	reportRow = batch2Row(t, snap, 4)

	// 后续用户消息 supersede 继续入口。
	sess.Messages = append(sess.Messages,
		&app.Message{ID: 5, Role: app.RoleUser, Text: "新一轮", At: time.Now()})
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, 4); got.Continue != nil {
		t.Fatalf("被后续轮次取代后继续入口应消失: %+v", got.Continue)
	}

	// 工具状态变化 + 过程展开。
	agentRow := batch2Row(t, snap, 2)
	if agentRow.Mode != "collapsed" || len(agentRow.Tools) != 0 {
		t.Fatalf("代理行应折叠且不折工具: mode=%s tools=%d",
			agentRow.Mode, len(agentRow.Tools))
	}
	agent.Tools[0].State = app.ToolFailed
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, 2); got == agentRow {
		t.Fatal("工具状态变化应失效重折代理行")
	}
	if u.processOpen == nil {
		u.processOpen = map[int]bool{}
	}
	u.processOpen[2] = true
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, 2); !got.ProcessOpen ||
		len(got.Tools) != 1 || got.Tools[0].State != int(app.ToolFailed) {
		t.Fatalf("过程展开应折工具且状态最新: %+v", got.Tools)
	}

	// 失败标记。
	report.Failed = true
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, 4); got.NoticeLabel == "" {
		t.Fatal("失败轮次应有失败一行")
	}
	_ = reportRow

	// UserSent 去向变化。
	sess.UserSent[0].Route = "排队中"
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	if got := batch2Row(t, snap, -9); got == sentRow ||
		got.RouteNote != "排队中" {
		t.Fatalf("发送记录去向未更新: %+v", got)
	}
}

// 易变覆写:内联确认、汇报全文展开、冒泡提问随状态出现/
// 消失,缓存行不冻结旧值;覆写稳定后指针重新稳定。
func TestRowCacheOverlayVolatileFields(t *testing.T) {
	u, sess, _, _ := batch2Fixture(t)
	c := &hostui.Context{}
	snap, _, _ := u.transcriptSnapshotOf(c, sess)
	row := batch2Row(t, snap, 4)
	if row.Confirm != "" || len(row.BubbleLines) != 0 {
		t.Fatalf("初始不应有确认/冒泡: %+v", row)
	}
	if row.Report == nil || row.Report.FullText == "" || row.Report.FullOpen {
		t.Fatalf("汇报应有可展开全文且默认收起: %+v", row.Report)
	}

	u.armInlineConfirm(deleteMsgConfirmKey(sess.ID, 4))
	if u.reportOpen == nil {
		u.reportOpen = map[string]bool{}
	}
	u.reportOpen["4:full-reply"] = true
	u.App.Questions = append(u.App.Questions, app.Question{
		BotID: 1, Turn: 4, ID: "q1",
		Items: []app.QuestionItem{{Question: "选哪个方案?"}},
	})
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	row = batch2Row(t, snap, 4)
	if row.Confirm != "delete" || !row.Report.FullOpen ||
		len(row.BubbleLines) != 1 ||
		!strings.Contains(row.BubbleLines[0], "选哪个方案") {
		t.Fatalf("覆写未生效: confirm=%q fullOpen=%v bubble=%v",
			row.Confirm, row.Report.FullOpen, row.BubbleLines)
	}
	// 覆写稳定后指针稳定。
	snap2, _, _ := u.transcriptSnapshotOf(c, sess)
	if batch2Row(t, snap2, 4) != row {
		t.Fatal("覆写稳定后行指针应稳定")
	}

	u.clearInlineConfirm()
	u.reportOpen["4:full-reply"] = false
	u.App.Questions = nil
	snap, _, _ = u.transcriptSnapshotOf(c, sess)
	row = batch2Row(t, snap, 4)
	if row.Confirm != "" || row.Report.FullOpen || len(row.BubbleLines) != 0 {
		t.Fatalf("覆写应随状态消失: confirm=%q fullOpen=%v bubble=%v",
			row.Confirm, row.Report.FullOpen, row.BubbleLines)
	}
}

// 流式尾行:尾段增量走信号、行内容不变时指针稳定;收尾
// 转已完成行后内容更新且进缓存。
func TestRowCacheStreamingTail(t *testing.T) {
	u, sess, _, _ := batch2Fixture(t)
	c := &hostui.Context{}
	stream := &app.Message{
		ID: 6, Role: app.RoleAssistant, At: time.Now(), Streaming: true,
		ExecMode: app.ExecModeAgent,
		Parts: []app.Part{
			{Kind: app.PartReasoning, Text: "先定位"},
			{Kind: app.PartText, Text: "正在整理"},
		},
	}
	sess.Messages = append(sess.Messages, stream)
	snap, tail, streaming := u.transcriptSnapshotOf(c, sess)
	if !streaming || tail != "正在整理" {
		t.Fatalf("流式尾段不符: streaming=%v tail=%q", streaming, tail)
	}
	row := batch2Row(t, snap, 6)
	stream.Parts[1].Text = "正在整理,已确认根因"
	snap, tail, _ = u.transcriptSnapshotOf(c, sess)
	if tail != "正在整理,已确认根因" {
		t.Fatalf("流式信号应更新: %q", tail)
	}
	if batch2Row(t, snap, 6) != row {
		t.Fatal("尾段增量不应换行指针(行内容未变)")
	}
	// 收尾:状态变化行更新。
	stream.Streaming = false
	stream.Text = "结论已确认"
	stream.Parts[1].Text = "结论已确认"
	snap, _, streaming = u.transcriptSnapshotOf(c, sess)
	if streaming {
		t.Fatal("收尾后不应流式")
	}
	got := batch2Row(t, snap, 6)
	if got == row || got.Streaming {
		t.Fatalf("收尾行应更新: %+v", got)
	}
	snap2, _, _ := u.transcriptSnapshotOf(c, sess)
	if batch2Row(t, snap2, 6) != got {
		t.Fatal("已完成行应进缓存指针稳定")
	}
}

// 子代理轻量汇总与全量投影同口径:活跃计数与首项身份
// (含同一子会话跨轮合并、最新卡定状态)。
func TestSessionSubagentLightMatchesViews(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	card := func(id, child, status string, state app.ToolState) *app.ToolCall {
		return &app.ToolCall{
			ID: id, Name: "subagent", State: state,
			Args: `{"agent":"execute","description":"子任务"}`,
			Details: `{"subagent":{"childSessionId":"` + child +
				`","status":"` + status + `"}}`,
			Result: "[ok]\n结论",
		}
	}
	sess := &app.Session{
		ID: 1, BotID: 1, Kind: app.SessionKindMain, Updated: now,
		Messages: []*app.Message{
			{ID: 1, Role: app.RoleAssistant, At: now, Tools: []*app.ToolCall{
				card("c1", "child-a", "ok", app.ToolDone),
				card("c2", "child-b", "running", app.ToolRunning),
			}},
			{ID: 2, Role: app.RoleAssistant, At: now, Streaming: true,
				Tools: []*app.ToolCall{
					// child-b 续派完成:最新卡定状态,不再活跃。
					card("c3", "child-b", "ok", app.ToolDone),
					card("c4", "child-c", "queued", app.ToolRunning),
				}},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir()}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	views := subagentViewsOf(sess, now)
	active, _, _ := subagentCounts(views)
	light := u.sessionSubagentLight(sess)
	if light.Active != active || active != 1 {
		t.Fatalf("活跃计数不符: light=%d views=%d", light.Active, active)
	}
	if !light.HasFirst || len(views) == 0 ||
		light.TurnID != views[0].TurnID || light.CallID != views[0].CallID ||
		light.SessionID != views[0].SessionID {
		t.Fatalf("首项身份不符: light=%+v views[0]=%+v", light, views[0])
	}
	// 无活跃:首项为已结束派发序最后。
	sess.Messages[1].Tools[1] = card("c4", "child-c", "ok", app.ToolDone)
	sess.Messages[1].Streaming = false
	views = subagentViewsOf(sess, now)
	light = u.sessionSubagentLight(sess)
	if light.Active != 0 || !light.HasFirst ||
		light.CallID != views[0].CallID || light.TurnID != views[0].TurnID {
		t.Fatalf("无活跃首项不符: light=%+v views[0]=%+v", light, views[0])
	}
}

// 行 Equal 对字段变化敏感(不缓存行靠它复用指针,漏字段
// 会吞变化)。
func TestMessageSnapEqualSensitivity(t *testing.T) {
	base := &messageSnap{ID: 1, Mode: "robot", Label: "x",
		Report: &reportSnap{Conclusion: "结论"}}
	same := &messageSnap{ID: 1, Mode: "robot", Label: "x",
		Report: &reportSnap{Conclusion: "结论"}}
	if !base.Equal(same) {
		t.Fatal("同内容行应等值")
	}
	same.Confirm = "delete"
	if base.Equal(same) {
		t.Fatal("Confirm 变化应不等值")
	}
	same.Confirm = ""
	same.Report.Conclusion = "新结论"
	if base.Equal(same) {
		t.Fatal("汇报结论变化应不等值")
	}
	same.Report.Conclusion = "结论"
	same.BubbleLines = []string{"需要你回答：?"}
	if base.Equal(same) {
		t.Fatal("冒泡行变化应不等值")
	}
}
