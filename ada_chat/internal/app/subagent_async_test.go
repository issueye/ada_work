package app

// 批3 桌面侧:异步派发释放会话后完成回送(卡片/收件箱/
// 待注入/绑定排队触发)、steer 送达明示、路由五类判定与
// 改道、孤儿完成记收件箱。

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSteerEngine struct {
	fakeSubagentEngine
	delivery    string
	steerErr    error
	stopped     bool
	steerText   string
	steerHandle string
	sent        []string
	// 插话/转后台注入记录(去阻塞):injected 是 session 级,
	// turnInjected 是带轮级;injectErr 同时挡两条通道。
	mu           sync.Mutex
	injected     []string
	turnInjected []string
	injectErr    error
}

func (f *fakeSteerEngine) InjectContext(_ int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.injectErr != nil {
		return f.injectErr
	}
	f.injected = append(f.injected, text)
	return nil
}

func (f *fakeSteerEngine) InjectContextForTurn(_, _ int, text, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.injectErr != nil {
		return f.injectErr
	}
	f.turnInjected = append(f.turnInjected, text)
	return nil
}

func (f *fakeSteerEngine) turnInjectedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.turnInjected)
}

func (f *fakeSteerEngine) SteerSubagent(_ *Bot, handle, _, text string) (string, error) {
	f.steerText = text
	f.steerHandle = handle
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
		{"嗯", RouteSteer}, // 去阻塞:不确定也 steer 最近活跃子代理,不保守排队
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

// busyRouteApp 造主轮生成中+后台子代理运行中的会话(去阻塞路由)。
func busyRouteApp(eng *fakeSteerEngine) *App {
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot, Messages: []*Message{
		{ID: 1, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{
			asyncCard("call-1", "前端分析"),
			{ID: "call-2", Name: "subagent", State: ToolRunning, LiveSubagent: true,
				Args:    `{"description":"后端分析","taskId":"T2"}`,
				Details: `{"subagent":{"childSessionId":"child-2","agent":"explore","description":"后端分析","taskId":"T2","status":"running","async":true,"handle":"call-2"}}`},
		}},
		{ID: 2, Role: RoleAssistant, Streaming: true, ExecMode: ExecModeRobot},
	}}}
	return a
}

// 生成中再发默认 steer:不确定/简单问答/新任务都注入当前轮,
// 只有明说等结果才排队绑定;纠正未指名发给最近活跃子代理。
func TestRouteBusyDefaultsSteerMain(t *testing.T) {
	a := busyRouteApp(&fakeSteerEngine{})
	cases := []struct {
		draft string
		kind  RouteKind
	}{
		{"嗯", RouteSteerMain},
		{"这个项目用的什么语言?", RouteSteerMain},
		{"帮我分析一下数据库的慢查询问题并给出优化方案", RouteSteerMain},
		{"等它完成后基于结果写汇总", RouteQueueWait},
		{"补充一下,重点看移动端适配", RouteSteer},
	}
	for _, tc := range cases {
		a.Draft = tc.draft
		a.ClearRouteOverride()
		d, show := a.RouteFor()
		if !show || d.Kind != tc.kind {
			t.Fatalf("draft %q 路由 = %v show=%v,期望 %v", tc.draft, d.Kind, show, tc.kind)
		}
		if !strings.Contains(d.Reason, "改道") {
			t.Fatalf("chip 理由应明示可改道: %q", d.Reason)
		}
		if tc.kind == RouteSteerMain && d.Turn != 2 {
			t.Fatalf("steerMain 应指向当前轮 2: %+v", d)
		}
		if tc.draft == "补充一下,重点看移动端适配" && d.Title != "后端分析" {
			t.Fatalf("未指名纠正应默认最近活跃子代理: %+v", d)
		}
	}
	// 改道选项保留插话与排队两条路。
	a.Draft = "嗯"
	kinds := map[RouteKind]bool{}
	for _, opt := range a.RouteOptions() {
		kinds[opt.Kind] = true
	}
	if !kinds[RouteSteerMain] || !kinds[RouteQueue] {
		t.Fatalf("改道应含插话与排队: %v", kinds)
	}
}

// 插话发送:注入当前轮并清草稿,不进队列不开新轮;注入失败
// 明示通知后排队兜底,不丢消息不假成功。
func TestSendSteerMainInjectsOrQueuesWithNotice(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	a.Draft = "嗯,先这样推进"
	a.Send()
	if len(eng.injected) != 1 || !strings.Contains(eng.injected[0], "用户插话") ||
		!strings.Contains(eng.injected[0], "嗯,先这样推进") {
		t.Fatalf("插话应注入当前轮: %v", eng.injected)
	}
	if a.Draft != "" || len(a.Sessions[0].Queue) != 0 || len(eng.sent) != 0 {
		t.Fatalf("插话后应清草稿不排队不开新轮: draft=%q queue=%v sent=%v",
			a.Draft, a.Sessions[0].Queue, eng.sent)
	}
	// 注入失败:排队兜底+通知明示。
	eng.injectErr = errors.New("通道断开")
	a.Draft = "嗯,再说一句"
	a.Send()
	if len(a.Sessions[0].Queue) != 1 || a.Draft != "" {
		t.Fatalf("注入失败应排队兜底: queue=%v draft=%q", a.Sessions[0].Queue, a.Draft)
	}
	found := false
	for _, n := range a.Notices {
		if n.Title == "插话未送达当前轮" {
			found = true
		}
	}
	if !found {
		t.Fatalf("注入失败应通知明示: %+v", a.Notices)
	}
}

// 主轮忙时续聊已结束子代理:插话注入请当前轮续派同一子
// 会话,不排队等主轮结束。
func TestSendContinueWhileBusySteersMain(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 1, Role: RoleAssistant, Tools: []*ToolCall{
			{ID: "call-0", Name: "subagent", State: ToolDone,
				Args:    `{"description":"后端分析"}`,
				Details: `{"subagent":{"childSessionId":"child-0","agent":"explore","description":"后端分析","status":"ok"}}`},
		}},
		{ID: 2, Role: RoleAssistant, Streaming: true},
	}}}
	a.Draft = "继续后端分析,追问接口部分"
	a.Send()
	if len(eng.injected) != 1 || !strings.Contains(eng.injected[0], "child-0") ||
		!strings.Contains(eng.injected[0], "追问接口部分") {
		t.Fatalf("续聊应插话注入当前轮续派: %v", eng.injected)
	}
	if len(a.Sessions[0].Queue) != 0 || a.Draft != "" {
		t.Fatalf("续聊插话不应排队: queue=%v draft=%q", a.Sessions[0].Queue, a.Draft)
	}
}

// 主轮超阈值转后台:注入 async 派发指令(上限两次强提醒),
// 非机器人轮不注入,注入失败通知明示不假成功。
func TestMaybeBackgroundRobotTurn(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour // 再挂的定时器别在套件中途真触发
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	if !a.maybeBackgroundRobotTurn(7, 2) {
		t.Fatal("机器人主轮超阈值应注入转后台")
	}
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "async=true") ||
		!strings.Contains(eng.turnInjected[0], "释放会话") {
		t.Fatalf("转后台文案应要求异步派发释放会话: %v", eng.turnInjected)
	}
	if !a.maybeBackgroundRobotTurn(7, 2) || eng.turnInjectedCount() != 2 {
		t.Fatal("仍占会话应有第二次强提醒")
	}
	if a.maybeBackgroundRobotTurn(7, 2) || eng.turnInjectedCount() != 2 {
		t.Fatal("同一轮转后台注入上限两次")
	}
	// 轮次已结束不注入。
	a.Sessions[0].Messages[1].Streaming = false
	if a.maybeBackgroundRobotTurn(7, 2) {
		t.Fatal("已结束轮不应注入转后台")
	}
	a.Sessions[0].Messages[1].Streaming = true
	// 非机器人轮不转后台。
	a.Sessions[0].Messages[1].ExecMode = ExecModeAgent
	a.Sessions[0].Messages[1].Parts = nil
	if a.maybeBackgroundRobotTurn(7, 2) {
		t.Fatal("AGENT 轮不应自动转后台")
	}
	// 注入失败:明示通知,不报成功。
	a.Sessions[0].Messages[1].ExecMode = ExecModeRobot
	eng.injectErr = errors.New("不支持带轮注入")
	if a.maybeBackgroundRobotTurn(7, 2) {
		t.Fatal("注入失败不应报转后台成功")
	}
	found := false
	for _, n := range a.Notices {
		if n.Title == "自动转后台未送达" {
			found = true
		}
	}
	if !found {
		t.Fatalf("转后台失败应通知明示: %+v", a.Notices)
	}
}

// 发送机器人轮后定时器到时自动注入转后台(阈值缩短实测)。
func TestRobotTurnBackgroundTimerArmsOnSend(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = 10 * time.Millisecond
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7, nextID: 100}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot}}
	a.Draft = "分析这个仓库"
	a.Send()
	if !a.Sessions[0].Running() {
		t.Fatal("发送后应有机器人轮在生成")
	}
	deadline := time.Now().Add(2 * time.Second)
	for eng.turnInjectedCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if eng.turnInjectedCount() == 0 {
		t.Fatal("超阈值后应自动注入转后台指令")
	}
	// 等强提醒也耗尽(上限两次后不再挂定时器),不把悬空
	// 定时器留给后续用例。
	deadline = time.Now().Add(2 * time.Second)
	for eng.turnInjectedCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if eng.turnInjectedCount() != 2 {
		t.Fatalf("应注入两次后停: %d", eng.turnInjectedCount())
	}
}

// 机器人模式发送文本带快速派发纪律(先回复+派发,
// 不长跑主轮);AGENT 轮不带。
func TestRobotSendCarriesDispatchDiscipline(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour // 转后台定时器别在套件中途真触发
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7, nextID: 100}
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot}}
	a.Draft = "分析这个仓库"
	a.Send()
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "主会话快速派发纪律") ||
		!strings.Contains(eng.sent[0], "async=true") ||
		!strings.Contains(eng.sent[0], "只做任务管理与派发") ||
		!strings.Contains(eng.sent[0], "简单问答") ||
		!strings.Contains(eng.sent[0], "先给出计划和方向") ||
		!strings.Contains(eng.sent[0], "子代理计划回送") ||
		!strings.Contains(eng.sent[0], "子代理计划未回送") ||
		!strings.Contains(eng.sent[0], "不要编造计划") {
		t.Fatalf("机器人轮发送文本应带快速派发纪律: %v", eng.sent)
	}
	if strings.Contains(a.Sessions[0].Messages[0].Text, "快速派发纪律") {
		t.Fatal("纪律不应写进用户消息记录")
	}
	// AGENT 轮不带纪律。
	a2 := &App{Engine: &fakeSteerEngine{}, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7, nextID: 100}
	a2.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindSide, ExecMode: ExecModeAgent}}
	a2.Draft = "你好"
	a2.Send()
	if len(a2.Engine.(*fakeSteerEngine).sent) != 1 ||
		strings.Contains(a2.Engine.(*fakeSteerEngine).sent[0], "快速派发纪律") {
		t.Fatalf("AGENT 轮不应带派发纪律: %v", a2.Engine.(*fakeSteerEngine).sent)
	}
}

// 步数软闸:机器人主轮非子代理工具达阈值注入转派发提醒,
// 子代理派发不计数,未达阈值不注入;只提醒不硬停。
func TestRobotTurnStepGate(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	sess, m := a.Sessions[0], a.Sessions[0].Messages[1]
	for i := 0; i < robotTurnBackgroundSteps-1; i++ {
		m.Tools = append(m.Tools, &ToolCall{ID: "t", Name: "read_file", State: ToolDone})
	}
	// 子代理派发不计数:再加派发卡仍未达阈值。
	m.Tools = append(m.Tools, &ToolCall{ID: "sub", Name: "subagent", State: ToolDone})
	if a.maybeBackgroundRobotTurnBySteps(sess, m) || eng.turnInjectedCount() != 0 {
		t.Fatal("未达步数阈值不应注入转派发")
	}
	m.Tools = append(m.Tools, &ToolCall{ID: "t2", Name: "grep", State: ToolDone})
	if !a.maybeBackgroundRobotTurnBySteps(sess, m) || eng.turnInjectedCount() != 1 {
		t.Fatal("达步数阈值应注入转派发软提醒")
	}
	if !m.Streaming {
		t.Fatal("步数软闸不硬停轮次")
	}
	// 同步数不重复注入(第二次需两倍步数)。
	if a.maybeBackgroundRobotTurnBySteps(sess, m) || eng.turnInjectedCount() != 1 {
		t.Fatal("同步数不应重复注入")
	}
}

// planWaitApp 造机器人主轮生成中+异步派发卡的夹具(计划
// 回送三例共用):主轮消息 id=2 正在生成,卡片在其上。
func planWaitApp(eng *fakeSteerEngine) (*App, *Session, *Message) {
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员",
		State: BotRunning}}, ActiveID: 7}
	m := &Message{ID: 2, Role: RoleAssistant, Streaming: true,
		ExecMode: ExecModeRobot, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}}
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot, Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "分析前端"}, m,
		}}
	a.Sessions = []*Session{sess}
	return a, sess, m
}

func planProgress(transcript string) ToolEvent {
	return ToolEvent{ID: "call-1", Status: "running",
		Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"前端分析","taskId":"T1","status":"running","async":true,"handle":"call-1","transcript":[` + transcript + `]}}`}
}

// 子代理首个计划信号回送仍在生成的主轮:注入计划全文+
// 据此同步方向后结束本轮;同卡只回送一次。
func TestSubagentPlanReturnsToStreamingMainTurn(t *testing.T) {
	old := subagentPlanWaitAfter
	subagentPlanWaitAfter = time.Hour // 等待上限别在用例中途真触发
	defer func() { subagentPlanWaitAfter = old }()
	eng := &fakeSteerEngine{}
	a, _, _ := planWaitApp(eng)
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先看路由与状态管理,再查构建配置;方向是定位首屏慢的根因。"}`))
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "子代理计划回送") ||
		!strings.Contains(eng.turnInjected[0], "先看路由与状态管理") ||
		!strings.Contains(eng.turnInjected[0], "据此") ||
		!strings.Contains(eng.turnInjected[0], "不要自己执行") {
		t.Fatalf("计划应回送主轮: %v", eng.turnInjected)
	}
	// 后续进展不重复回送。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先看路由与状态管理,再查构建配置;方向是定位首屏慢的根因。"},{"kind":"assistant","text":"进展更新"}`))
	if eng.turnInjectedCount() != 1 {
		t.Fatalf("同卡计划只回送一次: %v", eng.turnInjected)
	}
}

// 主轮已结束时计划进待注入上下文下一轮同步,不追开新轮、
// 不假装已回复用户;AGENT 轮不走计划回送。
func TestSubagentPlanAfterMainTurnEndedGoesPending(t *testing.T) {
	old := subagentPlanWaitAfter
	subagentPlanWaitAfter = time.Hour
	defer func() { subagentPlanWaitAfter = old }()
	eng := &fakeSteerEngine{}
	a, sess, m := planWaitApp(eng)
	m.Streaming = false
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先盘点接口,再逐个核对。"}`))
	if eng.turnInjectedCount() != 0 {
		t.Fatalf("主轮已结束不应注入: %v", eng.turnInjected)
	}
	pending := strings.Join(sess.PendingContext, "\n")
	if !strings.Contains(pending, "先盘点接口") ||
		!strings.Contains(pending, "下一轮") {
		t.Fatalf("计划应进待注入上下文: %q", pending)
	}
	// AGENT 轮:主轮自己执行,不回送不待注入。
	eng2 := &fakeSteerEngine{}
	a2, sess2, m2 := planWaitApp(eng2)
	m2.ExecMode = ExecModeAgent
	a2.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:自己干。"}`))
	if eng2.turnInjectedCount() != 0 || len(sess2.PendingContext) != 0 {
		t.Fatalf("AGENT 轮不应走计划回送: injected=%v pending=%v",
			eng2.turnInjected, sess2.PendingContext)
	}
}

// 等待上限到仍无计划:注入超时明示(已派发、计划未回送、
// 不编造);计划迟到仍回送主轮补同步。
func TestSubagentPlanTimeoutExplicitAndLatePlan(t *testing.T) {
	old := subagentPlanWaitAfter
	subagentPlanWaitAfter = 10 * time.Millisecond
	defer func() { subagentPlanWaitAfter = old }()
	eng := &fakeSteerEngine{}
	a, _, _ := planWaitApp(eng)
	// 首个进展只有工具调用、无计划信号:挂等待上限。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"tool","name":"read_file","status":"ok"}`))
	deadline := time.Now().Add(2 * time.Second)
	for eng.turnInjectedCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "子代理计划未回送") ||
		!strings.Contains(eng.turnInjected[0], "不要编造") ||
		!strings.Contains(eng.turnInjected[0], "计划尚未回送") {
		t.Fatalf("等待上限到应注入超时明示: %v", eng.turnInjected)
	}
	// 计划迟到:主轮还在生成就补回送,不因超时丢弃。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"tool","name":"read_file","status":"ok"},{"kind":"assistant","text":"计划:先复现,再定位。"}`))
	if eng.turnInjectedCount() != 2 ||
		!strings.Contains(eng.turnInjected[1], "子代理计划回送") ||
		!strings.Contains(eng.turnInjected[1], "先复现") {
		t.Fatalf("迟到计划应补回送: %v", eng.turnInjected)
	}
}

// 计划信号提取:plan_set 步骤可作计划,首段发言优先于
// 后续进展,无信号不冒充计划。
func TestSubagentPlanOfSignals(t *testing.T) {
	var d subagentCardDetails
	d.Subagent.Transcript = []struct {
		Kind   string `json:"kind"`
		Name   string `json:"name,omitempty"`
		Text   string `json:"text,omitempty"`
		Args   string `json:"args,omitempty"`
		Status string `json:"status,omitempty"`
	}{
		{Kind: "tool", Name: "plan_set",
			Args: `{"steps":[{"title":"盘点现状"},{"content":"逐项核对"},"汇总汇报"]}`},
	}
	plan, ok := subagentPlanOf(d)
	if !ok || !strings.Contains(plan, "1. 盘点现状") ||
		!strings.Contains(plan, "2. 逐项核对") ||
		!strings.Contains(plan, "3. 汇总汇报") {
		t.Fatalf("plan_set 步骤应拼成计划: %q ok=%v", plan, ok)
	}
	d.Subagent.Transcript = d.Subagent.Transcript[:0]
	if _, ok := subagentPlanOf(d); ok {
		t.Fatal("无计划信号不应冒充计划")
	}
}

// 派发修复批3:主轮同轮派发后自己跑写工具,自动取消原子
// 代理并明示;只读工具不触发。
func TestTakeoverCancelsSameTurnSubagent(t *testing.T) {
	eng := &fakeSteerEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员"}}}
	card := asyncCard("call-1", "克隆 go_dao")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain}
	m := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot, Streaming: true,
		Tools: []*ToolCall{card}}
	a.maybeCancelTakenOverSubagents(sess, m, &ToolCall{Name: "read_file"})
	if eng.stopped {
		t.Fatal("只读工具不应触发接管清理")
	}
	a.maybeCancelTakenOverSubagents(sess, m, &ToolCall{Name: "run_shell"})
	if !eng.stopped {
		t.Fatal("主轮跑写/执行工具应自动取消同轮子代理")
	}
	if note := a.SubagentSteerNote(7, "call-1"); !strings.Contains(note, "接管") {
		t.Fatalf("取消应明示: %q", note)
	}
	if pending := strings.Join(sess.PendingContext, "\n"); !strings.Contains(pending, "接管清理") {
		t.Fatalf("应进待注入上下文: %q", pending)
	}
}

// 真机 bug 回归(截图):路由条把「当前完成情况」定给运行中
// T3,steer 报 EINVAL「该子代理不在运行中」后点发送像没
// 反应——只有卡片一行截断报错。明确未送达必须自动回退
// 新一轮(空闲)/排队(忙)+toast 明示,消息真发出;路由条
// 此后不再定给该卡片。不明失败(超时)保留草稿不重发。
func TestRouteSteerEINVALFallsBackWithNotice(t *testing.T) {
	einval := errors.New("EINVAL: control-rpc: EINVAL: control: EINVAL: subagent: 该子代理不在运行中(已结束或未登记),消息未送达;已结束可续派/续聊")
	eng := &fakeSteerEngine{steerErr: einval}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7}
	card := asyncCard("call-1", "T3 汇总分析并落盘交付物")
	a.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{card}},
	}}}
	a.Draft = "当前完成情况"
	if d, show := a.RouteFor(); !show || d.Kind != RouteSteer {
		t.Fatalf("前置路由应定给运行中子代理: %+v show=%v", d, show)
	}
	a.Send()
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "当前完成情况") {
		t.Fatalf("明确未送达应回退新一轮真发出: sent=%v draft=%q", eng.sent, a.Draft)
	}
	if a.Draft != "" {
		t.Fatalf("回退发出后草稿应清(消息已在新一轮): %q", a.Draft)
	}
	found := false
	for _, n := range a.Notices {
		if strings.Contains(n.Title, "已改新一轮") && strings.Contains(n.Text, "不在运行中") &&
			!strings.Contains(n.Text, "EINVAL") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应 toast 明示原因与新去向(人话非错误码链): %+v", a.Notices)
	}
	if note := a.SubagentSteerNote(7, "call-1"); !strings.Contains(note, "不在运行中") ||
		strings.Contains(note, "EINVAL") {
		t.Fatalf("卡片失败明示应是人话: %q", note)
	}
	// 路由条与真实可达性一致:同一卡片不再被定为 steer 去向。
	a.Draft = "再问一句"
	if d, show := a.RouteFor(); show && d.Kind == RouteSteer && d.ToolID == "call-1" {
		t.Fatalf("不可达卡片不应再定去向: %+v", d)
	}
}

// 主轮忙时 steer 明确未送达回退排队;超时类不明失败保留
// 草稿+通知,不自动重发防双份。steer 寻址认 details.handle
// 不认卡片 id(句柄唯一化后两者不同)。
func TestRouteSteerFallbackQueueAndAmbiguousKeepsDraft(t *testing.T) {
	eng := &fakeSteerEngine{steerErr: errors.New("EINVAL: subagent: 该子代理不在运行中(已结束或未登记),消息未送达")}
	a := busyRouteApp(eng)
	// 卡片 handle 与 id 不同:寻址必须用 handle。
	card := a.Sessions[0].Messages[0].Tools[1]
	card.Details = strings.Replace(card.Details, `"handle":"call-2"`, `"handle":"call-2#7"`, 1)
	a.Draft = "补充一下,重点看移动端适配"
	a.Send()
	if eng.steerHandle != "call-2#7" {
		t.Fatalf("steer 应认 details.handle: %q", eng.steerHandle)
	}
	if q := a.Sessions[0].Queue; len(q) != 1 || !strings.Contains(q[0], "重点看移动端") {
		t.Fatalf("主轮忙明确未送达应回退排队: queue=%v draft=%q", q, a.Draft)
	}
	found := false
	for _, n := range a.Notices {
		if strings.Contains(n.Title, "已改排队") {
			found = true
		}
	}
	if !found {
		t.Fatalf("回退排队应 toast 明示: %+v", a.Notices)
	}
	// 不明失败:保留草稿,不排队不开新轮。
	eng2 := &fakeSteerEngine{steerErr: errors.New("RPC 请求失败: context deadline exceeded")}
	a2 := &App{Engine: eng2, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7}
	a2.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	a2.Draft = "当前完成情况"
	a2.Send()
	if a2.Draft != "当前完成情况" || len(eng2.sent) != 0 || len(a2.Sessions[0].Queue) != 0 {
		t.Fatalf("不明失败应保留草稿不重发: draft=%q sent=%v queue=%v",
			a2.Draft, eng2.sent, a2.Sessions[0].Queue)
	}
	found = false
	for _, n := range a2.Notices {
		if strings.Contains(n.Title, "未确认送达") && strings.Contains(n.Text, "草稿已保留") {
			found = true
		}
	}
	if !found {
		t.Fatalf("不明失败应 toast 明示保留草稿: %+v", a2.Notices)
	}
}
