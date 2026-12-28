package ui_test

// 「回顾」由内置桌面插件渲染在 overlay 插件槽:右侧抽屉
// 批起卡在 header「回顾」下拉,点开即可看出回顾是否启用、
// 最近结果是什么;下拉关时不悬浮遮挡消息,抽屉内没有。

import (
	"fmt"
	"sort"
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
	// 下拉关时回顾卡内容不在画面(header 只有入口)。
	settleOverlay(tt)
	if tt.HasText("已开启 · 记住 2 条") {
		t.Fatalf("回顾下拉关时不应显示卡内容: %v", tt.Texts())
	}
	if err := tt.Click("回顾下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	// 卡收起时只显示一枚图标:状态/统计文字不常驻。
	if tt.HasText("已开启 · 记住 2 条 · 生成 1 个技能 · 反思") {
		t.Fatalf("回顾卡收起时不应显示状态文字(只留图标): %v", tt.Texts())
	}
	shot(t, tt, "review-panel-collapsed.png")
	if err := clickSlotIcon(tt, 0); err != nil {
		t.Fatalf("点回顾折叠图标展开失败: %v", err)
	}
	waitText(t, tt, "已开启 · 记住 2 条 · 生成 1 个技能 · 反思")
	waitText(t, tt, "最近一次回顾：记住 2 条 · 生成 1 个技能 · 反思")
	if !tt.HasText("有可复用步骤") {
		t.Fatal("展开后应显示最近一次回顾的理由")
	}

	// 回顾结果在回合结束后才回来:修改结果后 Publish 应广播 review,
	// 浮窗不刷新整页也能变成新数字。
	a.Sessions[0].Messages[0].Review.Written = 4
	h.Publish(a)
	waitText(t, tt, "已开启 · 记住 4 条 · 生成 1 个技能 · 反思")
	shot(t, tt, "review-panel-open.png")

	// 关下拉:卡内容全部消失,只剩 header 入口。
	if err := tt.Click("回顾下拉"); err != nil {
		t.Fatalf("关回顾下拉失败: %v", err)
	}
	waitNoText(t, tt, "最近一次回顾：记住 4 条 · 生成 1 个技能 · 反思")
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
			if err := tt.Click("回顾下拉"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			settleOverlay(tt)
			if err := clickSlotIcon(tt, 0); err != nil {
				t.Fatalf("点回顾折叠图标展开失败: %v", err)
			}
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
	// 无机器人:header 没有回顾入口,抽屉内也没有回顾卡。
	if n := countText(tt, "回顾"); n != 0 {
		t.Fatalf("普通会话没有机器人时不应出现回顾入口/卡: 找到 %d 个「回顾」 %v", n, tt.Texts())
	}
	openInspectorRunTab(t, tt)
	if n := countText(tt, "回顾"); n != 0 {
		t.Fatalf("抽屉内不应出现回顾卡: 找到 %d 个「回顾」 %v", n, tt.Texts())
	}
}

// TestStatusPanelsCoexistWithTodo 守住任务卡与回顾卡分别
// 在 header 任务/回顾下拉(右侧抽屉批移出抽屉),彼此独立;
// 计划步骤只由任务卡呈现,宿主不重复;抽屉内两卡都不在。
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
	// 任务下拉:任务卡在,步骤只一份。
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "任务")
	if n := countText(tt, "写代码"); n != 1 {
		t.Fatalf("计划步骤只应由任务卡呈现一份,实际 %d: %v", n, tt.Texts())
	}
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 回顾下拉:回顾卡在,展开看状态。
	if err := tt.Click("回顾下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	if err := clickSlotIcon(tt, 0); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "已开启 · 记住 1 条")
	if err := tt.Click("回顾下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 抽屉运行页签:任务/回顾卡都不在(只剩宠物等状态卡)。
	openInspectorRunTab(t, tt)
	if tt.HasText("写代码") || tt.HasText("已开启 ·") {
		t.Fatalf("抽屉内不应再有任务/回顾卡: %v", tt.Texts())
	}
	shot(t, tt, "status-panels-header-dropdowns.png")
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

// clickSlotIcon 点下拉面板内插件槽第 index 枚折叠图标:
// 折叠卡只剩 36×36 图标贴面板右缘,按无障碍树定位不
// 写死坐标。
func clickSlotIcon(tt *hostui.Tester, index int) error {
	var icons []struct{ x, y float32 }
	for _, a := range tt.AccessAll() {
		b := a.Bounds
		if b.W == 36 && b.H == 36 && b.X > 600 {
			icons = append(icons, struct{ x, y float32 }{
				b.X + b.W/2, b.Y + b.H/2})
		}
	}
	sort.Slice(icons, func(i, j int) bool { return icons[i].y < icons[j].y })
	if index < 0 || index >= len(icons) {
		return fmt.Errorf("折叠图标只有 %d 枚,点不到第 %d 枚", len(icons), index)
	}
	tt.ClickAt(icons[index].x, icons[index].y)
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	return nil
}
