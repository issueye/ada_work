package ui

// 检查器守卫(批1 壳+批2 内容迁入):头部只剩「对话|看板」
// 分段+检查器开关(徽标汇总活跃/异常)+ ··· 菜单;三页签
// 恒定存在(空状态明示),默认关、记住页签,不自动弹开;
// 产出清单+工作台同页签、能力重组(技能/工具/插件+记忆块
// 入口,旧页头不存在)、旧浮层/停靠入口不双路;状态条执行
// 中/异常显示、空闲不占位;窄窗底部 sheet 输入区可达。

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestInspectorHeaderAndTabs(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	a.Sessions[0].Todo = &app.Todo{Title: "分析计划", Steps: []app.TodoStep{
		{Content: "读取数据", Status: "completed"},
		{Content: "生成图表", Status: "in_progress"},
		{Content: "回读校验", Status: "pending"},
	}}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 头部收敛:分段+检查器+菜单,旧入口全部不在头部。
	head := u.chatHeaderRetained.snap()
	if head == nil || !head.ShowBoard {
		t.Fatalf("头部应有对话|看板分段: %+v", head)
	}
	if head.Inspector.Label != "检查器" {
		t.Fatalf("头部检查器开关不对: %+v", head.Inspector)
	}
	// 活跃子代理 3 占徽标(靛蓝 tone 0),口径进 tooltip。
	if head.Inspector.Badge != "3" || head.Inspector.BadgeTone != 0 {
		t.Fatalf("活跃徽标应为 3/tone0: %+v", head.Inspector)
	}
	if !strings.Contains(head.Inspector.Tip, "活跃子代理 3") {
		t.Fatalf("徽标口径应明示: %q", head.Inspector.Tip)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"对话", "看板", "检查器"} {
		if !tt.HasText(want) {
			t.Fatalf("头部应显示 %q: %v", want, tt.Texts())
		}
	}
	// 「任务 1/3」是对话内状态行一行口径(批3),不在头部;
	// 头部旧入口只查其余项。
	for _, banned := range []string{
		"子代理 3/4", "工作台", "技能", "协作",
	} {
		if strings.Contains(texts, banned) {
			t.Fatalf("头部旧入口 %q 应已移除: %v", banned, tt.Texts())
		}
	}
	// 默认关:三页签不在画面,异常/活跃不自动弹开。
	if u.inspectorOpen {
		t.Fatal("检查器默认应关")
	}
	if tt.HasText("检查器页签 运行") || strings.Contains(texts, "计划任务") {
		t.Fatalf("检查器关时不应渲染页签内容: %v", tt.Texts())
	}
	// 状态条:执行中一行(活动+已用时+停止)。
	bar := u.chatShellRetained.snap().StatusBar
	if bar == nil || !bar.Running ||
		!strings.Contains(bar.Text, "执行中") ||
		!strings.Contains(bar.Text, "已用时") ||
		!strings.Contains(bar.Text, "子代理 3 活跃") {
		t.Fatalf("状态条应报执行中: %+v", bar)
	}
	if !tt.HasText("停止本轮") {
		t.Fatalf("状态条应有停止本轮: %v", tt.Texts())
	}

	// 打开检查器:宽窗停靠列,运行页签装计划+子代理+详情入口。
	if err := tt.Click("检查器（3 个活跃）"); err != nil {
		t.Fatalf("点检查器开关: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !u.inspectorOpen || u.inspectorTab != inspectorTabRun {
		t.Fatalf("应打开运行页签: open=%v tab=%d",
			u.inspectorOpen, u.inspectorTab)
	}
	shell := u.chatShellRetained.snap()
	if !shell.InspectorDocked || shell.InspectorSheet {
		t.Fatalf("宽窗应停靠列: docked=%v sheet=%v",
			shell.InspectorDocked, shell.InspectorSheet)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"运行 3", "产出", "能力", "当前轮次", "计划任务", "1/3",
		"读取数据", "生成图表", "进行中", "回读校验", "待处理",
		"子代理", "活跃 3（排队 1）· 共 4", "后端今年工作",
		"轮次详情", "打开轮次详情 ›",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("运行页签应显示 %q: %v", want, tt.Texts())
		}
	}
	// 旧任务浮层开关已整删(插件槽直接在计划段,不双路)。
	if strings.Contains(texts, "打开任务浮层") ||
		strings.Contains(texts, "关闭任务浮层") {
		t.Fatalf("旧任务浮层开关应已删除: %v", tt.Texts())
	}
	shotInternal(t, tt, "inspector-run-wide.png")

	// 产出页签:产出清单与工作台两段同页签,无产出/无工作
	// 台各自明示空状态,页签恒定。
	if err := tt.Click("检查器页签 产出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if u.inspectorTab != inspectorTabOutput {
		t.Fatalf("应切到产出页签: tab=%d", u.inspectorTab)
	}
	for _, want := range []string{
		"产出文件", "本会话还没有产出文件",
		"任务工作台", "本会话还没有任务工作台",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("产出页签应明示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "inspector-output-empty.png")
	// 能力页签:技能/工具/插件重组+记忆块入口+刷新/自检,
	// 旧能力栏页头(收起能力栏)不存在。
	if err := tt.Click("检查器页签 能力"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"技能", "工具", "插件", "记忆块 ›",
		"重新扫描技能", "技能自检",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("能力页签应有 %q: %v", want, tt.Texts())
		}
	}
	if strings.Contains(texts, "收起能力栏") {
		t.Fatalf("旧能力栏页头应已删除: %v", tt.Texts())
	}
	shotInternal(t, tt, "inspector-caps-wide.png")

	// 关闭再打开:记住页签(能力)。
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("关闭检查器应收起")
	}
	if err := tt.Click("检查器（3 个活跃）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.inspectorOpen || u.inspectorTab != inspectorTabCaps {
		t.Fatalf("重开应记住能力页签: open=%v tab=%d",
			u.inspectorOpen, u.inspectorTab)
	}

	// 窄窗:底部 sheet 同三页签,输入区在 sheet 之下可达。
	tt.Resize(700, 900)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shell = u.chatShellRetained.snap()
	if !shell.InspectorSheet || shell.InspectorDocked {
		t.Fatalf("窄窗应底部 sheet: docked=%v sheet=%v",
			shell.InspectorDocked, shell.InspectorSheet)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"运行 3", "产出", "能力"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗 sheet 应有页签 %q: %v", want, tt.Texts())
		}
	}
	if !strings.Contains(texts, "发消息") {
		t.Fatalf("窄窗 sheet 下输入区应可达: %v", tt.Texts())
	}
	shotInternal(t, tt, "inspector-sheet-narrow.png")
}

func TestInspectorBadgeAnomalyAndStatusBarIdle(t *testing.T) {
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
	if act := u.inspectorHeaderAction(sess, now); act.Badge != "" {
		t.Fatalf("无活跃无异常徽标应空: %+v", act)
	}
	// 最新轮失败:异常徽标优先(红),状态条报异常可查看,
	// 检查器不自动弹开。
	u, sess = mk(&app.Message{
		ID: 2, Role: app.RoleAssistant, Text: "失败", At: now,
		ExecMode: app.ExecModeRobot, Failed: true,
	})
	act := u.inspectorHeaderAction(sess, now)
	if act.Badge != "1" || act.BadgeTone < 2 {
		t.Fatalf("异常徽标应为 1/红: %+v", act)
	}
	if !strings.Contains(act.Tip, "异常 1") {
		t.Fatalf("异常口径应明示: %q", act.Tip)
	}
	bar := u.statusBarSnapshotOf(sess, now)
	if bar == nil || bar.Running || bar.Tone < 2 ||
		!strings.Contains(bar.Text, "异常") {
		t.Fatalf("状态条应报最新轮异常: %+v", bar)
	}
	if u.inspectorOpen {
		t.Fatal("异常只亮徽标,不应自动弹开检查器")
	}
	// 历史异常但最新轮正常:徽标汇总仍在,状态条不占位。
	u, sess = mk(
		&app.Message{ID: 2, Role: app.RoleAssistant, Text: "失败",
			At: now, ExecMode: app.ExecModeRobot, Failed: true},
		&app.Message{ID: 3, Role: app.RoleAssistant, Text: "已完成",
			At: now, ExecMode: app.ExecModeRobot,
			Report: &app.ExecReport{Conclusion: "已完成"}},
	)
	if act := u.inspectorHeaderAction(sess, now); act.Badge != "1" {
		t.Fatalf("历史异常徽标应汇总: %+v", act)
	}
	if bar := u.statusBarSnapshotOf(sess, now); bar != nil {
		t.Fatalf("最新轮正常状态条不应占位: %+v", bar)
	}
}

// openDetailViaInspector 经检查器运行页签进入轮次详情
// 下钻(批3,旧详情弹窗已退役;相关用例共用)。已在下钻
// 时直接返回。
func openDetailViaInspector(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	// 需要 UI 状态判断是否已下钻:调用方画面含返回运行即已在。
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "‹ 返回运行") {
		return
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"打开轮次详情") {
		if !strings.Contains(strings.Join(tt.Texts(), "\n"),
			"检查器页签") {
			if err := tt.Click("检查器"); err != nil {
				t.Fatalf("点检查器开关: %v", err)
			}
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
		}
		if err := tt.Click("检查器页签 运行"); err != nil {
			t.Fatalf("点运行页签: %v", err)
		}
		tt.Frame()
	}
	if err := tt.Click("打开轮次详情 ›"); err != nil {
		t.Fatalf("点打开轮次详情: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// TestInspectorDetailDrillAnomalyAndEsc 守卫批3下钻:状态条
// 异常行直达异常轮下钻(无详情弹窗),Esc 先退回运行列表
// 再收检查器;状态行口径只报后台规模不重复活动/已用时。
func TestInspectorDetailDrillAnomalyAndEsc(t *testing.T) {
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
	// 状态行口径:后台规模一行,无已用时/工具数/当前活动。
	label := robotStatusLabel(sess, sess.Messages[1])
	if label != "后台运行中 · 任务 1/2" {
		t.Fatalf("状态行口径应收敛: %q", label)
	}
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("查看异常 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.inspectorOpen || !u.detailDrill || u.bgTurn != 3 {
		t.Fatalf("异常行应直达异常轮下钻: open=%v drill=%v turn=%d",
			u.inspectorOpen, u.detailDrill, u.bgTurn)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "轮次详情") ||
		!strings.Contains(texts, "已中断") {
		t.Fatalf("下钻应显异常轮: %q", texts)
	}
	// Esc 先退下钻回运行列表,检查器仍开;再 Esc 收检查器。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if u.detailDrill || !u.inspectorOpen {
		t.Fatalf("Esc 应先退下钻: drill=%v open=%v", u.detailDrill, u.inspectorOpen)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("再 Esc 应收检查器")
	}
}

// 状态条完成即消失:执行中排定时兜底链,完成事件无宿主帧
// 时定时帧拾取完成态撤条,不残留「执行中·不到1秒」。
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
	if u.statusTickAt.IsZero() {
		t.Fatal("执行中应排状态条定时兜底链")
	}
	// 完成落账但不手动帧:定时帧到点应撤条并停链。
	sess.Messages[1].Streaming = false
	tt.Advance(2 * time.Second)
	tt.Frame()
	if bar := u.chatShellRetained.snap().StatusBar; bar != nil && bar.Running {
		t.Fatalf("完成后状态条不应残留执行中: %+v", bar)
	}
	if !u.statusTickAt.IsZero() {
		t.Fatalf("完成后应停定时链 tick=%v", u.statusTickAt)
	}
	if tt.HasText("停止本轮") {
		t.Fatalf("完成后不应有停止本轮: %v", tt.Texts())
	}
}

// 检查器实时刷新+按钮不被重建吞:主轮已完成、异步子代理
// 还在跑时检查器排定时链拾取步数变化(不靠手动帧/切页签);
// 计划段随快照更新(DynamicOn key 必须跟踪信号,Peek 会
// 整段冻结);指标变化后页签与子代理行按钮一次点击生效。
func TestInspectorLiveSubagentRefreshAndClicks(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	sess := a.Sessions[0]
	// 主轮完成,子代理转异步继续跑。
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
	if err := tt.Click("检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.inspectorTickAt.IsZero() {
		t.Fatal("有活跃子代理时检查器应排实时刷新定时链")
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "9 步 · 23 工具") ||
		!strings.Contains(texts, "读取数据") {
		t.Fatalf("初始应显示子任务指标与计划: %q", texts)
	}
	// 进度落账但不手动帧:定时帧到点拾取新步数与计划状态。
	call := sess.Messages[3].Tools[0]
	call.Details = strings.Replace(call.Details,
		`"steps":9`, `"steps":20`, 1)
	call.Details = strings.Replace(call.Details,
		`"toolCalls":23`, `"toolCalls":39`, 1)
	sess.Todo.Steps[0].Status = "completed"
	sess.Todo.Steps = append(sess.Todo.Steps,
		app.TodoStep{Content: "生成图表", Status: "in_progress"})
	tt.Advance(2 * time.Second)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "20 步 · 39 工具") {
		t.Fatalf("子任务步数/工具应实时刷新: %q", texts)
	}
	if !strings.Contains(texts, "生成图表") {
		t.Fatalf("计划段应随快照更新不冻结: %q", texts)
	}
	// 指标刚变化后按钮一次点击生效(不被整行重建吞)。
	if err := tt.Click("检查器页签 产出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorTab != inspectorTabOutput {
		t.Fatalf("页签一次点击应生效 tab=%d", u.inspectorTab)
	}
	if err := tt.Click("检查器页签 运行"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("详情 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.subagentUp {
		t.Fatal("子代理行详情一次点击应开抽屉")
	}
	// 子代理全部结束:定时链停。
	for _, c := range sess.Messages[3].Tools {
		c.LiveSubagent = false
		c.State = app.ToolDone
	}
	if err := tt.Click("关闭子会话抽屉"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !u.inspectorTickAt.IsZero() {
		t.Fatalf("无活跃子代理应停定时链 tick=%v", u.inspectorTickAt)
	}
}
