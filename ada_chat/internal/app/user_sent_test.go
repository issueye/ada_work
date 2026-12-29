package app

// 紧急 bug 回归:用户后续发送的消息在主对话区不显示。
// 插话/steer/续聊/排队成功必须落发送记录(主对话气泡+
// 去向标记的数据源),失败不得落假成功记录、不得与
// fallback 排队/新一轮双气泡;失败 dead 气泡明示;排队记录随排空/撤回/停止
// 删除、改道插话更新去向;系统排队不产生用户气泡。

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func requireOneSent(t *testing.T, s *Session, text, routePart string, anchor int) UserSentRecord {
	t.Helper()
	if len(s.UserSent) != 1 {
		t.Fatalf("应恰一条发送记录: %+v", s.UserSent)
	}
	rec := s.UserSent[0]
	if rec.Text != text || !strings.Contains(rec.Route, routePart) ||
		rec.AnchorTurnID != anchor || rec.ID <= 0 || rec.At.IsZero() {
		t.Fatalf("发送记录不符: %+v want text=%q route~%q anchor=%d",
			rec, text, routePart, anchor)
	}
	if s.Preview != text || s.Updated.IsZero() {
		t.Fatalf("记录应更新 Preview/Updated: preview=%q updated=%v", s.Preview, s.Updated)
	}
	return rec
}

// 插话注入当前轮成功落记录锚当前轮;注入失败只落排队
// 记录一条,不冒充已插话。
func TestUserSentSteerMainAndInjectFailure(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	a.Draft = "嗯,先这样推进"
	a.Send()
	requireOneSent(t, a.Sessions[0], "嗯,先这样推进", "已插话当前轮", 2)

	eng.injectErr = errors.New("通道断开")
	a.Draft = "嗯,再说一句"
	a.Send()
	s := a.Sessions[0]
	if len(s.UserSent) != 2 || s.UserSent[1].Route != "排队中" ||
		len(a.queuedTexts(s)) != 1 ||
		a.queuedEnvelopes(s)[0].ID != s.UserSent[1].MailboxID {
		t.Fatalf("注入失败应只落排队记录并与队列信封对齐: sent=%+v queue=%v",
			s.UserSent, a.queuedTexts(s))
	}
}

// steer 成功(发送路由与弹窗直调同一入队落点)落记录带
// 子代理名与送达/排入标记;明确未送达 fallback 只落排队
// 记录,不明失败标 dead 气泡明示可重试(批2,不吞消息)。
func TestUserSentSteerSuccessAndFailure(t *testing.T) {
	eng := &fakeSteerEngine{delivery: "queued"}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7, nextID: 50}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	// 任务弹窗/检查器面板直调 SteerSubagent 同一落点。
	if _, err := a.SteerSubagent(7, 2, "call-1", "重点看移动端"); err != nil {
		t.Fatal(err)
	}
	requireOneSent(t, a.Sessions[0], "重点看移动端",
		"发给子代理「前端分析」·已排入", 2)

	// steer 转续聊也明确未送达 fallback 排队:只有排队记录。
	eng2 := &failContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("subagent: 该子代理不在运行中,消息未送达")}}
	a2 := busyRouteApp(&eng2.fakeSteerEngine)
	a2.Engine = eng2
	a2.Draft = "补充一下,重点看移动端适配"
	a2.Send()
	s2 := a2.Sessions[0]
	if len(s2.UserSent) != 1 || s2.UserSent[0].Route != "排队中" ||
		len(a2.queuedTexts(s2)) != 1 {
		t.Fatalf("fallback 排队应只落排队记录: sent=%+v queue=%v", s2.UserSent, a2.queuedTexts(s2))
	}

	// 不明失败标 dead:草稿清(已受理),气泡明示未确认送
	// 达可重试,不排队不自动重发防双份。
	eng3 := &fakeSteerEngine{steerErr: errors.New("RPC 请求失败: context deadline exceeded")}
	a3 := &App{Engine: eng3, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7}
	a3.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	a3.Draft = "当前完成情况"
	a3.Send()
	if a3.Draft != "" || len(a3.queuedTexts(a3.Sessions[0])) != 0 ||
		len(a3.Sessions[0].UserSent) != 1 ||
		!strings.Contains(a3.Sessions[0].UserSent[0].Route, "未确认送达") {
		t.Fatalf("不明失败应标 dead 气泡明示: draft=%q sent=%+v",
			a3.Draft, a3.Sessions[0].UserSent)
	}

	// 转续聊也明确未送达 fallback 新一轮:真气泡零记录防双份。
	eng4 := &failContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("subagent: 该子代理不在运行中,消息未送达")}}
	a4 := &App{Engine: eng4, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7, nextID: 50}
	a4.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	a4.Draft = "当前完成情况"
	a4.Send()
	s4 := a4.Sessions[0]
	foundUser := false
	for _, m := range s4.Messages {
		if m.Role == RoleUser && m.Text == "当前完成情况" {
			foundUser = true
		}
	}
	if !foundUser || len(s4.UserSent) != 0 {
		t.Fatalf("fallback 新一轮应真气泡零记录: msgs=%d sent=%+v",
			len(s4.Messages), s4.UserSent)
	}
}

// 续聊受理成功落记录(直调=弹窗,Send 路由同入队落点);
// 引擎同步报错回滚卡片且信封 dead 气泡明示;主轮忙插话续派成功落
// 「已插话当前轮·续聊子代理」记录,注入失败只落排队。
func TestUserSentContinueSuccessAndFailure(t *testing.T) {
	doneCard := func() *ToolCall {
		return &ToolCall{ID: "call-0", Name: "subagent", State: ToolDone,
			Args:    `{"description":"后端分析"}`,
			Details: `{"subagent":{"childSessionId":"child-0","agent":"explore","description":"后端分析","status":"ok"}}`}
	}
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7, nextID: 50}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{doneCard()}},
	}}}
	if err := a.ContinueSubagent(7, 2, "call-0", "继续查接口"); err != nil {
		t.Fatal(err)
	}
	requireOneSent(t, a.Sessions[0], "继续查接口",
		"续聊子代理「后端分析」·已发送", 2)

	// 同步报错回滚卡片:dead 气泡明示未送达可重试。
	a2 := &App{Engine: &syncFailSubagentEngine{},
		Bots: []*Bot{{ID: 1, Name: "研究员"}}, ActiveID: 7, nextID: 50}
	a2.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{doneCard()}},
	}}}
	if err := a2.ContinueSubagent(7, 2, "call-0", "继续查"); err == nil {
		t.Fatal("同步报错应返回错误")
	}
	if len(a2.Sessions[0].UserSent) != 1 ||
		!strings.Contains(a2.Sessions[0].UserSent[0].Route, "未送达") {
		t.Fatalf("同步报错应 dead 气泡明示未送达: %+v", a2.Sessions[0].UserSent)
	}

	// 主轮忙:插话注入请当前轮续派,记录带续聊去向锚当前轮。
	eng3 := &fakeSteerEngine{}
	a3 := busyRouteApp(eng3)
	a3.Sessions[0].Messages[0].Tools = append(
		a3.Sessions[0].Messages[0].Tools, doneCard())
	a3.Draft = "继续后端分析,追问接口部分"
	if d, show := a3.RouteFor(); !show || d.Kind != RouteContinue {
		t.Fatalf("前置路由应续聊: %+v show=%v", d, show)
	}
	a3.Send()
	requireOneSent(t, a3.Sessions[0], "继续后端分析,追问接口部分",
		"已插话当前轮·续聊子代理「后端分析」", 2)

	// 主轮忙注入失败:只落排队记录。
	eng3.injectErr = errors.New("通道断开")
	a3.Draft = "继续后端分析,再追问缓存"
	a3.Send()
	s3 := a3.Sessions[0]
	if len(s3.UserSent) != 2 || s3.UserSent[1].Route != "排队中" ||
		len(a3.queuedTexts(s3)) != 1 {
		t.Fatalf("续聊注入失败应只落排队记录: sent=%+v queue=%v",
			s3.UserSent, a3.queuedTexts(s3))
	}
}

// 排队生命周期:Enqueue/QueueWait 落排队记录并对齐;
// 排空删记录变真气泡、撤回删记录、改道插话更新去向、
// 停止清队列删排队记录保留其它记录;系统排队零记录。
func TestUserSentQueueLifecycle(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	s := a.Sessions[0]

	// QueueWait:排队记录带等完成标记,绑定仍在。
	a.Draft = "等它完成后基于结果写汇总"
	a.Send()
	if len(a.queuedTexts(s)) != 1 || len(s.UserSent) != 1 ||
		!strings.Contains(s.UserSent[0].Route, "排队中·等「") ||
		a.queuedEnvelopes(s)[0].ID != s.UserSent[0].MailboxID ||
		a.queuedEnvelopes(s)[0].Payload.TaskKey == "" {
		t.Fatalf("QueueWait 应落排队记录并与信封对齐: sent=%+v queue=%v",
			s.UserSent, a.queuedTexts(s))
	}
	// 撤回删记录。
	if !a.MailboxWithdraw(s.ID, s.UserSent[0].MailboxID) ||
		len(a.queuedTexts(s)) != 0 || len(s.UserSent) != 0 {
		t.Fatalf("撤回后队列与记录应都清: queue=%v sent=%+v", a.queuedTexts(s), s.UserSent)
	}

	// Enqueue 两条:改道插话第一条更新去向保留气泡,
	// 排空第二条删记录变真气泡。
	if !a.Enqueue("排队第一条") || !a.Enqueue("排队第二条") {
		t.Fatal("Enqueue 应成功")
	}
	if len(s.UserSent) != 2 || s.UserSent[0].Route != "排队中" ||
		a.queuedEnvelopes(s)[0].ID != s.UserSent[0].MailboxID ||
		a.queuedEnvelopes(s)[1].ID != s.UserSent[1].MailboxID {
		t.Fatalf("Enqueue 应落排队记录并与信封对齐: sent=%+v", s.UserSent)
	}
	if err := a.InjectQueued(s.UserSent[0].MailboxID); err != nil {
		t.Fatal(err)
	}
	if len(a.queuedTexts(s)) != 1 || len(s.UserSent) != 2 ||
		s.UserSent[0].Route != "已注入当前轮" ||
		s.UserSent[0].AnchorTurnID != 2 {
		t.Fatalf("改道插话应保留气泡更新去向: sent=%+v queue=%v",
			s.UserSent, a.queuedTexts(s))
	}
	// 结束当前轮触发排空:第二条变真用户气泡,记录删。
	s.Messages[1].Streaming = false
	a.drainQueue(s, eng)
	if len(a.queuedTexts(s)) != 0 || len(s.UserSent) != 1 ||
		s.UserSent[0].Text != "排队第一条" {
		t.Fatalf("排空应删排队记录防双份: sent=%+v queue=%v", s.UserSent, a.queuedTexts(s))
	}
	foundUser := false
	for _, m := range s.Messages {
		if m.Role == RoleUser && m.Text == "排队第二条" {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatal("排空应落真用户气泡")
	}

	// 系统排队零记录;停止清队列删排队记录、保留已注入记录。
	seedQueued(a, s, "系统通知消息")
	if !a.Enqueue("停止前排队") {
		t.Fatal("Enqueue 应成功")
	}
	if len(s.UserSent) != 2 {
		t.Fatalf("系统排队不应产生记录: %+v", s.UserSent)
	}
	// 当前轮是排空新起的 streaming 轮,停止它清队列。
	if !a.StopTurn() {
		t.Fatal("StopTurn 应成功")
	}
	if len(a.queuedTexts(s)) != 0 ||
		len(s.UserSent) != 1 || s.UserSent[0].Route != "已注入当前轮" {
		t.Fatalf("停止应清队列与排队记录保留其它: queue=%v sent=%+v",
			a.queuedTexts(s), s.UserSent)
	}
}

// 旧数据旧 queue 平行数组兼容读入迁信箱（批 5）；恢复
// 归一丢无效记录、id 计入高水位；新 state 不写旧字段。
func TestUserSentLegacyAndRestore(t *testing.T) {
	var s Session
	if err := json.Unmarshal([]byte(
		`{"id":7,"botId":1,"queue":["旧排队"],"queueTaskIds":["T1"]}`), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.UserSent) != 0 {
		t.Fatalf("旧数据应无记录: %+v", s)
	}
	a := &App{Bots: []*Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 7, Sessions: []*Session{&s}}
	a.normalizeRestored()
	if got := a.queuedTexts(&s); len(got) != 1 || got[0] != "旧排队" ||
		a.queuedEnvelopes(&s)[0].Payload.TaskKey != "T1" {
		t.Fatalf("恢复应把旧队列迁入信箱: %v", got)
	}

	var s2 Session
	if err := json.Unmarshal([]byte(`{"id":8,"botId":1,
		"queue":["一","二"],"queueSentIds":[99,0],
		"userSent":[{"id":99,"text":"一","route":"排队中"},
		            {"id":99,"text":"重复"},
		            {"id":0,"text":"无效"},
		            {"id":100,"text":"  "}]}`), &s2); err != nil {
		t.Fatal(err)
	}
	a2 := &App{Bots: []*Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 8, Sessions: []*Session{&s2}}
	a2.normalizeRestored()
	if len(s2.UserSent) != 1 || s2.UserSent[0].ID != 99 ||
		len(a2.queuedTexts(&s2)) != 2 || a2.nextID < 99 {
		t.Fatalf("恢复应丢无效记录/迁旧队列/计高水位: sent=%+v queue=%v next=%d",
			s2.UserSent, a2.queuedTexts(&s2), a2.nextID)
	}
	raw, err := json.Marshal(&s2)
	if err != nil || !strings.Contains(string(raw), `"userSent"`) ||
		strings.Contains(string(raw), `"queue"`) ||
		strings.Contains(string(raw), "queueSentIds") {
		t.Fatalf("记录应落盘且旧队列字段不写: %s %v", raw, err)
	}
}
