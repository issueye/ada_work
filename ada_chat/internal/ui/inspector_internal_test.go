package ui

// 检查器守卫(右侧抽屉批,抽屉三点批):头部只剩「对话|
// 看板」分段+检查器开关(徽标汇总活跃/异常)+ ··· 菜单,
// 任务/回顾改对话区浮卡;四页签运行/子代理/产出/能力
// 恒定存在(空状态明示),运行页签第一级即当前轮次详情
// (旧下钻/返回运行整删),默认关、记住页签,不自动弹开;
// 产出清单+工作台同页签、能力重组、旧浮层/停靠入口不
// 双路;状态条执行中/异常显示、空闲不占位;抽屉左缘
// 拖拽调宽 320-720 记住,宽窗入流贴右,窄窗覆盖+遮罩
// 同样可拖,旧浮卡缩放/胶囊不存在。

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
		if !strings.Contains(texts, want) {
			t.Fatalf("头部应显示 %q: %v", want, tt.Texts())
		}
	}
	// header 只剩分段/检查器/菜单:任务/回顾下拉与旧入口
	// 全部不在;任务/回顾改对话区浮卡(任务展开见步骤,
	// 回顾收缩见摘要条)。
	for _, banned := range []string{
		"子代理 3/4", "工作台", "技能", "协作", "任务下拉", "回顾下拉",
	} {
		if strings.Contains(texts, banned) {
			t.Fatalf("头部旧入口 %q 应已移除: %v", banned, tt.Texts())
		}
	}
	if _, ok := tt.Find("任务回顾浮卡"); !ok {
		t.Fatalf("应有任务/回顾浮卡: %v", tt.Texts())
	}
	// 浮卡默认收缩条(UI v2 批2):只见任务计数+回顾入口,
	// 步骤不展开。
	for _, want := range []string{"任务", "1/3", "回顾"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("浮卡收缩条应显示 %q: %v", want, tt.Texts())
		}
	}
	if strings.Contains(texts, "读取数据") {
		t.Fatalf("任务卡默认应收缩,步骤不应展开: %v", tt.Texts())
	}
	// 默认关:四页签不在画面,异常/活跃不自动弹开。
	if u.inspectorOpen {
		t.Fatal("检查器默认应关")
	}
	if tt.HasText("检查器页签 运行") {
		t.Fatalf("检查器关时不应渲染页签: %v", tt.Texts())
	}
	// 任务浮卡独立展开/收缩,不打开抽屉;展开见步骤,收缩
	// 只剩标题+计数,新内容不自动弹开(计数更新见实时用例)。
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatalf("展开任务卡: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "读取数据") {
		t.Fatalf("任务卡展开应见步骤: %v", tt.Texts())
	}
	if u.inspectorOpen {
		t.Fatal("浮卡展开不应打开检查器抽屉")
	}
	if err := tt.Click("收缩任务卡"); err != nil {
		t.Fatalf("收缩任务卡: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "读取数据") ||
		!strings.Contains(texts, "1/3") {
		t.Fatalf("任务卡收缩应只剩标题计数: %v", tt.Texts())
	}
	// 状态条主报:执行中一行(活动+已用时+停止),子代理
	// 计数不重复(归执行条入口/检查器徽标,UI v2 批2)。
	bar := u.chatShellRetained.snap().StatusBar
	if bar == nil || !bar.Running ||
		!strings.Contains(bar.Text, "执行中") ||
		!strings.Contains(bar.Text, "已用时") ||
		strings.Contains(bar.Text, "子代理") {
		t.Fatalf("状态条应主报执行中且不重复计数: %+v", bar)
	}
	if !tt.HasText("停止本轮") {
		t.Fatalf("状态条应有停止本轮: %v", tt.Texts())
	}

	// 打开检查器:宽窗抽屉入流贴右,运行页签第一级即
	// 当前轮次详情,计划/子代理不在运行页签。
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
	if !shell.InspectorOpen || shell.InspectorOverlay ||
		shell.InspectorDrawerW != inspectorDrawerWidth {
		t.Fatalf("宽窗应抽屉入流: %+v", shell)
	}
	if _, ok := tt.Find("检查器抽屉"); !ok {
		t.Fatalf("应有检查器抽屉: %v", tt.Texts())
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"运行", "子代理\n3", "产出\n0", "能力\n0", "执行中",
		"第 2 轮/共 2 轮",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("运行页签应显示 %q: %v", want, tt.Texts())
		}
	}
	// 计划步骤在浮卡不在运行页签重复:浮卡一份,故只查
	// 运行页签独有旧件与子代理列表不串入;旧下钻整删。
	for _, banned := range []string{"计划任务",
		"活跃 3（排队 1）· 共 4",
		"返回运行", "打开轮次详情"} {
		if strings.Contains(texts, banned) {
			t.Fatalf("运行页签不应有 %q(任务浮卡、子代理独立页签、旧下钻整删): %v",
				banned, tt.Texts())
		}
	}
	// 子代理单独页签:计数+列表。
	if err := tt.Click("检查器页签 子代理（3 个活跃子代理）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorTab != inspectorTabSub {
		t.Fatalf("应切到子代理页签: tab=%d", u.inspectorTab)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"活跃 3 · 排队 1 · 共 4", "后端今年工作", "活跃 3", "已结束 1"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("子代理页签应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "inspector-sub-wide.png")
	if err := tt.Click("检查器页签 运行"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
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
		"本轮 0", "本会话 0 个文件", "本会话还没有产出文件",
		"下一步：让研究员把结论落盘成文件，或建立任务工作台。",
		"任务工作台", "还没有任务工作台",
		"下一步：在对话里派发一个长任务，机器人会建立工作台记录计划与交付物。",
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

	// 窄窗:抽屉右侧覆盖+遮罩,浮卡隐藏不盖抽屉(UI v2
	// 批2),输入区在遮罩外可达。
	tt.Resize(700, 900)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shell = u.chatShellRetained.snap()
	if !shell.InspectorOpen || !shell.InspectorOverlay ||
		shell.InspectorDrawerW <= 0 || shell.InspectorDrawerW >= 700 {
		t.Fatalf("窄窗应抽屉覆盖: %+v", shell)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"运行", "子代理\n3", "产出\n0", "能力\n0",
		"发消息"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗应有 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("任务回顾浮卡"); ok {
		t.Fatalf("覆盖抽屉打开时浮卡应隐藏: %v", tt.Texts())
	}
	shotInternal(t, tt, "inspector-drawer-narrow.png")
	// 点遮罩关闭抽屉。
	if err := tt.Click("关闭检查器遮罩"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("点遮罩应关闭抽屉")
	}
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

// openDetailViaInspector 打开检查器运行页签:第一级即当前
// 轮次详情(旧下钻整删,相关用例共用)。已在运行页签时
// 直接返回。
func openDetailViaInspector(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "检查器抽屉") &&
		strings.Contains(texts, "选择轮次") {
		return
	}
	if !strings.Contains(texts, "检查器页签") {
		if err := tt.Click("检查器"); err != nil {
			// 徽标态标签带计数后缀,退按可见文字点。
			if err2 := tt.Click("检查器（1 项异常）"); err2 != nil {
				t.Fatalf("点检查器开关: %v / %v", err, err2)
			}
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click("检查器页签 运行"); err != nil {
		// 异常徽标态标签带后缀,退按带后缀名点。
		if err2 := tt.Click("检查器页签 运行（有异常）"); err2 != nil {
			t.Fatalf("点运行页签: %v / %v", err, err2)
		}
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// TestInspectorDetailAnomalyAndEsc 守卫一级详情:状态条
// 异常行直达异常轮详情(无详情弹窗/下钻层),Esc 直接收
// 检查器;状态行口径只报后台规模不重复活动/已用时。
func TestInspectorDetailAnomalyAndEsc(t *testing.T) {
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
	if !u.inspectorOpen || u.bgTurn != 3 {
		t.Fatalf("异常行应直达异常轮详情: open=%v turn=%d",
			u.inspectorOpen, u.bgTurn)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "研究员 · 第 2 轮") ||
		!strings.Contains(texts, "已中断") ||
		strings.Contains(texts, "返回运行") {
		t.Fatalf("一级详情应显异常轮且无返回运行: %q", texts)
	}
	// 步进器切历史轮次:抽屉头上下文与步进器同步,切回恢复。
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 2 ||
		!strings.Contains(strings.Join(tt.Texts(), "\n"), "研究员 · 第 1 轮") {
		t.Fatalf("步进器应切历史轮: turn=%d texts=%v", u.bgTurn, tt.Texts())
	}
	if err := tt.Click("下一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 3 {
		t.Fatalf("步进器应切回最新轮: turn=%d", u.bgTurn)
	}
	// Esc 直接关闭抽屉(无下钻层要先退)。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("Esc 应关闭检查器抽屉")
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
// 任务浮卡计划随快照更新计数;指标变化后页签与子代理
// 行按钮一次点击生效。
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
	if err := tt.Click("检查器页签 子代理（3 个活跃子代理）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 批6:步数/工具在展开区,先展开第一行再看指标实时刷新。
	if err := tt.Click("展开子代理「后端今年工作」"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "9 步 · 23 工具") {
		t.Fatalf("初始应显示子任务指标: %q", texts)
	}
	// 进度落账但不手动帧:定时帧到点拾取新步数。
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
	// 任务浮卡默认收缩条计数随快照更新不冻结;展开见新步骤。
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "1/2") {
		t.Fatalf("任务浮卡计数应随快照更新: %q", texts)
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(
		texts, "生成图表") {
		t.Fatalf("任务浮卡展开应见新步骤: %q", texts)
	}
	// 指标刚变化后按钮一次点击生效(不被整行重建吞)。
	if err := tt.Click("检查器页签 产出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorTab != inspectorTabOutput {
		t.Fatalf("页签一次点击应生效 tab=%d", u.inspectorTab)
	}
	if err := tt.Click("检查器页签 子代理（3 个活跃子代理）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("详情 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("子代理行详情一次点击应开任务弹窗")
	}
	// 子代理全部结束:定时链停。
	for _, c := range sess.Messages[3].Tools {
		c.LiveSubagent = false
		c.State = app.ToolDone
	}
	if err := tt.Click("关闭任务详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !u.inspectorTickAt.IsZero() {
		t.Fatalf("无活跃子代理应停定时链 tick=%v", u.inspectorTickAt)
	}
}

// 右侧抽屉收起/关闭/重开+左缘拖拽调宽:收起与 ✕ 都关闭
// 抽屉(无胶囊/缩放残留),拖拽带调宽钳制 320-720 并落
// Prefs 记住,重开记住页签;窄窗覆盖+遮罩点关。
func TestInspectorDrawerCollapseClose(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	if err := tt.Click("检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !u.inspectorOpen {
		t.Fatal("点检查器应打开抽屉")
	}
	if _, ok := tt.Find("检查器抽屉"); !ok {
		t.Fatalf("应有检查器抽屉: %v", tt.Texts())
	}
	for _, banned := range []string{"缩放检查器",
		"展开检查器"} {
		if _, ok := tt.Find(banned); ok {
			t.Fatalf("旧浮卡件 %q 应已整删", banned)
		}
	}
	// 左缘拖拽带:向左拖 100 宽 400->500 并落 Prefs;
	// 向右拖过头钳制 320,向左拖过头钳制 720。
	handle, ok := tt.Find("调整检查器宽度（当前 400，方向键调整，Shift 加速）")
	if !ok {
		t.Fatalf("应有抽屉拖拽带: %v", tt.Texts())
	}
	cx, cy := handle.X+handle.W/2, handle.Y+handle.H/2
	tt.Drag(ui.Point{X: cx, Y: cy}, ui.Point{X: cx - 100, Y: cy})
	tt.Frame()
	if u.inspectorDrawerW != 500 ||
		a.Prefs.InspectorDrawerWidth != 500 ||
		u.chatShellRetained.snap().InspectorDrawerW != 500 {
		t.Fatalf("拖拽调宽应 500 并记住: w=%v pref=%d shell=%v",
			u.inspectorDrawerW, a.Prefs.InspectorDrawerWidth,
			u.chatShellRetained.snap().InspectorDrawerW)
	}
	handle, _ = tt.Find("调整检查器宽度（当前 500，方向键调整，Shift 加速）")
	cx, cy = handle.X+handle.W/2, handle.Y+handle.H/2
	tt.Drag(ui.Point{X: cx, Y: cy}, ui.Point{X: cx + 600, Y: cy})
	tt.Frame()
	if u.inspectorDrawerW != inspectorDrawerMin {
		t.Fatalf("拖拽应钳制下限 320: %v", u.inspectorDrawerW)
	}
	handle, _ = tt.Find("调整检查器宽度（当前 320，方向键调整，Shift 加速）")
	cx, cy = handle.X+handle.W/2, handle.Y+handle.H/2
	tt.Drag(ui.Point{X: cx, Y: cy}, ui.Point{X: cx - 900, Y: cy})
	tt.Frame()
	if u.inspectorDrawerW != inspectorDrawerMax ||
		a.Prefs.InspectorDrawerWidth != 720 {
		t.Fatalf("拖拽应钳制上限 720 并记住: w=%v pref=%d",
			u.inspectorDrawerW, a.Prefs.InspectorDrawerWidth)
	}
	// 恢复默认宽再走收起/重开。
	u.inspectorDrawerW = inspectorDrawerWidth
	tt.Frame()
	// 收起关闭抽屉,不留胶囊。
	if err := tt.Click("» 收起"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("收起应关闭抽屉")
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"),
		"检查器页签 运行") {
		t.Fatalf("收起后抽屉内容不应在: %v", tt.Texts())
	}
	// 重开切产出页签,✕ 关闭再重开记住页签。
	if err := tt.Click("检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("检查器页签 产出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("✕ 应关闭抽屉")
	}
	if err := tt.Click("检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.inspectorOpen || u.inspectorTab != inspectorTabOutput {
		t.Fatalf("重开应记住页签: open=%v tab=%d",
			u.inspectorOpen, u.inspectorTab)
	}
	shotInternal(t, tt, "inspector-drawer-wide.png")
	// 窄窗覆盖+遮罩,点遮罩关闭。
	tt.Resize(700, 900)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shell := u.chatShellRetained.snap()
	if !shell.InspectorOverlay || !u.inspectorOpen {
		t.Fatalf("窄窗应覆盖抽屉: %+v open=%v", shell, u.inspectorOpen)
	}
	if err := tt.Click("关闭检查器遮罩"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.inspectorOpen {
		t.Fatal("点遮罩应关闭抽屉")
	}
}

// 抽屉设计稿截图:宽窗浮卡收缩条右上+抽屉入流一级详情+
// 左缘点阵手柄,窄窗抽屉覆盖一级详情且浮卡隐藏不盖抽屉;
// header 只剩分段/检查器/菜单。
func TestInspectorDrawer2Shots(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	sess := a.Sessions[0]
	sess.Todo = &app.Todo{Title: "界面优化", Steps: []app.TodoStep{
		{Content: "界面采用传统 layout 布局重排", Status: "completed"},
		{Content: "生成 PPT 并回读校验页数/版型", Status: "completed"},
	}}
	sess.Messages[1].Review = &app.ReviewInfo{
		Action: "remember", Written: 2, SkillsWritten: 1,
	}
	sess.Messages[3].Brief = &app.TaskBrief{
		Goal: "界面采用传统 layout，header menu body footer",
		Deliverables: []app.BriefItem{
			{ID: "D1", Text: "完成目标对应的改动并落盘"}},
		Acceptance: []app.BriefItem{
			{ID: "A1", Text: "改动覆盖目标且不超出边界"}},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	if err := tt.Click("检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"任务", "2/2", "回顾",
		"执行中", "第 2 轮/共 2 轮",
		"任务契约", "先回复"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("宽窗设计稿应有 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "inspector-drawer2-wide.png")
	tt.Resize(700, 900)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if shell := u.chatShellRetained.snap(); !shell.InspectorOverlay {
		t.Fatalf("窄窗应覆盖抽屉: %+v", shell)
	}
	if _, ok := tt.Find("任务回顾浮卡"); ok {
		t.Fatalf("窄窗覆盖抽屉打开时浮卡应隐藏: %v", tt.Texts())
	}
	shotInternal(t, tt, "inspector-drawer2-narrow.png")
}

// 检查器深化批5守卫(inspector2):页签等宽分段+计数徽标、
// 运行页状态行/警告条/结论展开完整回复/核对与风险/契约
// 与改动/用量/过程折叠,320 窄档步进器下行不挤叠、560
// 宽档过程默认展开三段,浮卡收缩条右对齐自适应宽,深色
// 四页签同口径。截图经 ADA_CHAT_SHOT_DIR 落盘。
func TestInspector2RunPageTabsFloat(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	ws := t.TempDir()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "总结昨日", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Title: "修复三页空页", Steps: []app.TodoStep{
				{Content: "定位空页原因", Status: "completed"},
				{Content: "新增内容页", Status: "completed"},
				{Content: "重跑流水线", Status: "completed"},
			}},
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "总结昨日", At: now},
				{ID: 2, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot, Elapsed: 39 * time.Second,
					Ack: "先确认昨日是哪天，今天是 2026-12-28，因此昨日是 2026-12-27。",
					Text: "先确认昨日是哪天，今天是 2026-12-28，因此昨日是 2026-12-27。\n\n" +
						"昨日没有任何可查的记录。\n\n逐项核对：工作台无文件修改，仓库无提交，任务收件箱为空。",
					Brief: &app.TaskBrief{
						Goal: "总结昨日",
						Deliverables: []app.BriefItem{
							{ID: "D1", Text: "直接答复"}},
						Acceptance: []app.BriefItem{
							{ID: "A1", Text: "答复覆盖问题要点"}},
					},
					Tools: []*app.ToolCall{
						{ID: "t1", Name: "run_shell", State: app.ToolDone},
						{ID: "t2", Name: "read_file", State: app.ToolDone},
					},
					Usage: &app.Usage{Model: "deepseek-flash-1214",
						InputTokens: 1800000, OutputTokens: 2300,
						CacheRead: 1188000},
					Report: &app.ExecReport{
						Conclusion: "昨日没有任何可查的记录。",
						Checks: []app.BriefCheck{
							{ID: "D1", Text: "直接答复", Done: true, State: "done"},
							{ID: "A1", Text: "答复覆盖问题要点", State: "unverified"},
						},
						Changes:     []string{"summary.md"},
						ShellWrites: true,
						Cost:        "输入 1800000 输出 2300 缓存命中 66% · 未配模型单价",
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.inspectorDrawerW = 320
	tt := hostui.NewTester(u.Root(), 1600, 900)
	tt.Frame()
	// 浮卡收缩条:自适应宽右对齐(不占满 360 列),任务计数
	// +回顾入口,默认不展开步骤。
	strip, ok := tt.Find("展开任务卡")
	if !ok {
		t.Fatalf("应有任务浮卡收缩条: %v", tt.Texts())
	}
	if strip.W > 220 {
		t.Fatalf("收缩条应自适应宽而非满列: %+v", strip)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "3/3") ||
		strings.Contains(texts, "定位空页原因") {
		t.Fatalf("浮卡默认收缩只见计数: %q", texts)
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	card, ok := tt.Find("收缩任务卡")
	if !ok || card.W < 320 {
		t.Fatalf("展开卡应占满列宽约 360: %+v ok=%v", card, ok)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "定位空页原因") ||
		!strings.Contains(texts, "修复三页空页 · 3/3") {
		t.Fatalf("展开卡应见勾选清单与标题计数: %q", texts)
	}
	shotInternal(t, tt, "inspector2-float-open.png")
	if err := tt.Click("收缩任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 页签等宽+计数徽标(含 0)。
	var tabW float32
	for _, name := range []string{
		"检查器页签 运行（有异常）", "检查器页签 子代理",
		"检查器页签 产出", "检查器页签 能力",
	} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("应有页签 %q: %v", name, tt.Texts())
		}
		if tabW == 0 {
			tabW = r.W
		} else if r.W < tabW-2 || r.W > tabW+2 {
			t.Fatalf("页签应等宽: %q w=%v 首枚 w=%v", name, r.W, tabW)
		}
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"研究员 · 第 1 轮", "子代理\n0", "产出\n1", "能力\n0",
		"已完成", "39 秒 · 工具 2 · 产出 1 个文件",
		"契约核对 1/2 已核对 · 1 项未核对；",
		"结论", "昨日没有任何可查的记录。", "展开完整回复",
		"核对与风险", "契约核对", "验证", "风险",
		"契约与改动", "任务契约", "总结昨日 · D1 直接答复",
		"改动", "用量", "deepseek-flash-1214",
		"输入 1.8M", "输出 2.3k", "缓存命中 66%",
		"未配模型单价，不估费用",
		"过程", "先回复", "先确认昨日是哪天",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("320 运行页应显示 %q: %q", want, texts)
		}
	}
	// 320 过程默认折叠:全量时间线不在,展开见三段+时间线。
	if strings.Contains(texts, "全量过程") {
		t.Fatalf("320 过程应默认折叠: %q", texts)
	}
	shotInternal(t, tt, "inspector2-run-320.png")
	if err := tt.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全量过程", "工具 2 个"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("过程展开应显示 %q: %q", want, texts)
		}
	}
	if err := tt.Click("收起过程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 结论展开完整回复(检查器入口与对话区区分)。
	if err := tt.Click("检查器展开完整回复"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(
		texts, "逐项核对：工作台无文件修改") {
		t.Fatalf("展开完整回复应见全文: %q", texts)
	}
	// 560 宽档:过程默认展开三段(用户未切换的新轮次口径
	// 由快照折算守卫),信息展开不挤叠。
	u2 := New(a)
	u2.inspectorDrawerW = 560
	tt2 := hostui.NewTester(u2.Root(), 1600, 900)
	tt2.Frame()
	openDetailViaInspector(t, tt2)
	tt2.Advance(300 * time.Millisecond)
	tt2.Frame()
	if snap := u2.bgExecRetained.snap(); snap == nil ||
		snap.DrawerW != 560 || !snap.ProcessOpen {
		t.Fatalf("560 过程应默认展开: %+v", snap)
	}
	texts = strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"全量过程", "工具 2 个",
		"39 秒 · 工具 2 · 产出 1 个文件"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("560 运行页应显示 %q: %q", want, texts)
		}
	}
	shotInternal(t, tt2, "inspector2-run-560.png")
	// 深色四页签同口径:逐页签打开不丢内容。
	a.Prefs.Theme = "dark"
	u3 := New(a)
	u3.inspectorDrawerW = 400
	tt3 := hostui.NewTester(u3.Root(), 1600, 900)
	tt3.Frame()
	openDetailViaInspector(t, tt3)
	tt3.Advance(300 * time.Millisecond)
	tt3.Frame()
	shotInternal(t, tt3, "inspector2-run-dark.png")
	for _, tab := range []string{
		"检查器页签 子代理", "检查器页签 产出", "检查器页签 能力",
	} {
		if err := tt3.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt3.Advance(200 * time.Millisecond)
		tt3.Frame()
		if len(tt3.Texts()) == 0 {
			t.Fatalf("深色页签 %q 不应空白", tab)
		}
		shotInternal(t, tt3, "inspector2-"+tab+".png")
	}
}

// 展开状态界面可见(C):机器人主轮声明短任务展开后,状态条
// 明示「本轮已展开直做」与声明理由;未声明不带。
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
