package ui

// 检查器批1 守卫:头部只剩「对话|看板」分段+检查器开关
// (徽标汇总活跃/异常)+ ··· 菜单;检查器三页签恒定存在
// (空状态明示),默认关、记住页签,不自动弹开;状态条
// 执行中/异常显示、空闲不占位;窄窗底部 sheet 输入区可达。

import (
	"strings"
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
	for _, banned := range []string{
		"子代理 3/4", "任务 1/3", "工作台", "技能", "协作",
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
		"轮次详情", "打开轮次详情 ›", "打开任务浮层",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("运行页签应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "inspector-run-wide.png")

	// 产出页签:无工作台明示空状态,页签恒定。
	if err := tt.Click("检查器页签 产出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorTab != inspectorTabOutput ||
		!strings.Contains(strings.Join(tt.Texts(), "\n"),
			"本会话还没有任务工作台") {
		t.Fatalf("产出页签应明示空状态: tab=%d texts=%v",
			u.inspectorTab, tt.Texts())
	}
	// 能力页签:复用能力栏 body(工具/技能/插件分类在)。
	if err := tt.Click("检查器页签 能力"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"工具", "技能", "插件"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("能力页签应复用能力栏 %q: %v", want, tt.Texts())
		}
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

// openDetailViaInspector 经检查器运行页签打开轮次详情
// (旧头部「详情」入口已迁入,相关用例共用)。
func openDetailViaInspector(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"打开轮次详情") {
		if err := tt.Click("检查器"); err != nil {
			t.Fatalf("点检查器开关: %v", err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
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
