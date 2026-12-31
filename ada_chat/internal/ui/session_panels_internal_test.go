package ui

// 会话面板守卫(检查器移除批):header「任务」入口替代检查
// 器开关(活跃徽标),无检查器抽屉/四页签;子代理归任务
// 列表/弹窗,轮次详情/产出/能力归对话菜单单层弹窗;状态
// 条执行中/异常显示、空闲不占位、完成即清;弹窗实时刷新
// 定时链。任务/回顾仍是对话区浮卡。

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func panelFixture(t *testing.T) (*app.App, time.Time) {
	t.Helper()
	now := time.Now()
	running := func(id, child, desc string, steps, tools int, activity string) *app.ToolCall {
		return subCard(id, `{"agent":"explore","description":"`+desc+`"}`,
			`{"subagent":{"childSessionId":"`+child+`","agent":"explore","description":"`+desc+`",`+
				`"model":"m-fast","status":"running","steps":`+strconv.Itoa(steps)+
				`,"toolCalls":`+strconv.Itoa(tools)+`,"startedAt":"`+
				now.Add(-9*time.Minute).Format(time.RFC3339)+`",`+
				`"transcript":[{"kind":"assistant","text":"`+activity+`"}]}}`,
			app.ToolRunning)
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 pbgl 今年工作", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "分析 pbgl 今年工作", At: now.Add(-12 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-11 * time.Minute),
					ExecMode: app.ExecModeRobot,
					Tools: []*app.ToolCall{
						subCard("s0", `{"agent":"explore","description":"配套平台与文档"}`,
							`{"subagent":{"childSessionId":"c0","agent":"explore","description":"配套平台与文档",`+
								`"status":"ok","steps":2,"toolCalls":6,`+
								`"startedAt":"`+now.Add(-11*time.Minute).Format(time.RFC3339)+`",`+
								`"endedAt":"`+now.Add(-8*time.Minute).Format(time.RFC3339)+`",`+
								`"transcript":[{"kind":"assistant","text":"配套文档已齐。结论已回带主会话。"}]}}`,
							app.ToolDone),
					},
					Report: &app.ExecReport{Conclusion: "配套部分已完成"}},
				{ID: 3, Role: app.RoleUser, Text: "继续分析前后端", At: now.Add(-10 * time.Minute)},
				{ID: 4, Role: app.RoleAssistant, At: now.Add(-10 * time.Minute),
					Streaming: true, ExecMode: app.ExecModeRobot,
					Ack: "收到。已分发子代理并行分析，你可以继续发消息补充要求。",
					Tools: []*app.ToolCall{
						running("s1", "c1", "后端今年工作", 9, 23, "正在统计提交与模块改动"),
						running("s2", "c2", "前端今年工作", 7, 18, "正在核查移动端适配"),
						// 排队中:只有参数,没有 details。
						subCard("s3", `{"agent":"review","description":"汇总报告复核"}`, "", app.ToolRunning),
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	return a, now
}

// openTurnDetailPanel 经对话菜单打开轮次详情弹窗(相关
// 用例共用)。已开着直接返回。
func openTurnDetailPanel(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "选择轮次") {
		return
	}
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("打开对话菜单: %v", err)
	}
	tt.Frame()
	if err := tt.Click("轮次详情"); err != nil {
		t.Fatalf("点轮次详情菜单项: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// TestNoInspectorHeaderTaskEntry 守住检查器移除:header 无
// 检查器入口,有任务入口且点击进任务整页;对话菜单含轮次
// 详情/产出/能力三落点;三弹窗默认关不自动弹开。
func TestNoInspectorHeaderTaskEntry(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	head := u.chatHeaderRetained.snap()
	if head == nil || head.Tasks.Label != "任务" {
		t.Fatalf("header 应有任务入口: %+v", head)
	}
	if head.Tasks.Badge != "3" || head.Tasks.BadgeTone != 0 {
		t.Fatalf("活跃徽标应为 3/tone0: %+v", head.Tasks)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "检查器") {
		t.Fatalf("检查器入口应已移除: %v", tt.Texts())
	}
	if u.turnDetailUp || u.outputsUp || u.capsUp {
		t.Fatal("三弹窗默认应关")
	}
	// 对话菜单三落点齐全。
	if err := tt.Click("对话操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"轮次详情", "产出文件", "能力"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("对话菜单应含 %q: %v", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// header 任务入口进任务整页(子代理列表承接面)。
	if err := tt.Click("任务（3 个活跃）"); err != nil {
		t.Fatalf("点任务入口: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskPage {
		t.Fatal("任务入口应打开任务整页")
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"后端今年工作", "前端今年工作", "汇总报告复核"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("任务列表应含子代理 %q: %v", want, tt.Texts())
		}
	}
}

func TestTaskHeaderBadgeAndStatusBarIdle(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	mk := func(msgs ...*app.Message) (*UI, *app.Session) {
		sess := &app.Session{
			ID: 1, BotID: 1, Title: "会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
		}
		a := &app.App{
			Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
			ActiveID: 1, Sessions: []*app.Session{sess},
		}
		a.Prefs.Onboarded = true
		return New(a), sess
	}
	// 空闲无异常:状态条不占位,徽标为空。
	u, sess := mk(&app.Message{
		ID: 2, Role: app.RoleAssistant, Text: "已完成", At: now,
		ExecMode: app.ExecModeRobot,
		Report:   &app.ExecReport{Conclusion: "已完成"},
	})
	if bar := u.statusBarSnapshotOf(sess, now); bar != nil {
		t.Fatalf("空闲状态条应为 nil: %+v", bar)
	}
	if act := u.taskHeaderAction(sess); act.Badge != "" {
		t.Fatalf("无活跃无异常徽标应空: %+v", act)
	}
	// 最新轮失败:异常归状态条主报(任务徽标只报活跃),
	// 弹窗不自动弹开。
	u, sess = mk(&app.Message{
		ID: 2, Role: app.RoleAssistant, Text: "失败", At: now,
		ExecMode: app.ExecModeRobot, Failed: true,
	})
	act := u.taskHeaderAction(sess)
	if act.Label != "任务" || act.Badge != "" {
		t.Fatalf("任务入口徽标只报活跃子代理: %+v", act)
	}
	bar := u.statusBarSnapshotOf(sess, now)
	if bar == nil || bar.Running || bar.Tone < 2 ||
		!strings.Contains(bar.Text, "异常") {
		t.Fatalf("状态条应报最新轮异常: %+v", bar)
	}
	if u.turnDetailUp {
		t.Fatal("异常不应自动弹开轮次详情")
	}
	// 历史异常但最新轮正常:状态条不占位。
	u, sess = mk(
		&app.Message{ID: 2, Role: app.RoleAssistant, Text: "失败",
			At: now, ExecMode: app.ExecModeRobot, Failed: true},
		&app.Message{ID: 3, Role: app.RoleAssistant, Text: "已完成",
			At: now, ExecMode: app.ExecModeRobot,
			Report: &app.ExecReport{Conclusion: "已完成"}},
	)
	if bar := u.statusBarSnapshotOf(sess, now); bar != nil {
		t.Fatalf("最新轮正常状态条不应占位: %+v", bar)
	}
}

func TestTurnDetailAnomalyAndEsc(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
		Todo: &app.Todo{Title: "计划", Steps: []app.TodoStep{
			{Content: "一", Status: "completed"},
			{Content: "二", Status: "in_progress"},
		}},
		Messages: []*app.Message{
			{ID: 2, Role: app.RoleAssistant, Text: "完成", At: now,
				ExecMode: app.ExecModeRobot,
				Report:   &app.ExecReport{Conclusion: "完成"}},
			{ID: 3, Role: app.RoleAssistant, Text: "失败", At: now,
				ExecMode: app.ExecModeRobot, Failed: true},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	// 执行条口径(UI v2 批2):入口+子代理计数,无子代理时
	// 只剩入口名;任务计数归浮卡,不在此重复。
	label := robotStatusLabel(sess, sess.Messages[1])
	if label != "运行详情" {
		t.Fatalf("执行条口径应收敛为入口: %q", label)
	}
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("查看异常 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.turnDetailUp || u.bgTurn != 3 {
		t.Fatalf("异常行应直达异常轮详情: open=%v turn=%d",
			u.turnDetailUp, u.bgTurn)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "第 2 轮/共 2 轮") ||
		!strings.Contains(texts, "已中断") ||
		strings.Contains(texts, "返回运行") {
		t.Fatalf("一级详情应显异常轮且无返回运行: %q", texts)
	}
	// 步进器切历史轮次并切回恢复。
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 2 ||
		!strings.Contains(strings.Join(tt.Texts(), "\n"), "第 1 轮/共 2 轮") {
		t.Fatalf("步进器应切历史轮: turn=%d texts=%v", u.bgTurn, tt.Texts())
	}
	if err := tt.Click("下一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 3 {
		t.Fatalf("步进器应切回最新轮: turn=%d", u.bgTurn)
	}
	// Esc 关闭轮次详情弹窗(原生 Dialog)。
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.turnDetailUp {
		t.Fatal("Esc 应关闭轮次详情弹窗")
	}
}

func TestStatusBarClearsOnCompletion(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "你好", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
		Messages: []*app.Message{
			{ID: 2, Role: app.RoleUser, Text: "你是谁", At: now},
			{ID: 3, Role: app.RoleAssistant, At: now, Streaming: true,
				ExecMode: app.ExecModeRobot, Text: "我是研究员。"},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if bar := u.chatShellRetained.snap().StatusBar; bar == nil || !bar.Running {
		t.Fatalf("执行中应有状态条: %+v", bar)
	}
	if u.liveTickAt.IsZero() {
		t.Fatal("执行中应排全局 tick 兜底")
	}
	// 完成落账但不手动帧:定时帧到点应撤条并停链。
	sess.Messages[1].Streaming = false
	tt.Advance(2 * time.Second)
	tt.Frame()
	if bar := u.chatShellRetained.snap().StatusBar; bar != nil && bar.Running {
		t.Fatalf("完成后状态条不应残留执行中: %+v", bar)
	}
	// 完成后无实时面声明:再推进两拍排拍数不增(全局
	// tick 自然停,已排的一拍最多多跑一帧)。
	schedules := u.liveTickSchedules
	tt.Advance(2 * time.Second)
	tt.Frame()
	if u.liveTickSchedules != schedules {
		t.Fatalf("完成后不应再排 tick %d -> %d", schedules, u.liveTickSchedules)
	}
	if tt.HasText("停止本轮") {
		t.Fatalf("完成后不应有停止本轮: %v", tt.Texts())
	}
}

// 弹窗实时刷新:主轮已完成、异步子代理还在跑时轮次详情
// 弹窗排定时链拾取指标变化(不靠手动帧);任务浮卡计数随
// 快照更新;子代理全部结束停链。
func TestPanelLiveSubagentRefresh(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	sess := a.Sessions[0]
	sess.Messages[3].Streaming = false
	for _, call := range sess.Messages[3].Tools {
		call.LiveSubagent = true
	}
	sess.Todo = &app.Todo{Title: "分析计划", Steps: []app.TodoStep{
		{Content: "读取数据", Status: "in_progress"},
	}}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	openTurnDetailPanel(t, tt)
	if u.liveTickAt.IsZero() {
		t.Fatal("有活跃子代理时弹窗应排全局 tick")
	}
	// 进度落账但不手动帧:定时帧到点拾取,浮卡计数更新。
	sess.Todo.Steps[0].Status = "completed"
	sess.Todo.Steps = append(sess.Todo.Steps,
		app.TodoStep{Content: "生成图表", Status: "in_progress"})
	tt.Advance(2 * time.Second)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "1/2") {
		t.Fatalf("任务浮卡计数应随快照更新: %q", texts)
	}
	// 子代理全部结束:定时链停。
	for _, c := range sess.Messages[3].Tools {
		c.LiveSubagent = false
		c.State = app.ToolDone
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	schedules := u.liveTickSchedules
	tt.Advance(2 * time.Second)
	tt.Frame()
	if u.liveTickSchedules != schedules {
		t.Fatalf("无活跃子代理不应再排 tick %d -> %d", schedules, u.liveTickSchedules)
	}
}

func TestStatusBarShowsExpandedDirect(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	mk := func(tools []*app.ToolCall) (*UI, *app.Session) {
		sess := &app.Session{
			ID: 1, BotID: 1, Title: "会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{{
				ID: 2, Role: app.RoleAssistant, Streaming: true, At: now,
				ExecMode: app.ExecModeRobot, Tools: tools,
			}},
		}
		a := &app.App{
			Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
			ActiveID: 1, Sessions: []*app.Session{sess},
		}
		a.Prefs.Onboarded = true
		return New(a), sess
	}
	u, sess := mk([]*app.ToolCall{
		{ID: "d1", Name: app.DeclareShortTaskTool, State: app.ToolDone,
			Args: `{"reason":"改一行配置","remainingSteps":1}`},
		{ID: "w1", Name: "write_file", State: app.ToolRunning},
	})
	bar := u.statusBarSnapshotOf(sess, now)
	if bar == nil || !bar.Running ||
		!strings.Contains(bar.Text, "本轮已展开直做") ||
		!strings.Contains(bar.Text, "改一行配置") {
		t.Fatalf("状态条应明示展开直做与理由: %+v", bar)
	}
	u, sess = mk([]*app.ToolCall{
		{ID: "r1", Name: "read_file", State: app.ToolRunning},
	})
	bar = u.statusBarSnapshotOf(sess, now)
	if bar == nil || strings.Contains(bar.Text, "已展开直做") {
		t.Fatalf("未声明状态条不应带展开明示: %+v", bar)
	}
}
