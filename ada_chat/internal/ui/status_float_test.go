package ui_test

// 「回顾」由内置桌面插件渲染在 overlay 插件槽:抽屉三点
// 批起卡是对话区右上(窄窗左上)浮窗可收缩卡片,收缩条
// 摘要即可看出最近结果,展开看是否启用与理由;抽屉内没有。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func reviewPanelApp(t *testing.T, caps *app.Capabilities, review *app.ReviewInfo) (*app.App, *plugins.Host, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), Caps: caps}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now(), Review: review,
	}}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	return a, h, tt
}

// waitHasText 等一个作为更长文本节点一部分的字串出现(waitText 找的是整段文本)。
func waitHasText(t *testing.T, tt *hostui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		if tt.HasText(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待文本片段 %q 超时", want)
}

func TestReviewPanelShowsEnabledAndLatestResult(t *testing.T) {
	a, h, tt := reviewPanelApp(t,
		&app.Capabilities{Plugins: []string{"fs-local", "retrospect"}},
		&app.ReviewInfo{Action: "remember", Written: 2, SkillsWritten: 1,
			Reason: "有可复用步骤", Kinds: []string{"反思"}})
	// 收缩条(UI v2 批2):只作入口不带摘要(消息下回顾行
	// 已报),详情不常驻。
	settleOverlay(tt)
	waitText(t, tt, "回顾")
	if n := countText(tt, "记住 2 条 · 生成 1 个技能 · 反思"); n != 0 {
		t.Fatalf("收缩条不应重复回顾摘要: %v", tt.Texts())
	}
	if tt.HasText("最近一次回顾：记住 2 条 · 生成 1 个技能 · 反思") {
		t.Fatalf("回顾卡收缩时不应显示详情: %v", tt.Texts())
	}
	shot(t, tt, "review-panel-collapsed.png")
	if err := tt.Click("展开回顾卡"); err != nil {
		t.Fatalf("展开回顾卡失败: %v", err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "最近一次回顾：记住 2 条 · 生成 1 个技能 · 反思")
	if !tt.HasText("有可复用步骤") {
		t.Fatal("展开后应显示最近一次回顾的理由")
	}

	// 回顾结果在回合结束后才回来:修改结果后 Publish 应广播 review,
	// 浮卡不刷新整页也能变成新数字。
	a.Sessions[0].Messages[0].Review.Written = 4
	h.Publish(a)
	waitText(t, tt, "记住 4 条 · 生成 1 个技能 · 反思")
	shot(t, tt, "review-panel-open.png")

	// 收缩后新内容不自动弹开,收缩条也不重复新摘要。
	if err := tt.Click("收缩回顾卡"); err != nil {
		t.Fatalf("收缩回顾卡失败: %v", err)
	}
	tt.Frame()
	settleOverlay(tt)
	a.Sessions[0].Messages[0].Review.Written = 5
	h.Publish(a)
	settleOverlay(tt)
	waitText(t, tt, "回顾")
	if n := countText(tt, "记住 5 条 · 生成 1 个技能 · 反思"); n != 0 {
		t.Fatalf("收缩条不应重复新回顾摘要: %v", tt.Texts())
	}
	if tt.HasText("最近一次回顾：记住 5 条 · 生成 1 个技能 · 反思") {
		t.Fatalf("新回顾不应自动弹开收缩卡: %v", tt.Texts())
	}
}

func TestReviewPanelShowsDisabledAndUnknown(t *testing.T) {
	cases := []struct {
		name string
		caps *app.Capabilities
		want string
	}{
		{"能力已报告但没有 retrospect", &app.Capabilities{Plugins: []string{"fs-local"}}, "未启用"},
		{"机器人尚未连接", nil, "等待连接"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, tt := reviewPanelApp(t, tc.caps, nil)
			settleOverlay(tt)
			// 无结果时收缩条保留状态,不把等待连接误报未启用。
			waitText(t, tt, tc.want)
			if err := tt.Click("展开回顾卡"); err != nil {
				t.Fatalf("展开回顾卡失败: %v", err)
			}
			tt.Frame()
			settleOverlay(tt)
			waitText(t, tt, tc.want)
		})
	}
}

func TestReviewPanelHiddenWithoutBot(t *testing.T) {
	a := baseApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	settleOverlay(tt)
	// 无机器人:没有回顾浮卡,抽屉内也没有回顾卡。
	if n := countText(tt, "回顾"); n != 0 {
		t.Fatalf("普通会话没有机器人时不应出现回顾浮卡: 找到 %d 个「回顾」 %v", n, tt.Texts())
	}
	openInspectorRunTab(t, tt)
	if n := countText(tt, "回顾"); n != 0 {
		t.Fatalf("抽屉内不应出现回顾卡: 找到 %d 个「回顾」 %v", n, tt.Texts())
	}
}

// TestStatusPanelsCoexistWithTodo 守住任务卡与回顾卡同在
// 对话区右上浮窗列(抽屉三点批),彼此独立收缩;计划步骤
// 只由任务卡呈现,宿主不重复;打开抽屉两卡仍只浮窗一份。
func TestStatusPanelsCoexistWithTodo(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小A", Workspace: t.TempDir(),
		Caps: &app.Capabilities{Plugins: []string{"retrospect"}},
	}}
	a.Bots[0].Orchestration = &app.Orchestration{
		Workspace: t.TempDir(),
		Members:   []app.OrchMember{{BotID: 1, Role: app.OrchRoleLeader}},
	}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Todo = &app.Todo{Title: "发布", Steps: []app.TodoStep{
		{Content: "写代码", Status: "completed"},
		{Content: "跑测试", Status: "in_progress"},
	}}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now(),
		Review: &app.ReviewInfo{Action: "remember", Written: 1, Reason: "记住偏好"},
	}}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	settleOverlay(tt)
	// 两卡同框默认收缩条:只见任务计数+回顾入口,不带摘要。
	waitText(t, tt, "任务")
	waitText(t, tt, "回顾")
	if tt.HasText("写代码") {
		t.Fatalf("任务卡默认应收缩: %v", tt.Texts())
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	if n := countText(tt, "写代码"); n != 1 {
		t.Fatalf("计划步骤只应由任务卡呈现一份,实际 %d: %v", n, tt.Texts())
	}
	// 独立收缩:任务收缩不影响回顾展开。
	if err := tt.Click("收缩任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	if tt.HasText("写代码") {
		t.Fatalf("任务卡收缩后步骤应隐藏: %v", tt.Texts())
	}
	if err := tt.Click("展开回顾卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "最近一次回顾：记住 1 条")
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "写代码")
	// 宽窗打开抽屉运行页签(入流):两卡仍只浮窗一份,
	// 不进抽屉重复;<1240 覆盖时浮卡隐藏另有守卫。
	tt.Resize(1440, 900)
	tt.Frame()
	settleOverlay(tt)
	openInspectorRunTab(t, tt)
	if n := countText(tt, "写代码"); n != 1 {
		t.Fatalf("打开抽屉后步骤仍应只一份,实际 %d: %v", n, tt.Texts())
	}
	shot(t, tt, "status-panels-float-cards.png")
}

// settleOverlay 给插件事件与首个渲染帧留出时间。
func settleOverlay(tt *hostui.Tester) {
	for i := 0; i < 12; i++ {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		// 插件 runtime 在独立 goroutine 启动；只推虚拟时钟不保证首次装载已
		// 完成。留几毫秒真实等待，避免前一个测试的调度把首帧拖到点击之后。
		time.Sleep(5 * time.Millisecond)
	}
}
