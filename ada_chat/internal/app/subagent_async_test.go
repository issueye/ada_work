package app

// 批3 桌面侧:异步派发释放会话后完成回送(卡片/收件箱/
// 待消费/绑定排队触发)、steer 送达明示、路由五类判定与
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
	a := activateMailbox(t, &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, ActiveID: 7, nextID: 100})
	card := asyncCard("call-1", "前端分析")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "分析前端"},
			{ID: 2, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{card}},
		}}
	// 依赖结果的排队消息绑定 T1。
	seedQueuedBound(a, sess, "基于结果写汇总", "T1")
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

	// 完成回送:卡片终态+收件箱+待消费结论+绑定触发。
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
	pending := strings.Join(mainNoteTexts(a, sess), "\n")
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "基于结果写汇总") {
		t.Fatalf("绑定排队消息应在完成时触发: sent=%v queue=%v", eng.sent, a.queuedTexts(sess))
	}
	if !strings.Contains(pending, "前端结论正文") {
		t.Fatalf("结论应进主队列待消费批: pending=%q", pending)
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
	// 已结束 steer 不再报错：消费时寻址自动转续聊同一子会话。
	card.State, card.LiveSubagent = ToolDone, false
	delivery, err = a.SteerSubagent(7, 2, "call-1", "迟到")
	if err != nil || delivery != "continued" || eng.text != "迟到" {
		t.Fatalf("已结束 steer 应自动转续聊: delivery=%q err=%v eng=%+v", delivery, err, eng)
	}
	// 单独停止。
	card.State, card.LiveSubagent = ToolRunning, true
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
	if len(a.queuedTexts(sess)) != 1 || a.queuedEnvelopes(sess)[0].Payload.TaskKey != "T1" {
		t.Fatalf("改道应绑定排队: queue=%v", a.queuedTexts(sess))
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
	if a.Draft != "" || len(a.queuedTexts(a.Sessions[0])) != 0 || len(eng.sent) != 0 {
		t.Fatalf("插话后应清草稿不排队不开新轮: draft=%q queue=%v sent=%v",
			a.Draft, a.queuedTexts(a.Sessions[0]), eng.sent)
	}
	// 注入失败:排队兜底+通知明示。
	eng.injectErr = errors.New("通道断开")
	a.Draft = "嗯,再说一句"
	a.Send()
	if len(a.queuedTexts(a.Sessions[0])) != 1 || a.Draft != "" {
		t.Fatalf("注入失败应排队兜底: queue=%v draft=%q", a.queuedTexts(a.Sessions[0]), a.Draft)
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
	if len(a.queuedTexts(a.Sessions[0])) != 0 || a.Draft != "" {
		t.Fatalf("续聊插话不应排队: queue=%v draft=%q", a.queuedTexts(a.Sessions[0]), a.Draft)
	}
}

// 纠正提前(B):步数闸 3 步、时长闸 20 秒是默认值,不是
// 旧的 10 步/60 秒——主轮先探索 6-13 个工具才派发时提醒
// 必须在越界当下就到。
func TestRobotTurnGateDefaults(t *testing.T) {
	if robotTurnBackgroundSteps != 3 {
		t.Fatalf("步数闸应为 3 步: %d", robotTurnBackgroundSteps)
	}
	if robotTurnBackgroundAfter != 20*time.Second {
		t.Fatalf("时长闸应为 20 秒: %v", robotTurnBackgroundAfter)
	}
}

// 主轮超阈值转后台:注入 async 派发指令(上限两次强提醒),
// 非机器人轮不注入,注入失败通知明示不假成功。文案点名已
// 跑工具数与已用时长,不给收尾/验证台阶:立即派发,或明示
// 短任务直做。
func TestMaybeBackgroundRobotTurn(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour // 再挂的定时器别在套件中途真触发
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	m := a.Sessions[0].Messages[1]
	m.At = a.now().Add(-21 * time.Second)
	m.Tools = []*ToolCall{
		{ID: "t1", Name: "read_file", State: ToolDone},
		{ID: "t2", Name: "grep", State: ToolDone},
		{ID: "t3", Name: "read_file", State: ToolDone},
		{ID: "sub", Name: "subagent", State: ToolDone},
	}
	if !a.maybeBackgroundRobotTurn(7, 2) {
		t.Fatal("机器人主轮超阈值应注入转后台")
	}
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "async=true") ||
		!strings.Contains(eng.turnInjected[0], "释放会话") ||
		!strings.Contains(eng.turnInjected[0], "已跑 3 个非子代理工具") ||
		!strings.Contains(eng.turnInjected[0], "已用时约 21 秒") ||
		!strings.Contains(eng.turnInjected[0], "立即") ||
		!strings.Contains(eng.turnInjected[0], "短任务直做") {
		t.Fatalf("转后台文案应点名工具数/时长并要求立即派发或声明短任务直做: %v", eng.turnInjected)
	}
	if strings.Contains(eng.turnInjected[0], "剩余只是收尾") ||
		strings.Contains(eng.turnInjected[0], "就直接收尾") {
		t.Fatalf("转后台文案不应留收尾台阶: %v", eng.turnInjected)
	}
	if !m.Streaming {
		t.Fatal("软提醒不硬停轮次")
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
		!strings.Contains(eng.sent[0], "不要等计划") ||
		!strings.Contains(eng.sent[0], "计划到达后宿主异步回送") ||
		!strings.Contains(eng.sent[0], "派发失败不要自己下场") ||
		!strings.Contains(eng.sent[0], "不编造计划") {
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

// 纪律过程上限(A):派发纪律、机器人 preamble、工具纪律段
// 三处同口径明示派发前最多 2 个只读工具、超过即派发、未知
// 写进派发 prompt、探索本身就是子代理的活。
func TestRobotDisciplineProcessLimit(t *testing.T) {
	for name, text := range map[string]string{
		"robotDispatchDiscipline": robotDispatchDiscipline,
		"robotPreamble":           robotPreamble,
		"toolDiscipline":          toolDiscipline,
	} {
		for _, want := range []string{
			"派发前最多 2 个只读工具摸现状", "超过即派发",
			"把未知写进派发 prompt 让子代理摸", "探索本身就是子代理的活",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺过程上限要点 %q", name, want)
			}
		}
	}
	if !strings.Contains(robotDispatchDiscipline, "3 步") ||
		!strings.Contains(robotDispatchDiscipline, "20 秒") {
		t.Fatal("派发纪律应明示 3 步/20 秒软提醒阈值")
	}
}

// 步数软闸(B 纠正提前):机器人主轮非子代理工具达 3 步
// 注入转派发提醒,2 步不注入,子代理派发不计数;只提醒
// 不硬停、不拒绝工具。文案点名已跑 3 个且无收尾台阶。
func TestRobotTurnStepGate(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a := busyRouteApp(eng)
	sess, m := a.Sessions[0], a.Sessions[0].Messages[1]
	m.At = a.now().Add(-5 * time.Second)
	for i := 0; i < 2; i++ {
		m.Tools = append(m.Tools, &ToolCall{ID: "t", Name: "read_file", State: ToolDone})
	}
	// 子代理派发不计数:2 步+派发卡仍未达 3 步阈值。
	m.Tools = append(m.Tools, &ToolCall{ID: "sub", Name: "subagent", State: ToolDone})
	if a.maybeBackgroundRobotTurnBySteps(sess, m) || eng.turnInjectedCount() != 0 {
		t.Fatal("2 步未达步数阈值不应注入转派发")
	}
	m.Tools = append(m.Tools, &ToolCall{ID: "t2", Name: "grep", State: ToolDone})
	if !a.maybeBackgroundRobotTurnBySteps(sess, m) || eng.turnInjectedCount() != 1 {
		t.Fatal("3 步应注入转派发软提醒")
	}
	if !strings.Contains(eng.turnInjected[0], "已跑 3 个非子代理工具") ||
		!strings.Contains(eng.turnInjected[0], "已用时约 5 秒") ||
		strings.Contains(eng.turnInjected[0], "剩余只是收尾") ||
		strings.Contains(eng.turnInjected[0], "就直接收尾") {
		t.Fatalf("步数闸文案应点名工具数/时长且无收尾台阶: %v", eng.turnInjected)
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
func planWaitApp(t *testing.T, eng *fakeSteerEngine) (*App, *Session, *Message) {
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员",
		State: BotRunning}}, ActiveID: 7}
	m := &Message{ID: 2, Role: RoleAssistant, Streaming: true,
		ExecMode: ExecModeRobot, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}}
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot, Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "分析前端"}, m,
		}}
	a.Sessions = []*Session{sess}
	a.nextID = 100
	return activateMailbox(t, a), sess, m
}

func planProgress(transcript string) ToolEvent {
	return ToolEvent{ID: "call-1", Status: "running",
		Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"前端分析","taskId":"T1","status":"running","async":true,"handle":"call-1","transcript":[` + transcript + `]}}`}
}

// 计划真异步+步边界注入:派发登记即注入释放指令让主轮
// 先回复已派发,不等计划;计划在主轮运行中到达经
// InsertContext 注入下一步并 ack,不挂主轮。同计划不重复
// 注入,释放指令每轮只注入一次。
func TestSubagentPlanAsyncReleaseAndInboxReturn(t *testing.T) {
	eng := &fakeSteerEngine{}
	a, sess, _ := planWaitApp(t, eng)
	// 首个进展无计划信号:只注入释放指令,不等计划。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"tool","name":"read_file","status":"ok"}`))
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "已派发·释放主轮") ||
		!strings.Contains(eng.turnInjected[0], "不要等它的计划") {
		t.Fatalf("派发登记应立即注入释放指令: %v", eng.turnInjected)
	}
	// 计划到达:步边界注入下一步,ack 后条目已汇报。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先看路由与状态管理,再查构建配置;方向是定位首屏慢的根因。"}`))
	if eng.turnInjectedCount() != 1 || len(eng.injected) != 1 ||
		!strings.Contains(eng.injected[0], "先看路由与状态管理") ||
		!strings.Contains(eng.injected[0], "不要重复派发") {
		t.Fatalf("计划应步边界注入: turn=%v injected=%v", eng.turnInjected, eng.injected)
	}
	found := false
	for _, e := range a.Inbox {
		if e.Kind == InboxPlan && strings.Contains(e.Detail, "先看路由与状态管理") && e.Reported {
			found = true
		}
	}
	if !found {
		t.Fatalf("计划应进收件箱并随注入已汇报: %+v", a.Inbox)
	}
	if len(mainNoteTexts(a, sess)) != 0 {
		t.Fatalf("计划注入 ack 后不应留待消费 note: %v", mainNoteTexts(a, sess))
	}
	// 后续同计划不重复注入、不重复释放。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先看路由与状态管理,再查构建配置;方向是定位首屏慢的根因。"},{"kind":"assistant","text":"进展更新"}`))
	if eng.turnInjectedCount() != 1 || len(eng.injected) != 1 {
		t.Fatalf("同卡计划/释放只一次: turn=%v injected=%v", eng.turnInjected, eng.injected)
	}
}

// 主轮已结束时计划进收件箱+主队列待消费,计划 alone 不
// 单独开消费轮;AGENT 轮不走计划回送。
func TestSubagentPlanAfterMainTurnEndedGoesPending(t *testing.T) {
	eng := &fakeSteerEngine{}
	a, sess, m := planWaitApp(t, eng)
	m.Streaming = false
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先盘点接口,再逐个核对。"}`))
	if eng.turnInjectedCount() != 0 {
		t.Fatalf("主轮已结束不应注入: %v", eng.turnInjected)
	}
	pending := strings.Join(pendingMainNoteTexts(a, sess), "\n")
	if !strings.Contains(pending, "先盘点接口") ||
		!strings.Contains(pending, "不要重复派发") {
		t.Fatalf("计划应进主队列待消费: %q", pending)
	}
	if len(consumeMessages(sess)) != 0 {
		t.Fatal("计划 alone 不应单独开消费轮")
	}
	// AGENT 轮:主轮自己执行,不回送不待消费。
	eng2 := &fakeSteerEngine{}
	a2, sess2, m2 := planWaitApp(t, eng2)
	m2.ExecMode = ExecModeAgent
	a2.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:自己干。"}`))
	if eng2.turnInjectedCount() != 0 || len(mainNoteTexts(a2, sess2)) != 0 || len(a2.Inbox) != 0 {
		t.Fatalf("AGENT 轮不应走计划回送: injected=%v pending=%v inbox=%v",
			eng2.turnInjected, mainNoteTexts(a2, sess2), a2.Inbox)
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
	a := activateMailbox(t, &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "研究员", State: BotRunning}}, nextID: 100})
	card := asyncCard("call-1", "克隆 go_dao")
	sess := &Session{ID: 7, BotID: 1, Kind: SessionKindMain}
	a.Sessions = []*Session{sess}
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
	if pending := strings.Join(mainNoteTexts(a, sess), "\n"); !strings.Contains(pending, "接管清理") {
		t.Fatalf("应进主队列待消费: %q", pending)
	}
}

// 真机 bug 回归(截图):路由条把「当前完成情况」定给运行中
// T3,steer 报 EINVAL「该子代理不在运行中」后点发送像没
// 反应。批 4 消费时寻址:注册表已无运行=目标已结束,自动
// 转 continue 续派同一子会话,EINVAL 不抛回发送点;续聊
// 也明确失败时才自动改道新一轮+人话提示。不明失败标
// dead 可重试。
func TestRouteSteerEINVALTurnsContinue(t *testing.T) {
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
	if eng.child != "child-1" || eng.text != "当前完成情况" || len(eng.sent) != 0 {
		t.Fatalf("EINVAL 应自动转续聊同一子会话: child=%q text=%q sent=%v", eng.child, eng.text, eng.sent)
	}
	if a.Draft != "" {
		t.Fatalf("受理后草稿应清: %q", a.Draft)
	}
	if len(a.Sessions[0].UserSent) != 1 ||
		!strings.Contains(a.Sessions[0].UserSent[0].Route, "自动转续聊") ||
		strings.Contains(a.Sessions[0].UserSent[0].Route, "EINVAL") {
		t.Fatalf("气泡应明示自动转续聊且无人话错误码: %+v", a.Sessions[0].UserSent)
	}
	for _, n := range a.Notices {
		if strings.Contains(n.Text, "EINVAL") {
			t.Fatalf("通知不应带错误码链: %+v", n)
		}
	}
	// 路由条与真实可达性一致:同一卡片不再被定为 steer 去向。
	a.Draft = "再问一句"
	if d, show := a.RouteFor(); show && d.Kind == RouteSteer && d.ToolID == "call-1" {
		t.Fatalf("不可达卡片不应再定去向: %+v", d)
	}

	// 续聊也明确失败:自动改道新一轮真发出+人话提示保留。
	engF := &failContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{steerErr: einval}}
	aF := &App{Engine: engF, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7, nextID: 50}
	aF.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Text: "已分发", Tools: []*ToolCall{asyncCard("call-1", "T3 汇总")}},
	}}}
	aF.Draft = "当前完成情况"
	aF.Send()
	if len(engF.sent) != 1 || !strings.Contains(engF.sent[0], "当前完成情况") {
		t.Fatalf("续聊也明确失败应改道新一轮真发出: sent=%v", engF.sent)
	}
	found := false
	for _, n := range aF.Notices {
		if strings.Contains(n.Title, "已改新一轮") && !strings.Contains(n.Text, "EINVAL") {
			found = true
		}
	}
	if !found {
		t.Fatalf("改道应 toast 明示人话原因与新去向: %+v", aF.Notices)
	}
}

// 主轮忙时 steer EINVAL 消费时转续聊(不排队等主轮);
// 续聊也明确失败才改道排队+人话提示;超时类不明失败标
// dead+通知可重试,不自动重发防双份。steer 寻址认 handle
// 不认卡片 id(句柄唯一化后两者不同)。
func TestRouteSteerFallbackQueueAndAmbiguousDead(t *testing.T) {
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
	if eng.child != "child-2" || len(a.queuedTexts(a.Sessions[0])) != 0 {
		t.Fatalf("主轮忙 EINVAL 应转续聊不排队: child=%q queue=%v", eng.child, a.queuedTexts(a.Sessions[0]))
	}
	// 续聊也明确失败:改道排队等主轮结束+toast 明示。
	engF := &failContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("EINVAL: subagent: 该子代理不在运行中(已结束或未登记),消息未送达")}}
	aF := busyRouteApp(&engF.fakeSteerEngine)
	aF.Engine = engF
	aF.Draft = "补充一下,重点看移动端适配"
	aF.Send()
	if q := aF.queuedTexts(aF.Sessions[0]); len(q) != 1 || !strings.Contains(q[0], "重点看移动端") {
		t.Fatalf("续聊也明确失败应改道排队: queue=%v", q)
	}
	found := false
	for _, n := range aF.Notices {
		if strings.Contains(n.Title, "已改排队") {
			found = true
		}
	}
	if !found {
		t.Fatalf("改道排队应 toast 明示: %+v", aF.Notices)
	}
	// 不明失败:标 dead 气泡明示,不排队不开新轮不自动重发。
	eng2 := &fakeSteerEngine{steerErr: errors.New("RPC 请求失败: context deadline exceeded")}
	a2 := &App{Engine: eng2, Bots: []*Bot{{ID: 1, Name: "程序员"}}, ActiveID: 7}
	a2.Sessions = []*Session{{ID: 7, BotID: 1, Kind: SessionKindMain, Messages: []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("call-1", "前端分析")}},
	}}}
	a2.Draft = "当前完成情况"
	a2.Send()
	if a2.Draft != "" || len(eng2.sent) != 0 || len(a2.queuedTexts(a2.Sessions[0])) != 0 ||
		len(a2.Sessions[0].UserSent) != 1 ||
		!strings.Contains(a2.Sessions[0].UserSent[0].Route, "未确认送达") {
		t.Fatalf("不明失败应标 dead 气泡明示不重发: draft=%q sent=%v queue=%v sentRec=%+v",
			a2.Draft, eng2.sent, a2.queuedTexts(a2.Sessions[0]), a2.Sessions[0].UserSent)
	}
	found = false
	for _, n := range a2.Notices {
		if strings.Contains(n.Title, "未确认送达") && strings.Contains(n.Text, "队列条重试") {
			found = true
		}
	}
	if !found {
		t.Fatalf("不明失败应 toast 明示队列条重试: %+v", a2.Notices)
	}
}

// 检查器批6:steer 本地条目追加重编码 details 时,计划投影/
// 契约关联/起止时刻必须原样保留,不能被结构体缺字段丢掉。
func TestAppendCardTranscriptKeepsPlanSteps(t *testing.T) {
	a := &App{}
	card := &ToolCall{ID: "s1", Name: "subagent", Details: `{"subagent":{"childSessionId":"c1","agent":"explore","status":"running","briefRefs":["D1"],"startedAt":"2026-12-29T10:00:00Z","planSteps":[{"id":"s1","content":"盘点","status":"in_progress"}],"transcript":[]}}`}
	a.appendCardTranscript(card, "user", "【补充/纠正 · 已送达】\n重点看移动端")
	for _, want := range []string{
		`"planSteps"`, `"盘点"`, `"briefRefs"`, `"startedAt"`,
		"重点看移动端",
	} {
		if !strings.Contains(card.Details, want) {
			t.Fatalf("重编码后 details 应保留 %q: %s", want, card.Details)
		}
	}
}
