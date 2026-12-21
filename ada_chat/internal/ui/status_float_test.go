package ui_test

// 对话页右上角的「回顾」「leader 监听」由内置桌面插件渲染。
// 这两条守的是:用户能从当前页一眼看出回顾是否启用、本轮最近结果是什么,
// 以及当前项目组的 leader 后台监听是否开启、正在看几个任务。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func reviewPanelApp(t *testing.T, caps *app.Capabilities, review *app.ReviewInfo) (*app.App, *plugins.Host, *mui.Tester) {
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
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, h, tt
}

// waitHasText 等一个作为更长文本节点一部分的字串出现(waitText 找的是整段文本)。
func waitHasText(t *testing.T, tt *mui.Tester, want string) {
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
	// 收起时停靠在右侧,只显示一枚图标:状态/统计文字不常驻。
	settleOverlay(tt)
	if tt.HasText("已开启 · 记住 2 条 · 生成 1 个技能 · 反思") || countText(tt, "回顾") != 0 {
		t.Fatalf("回顾浮窗收起时不应显示文字(只留靠右图标): %v", tt.Texts())
	}
	shot(t, tt, "review-panel-collapsed.png")
	if err := clickDock(tt, 0); err != nil {
		t.Fatalf("点回顾停靠图标展开失败: %v", err)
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

	// 再点标题收起:文字全部消失,只剩右缘的一枚图标。
	if err := tt.Click("回顾"); err != nil {
		t.Fatalf("点回顾标题收起失败: %v", err)
	}
	waitNoText(t, tt, "最近一次回顾：记住 4 条 · 生成 1 个技能 · 反思")
	if countText(tt, "回顾") != 0 {
		t.Fatalf("收起后不应再有「回顾」文字: %v", tt.Texts())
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
			if err := clickDock(tt, 0); err != nil {
				t.Fatalf("点回顾停靠图标展开失败: %v", err)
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
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	settleOverlay(tt)
	_ = clickDock(tt, 0)
	if n := countText(tt, "回顾"); n != 0 {
		t.Fatalf("普通会话没有机器人时不应出现回顾浮窗或展开内容: 找到 %d 个「回顾」 %v", n, tt.Texts())
	}
}

func teamWatchPanelApp(t *testing.T, enabled bool) (*app.App, *plugins.Host, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}
	a.Teams = []*app.Team{{
		ID: 7, Name: "前端组", LeaderID: 1,
		Members: []app.TeamMember{
			{BotID: 1, Role: app.TeamRoleLeader},
			{BotID: 2, Role: app.TeamRoleMember},
		},
	}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].TeamID = 7
	a.Tasks = []*app.TeamTask{
		{ID: 5, TeamID: 7, BotID: 2, Title: "修复登录页", Status: app.TeamTaskRunning, WatchCount: 2},
		{ID: 6, TeamID: 7, BotID: 2, Title: "补测试", Status: app.TeamTaskDone},
	}
	a.StartTeamWatchLoop(app.TeamWatchConfig{Enabled: enabled, Interval: time.Hour})
	t.Cleanup(a.StopTeamWatchLoop)

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, h, tt
}

func TestTeamWatchPanelShowsListeningState(t *testing.T) {
	a, h, tt := teamWatchPanelApp(t, true)
	// 该会话同时有回顾(等待连接)与 leader 监听两枚停靠图标:任务/回顾在前,
	// 监听是第二枚;收起时不显示任何文字。
	settleOverlay(tt)
	if tt.HasText("leader 监听") {
		t.Fatalf("leader 监听收起时不应显示标题文字: %v", tt.Texts())
	}
	if err := clickDock(tt, 1); err != nil {
		t.Fatalf("点 leader 监听停靠图标展开失败: %v", err)
	}
	waitText(t, tt, "leader 监听")
	waitText(t, tt, "运行中 · 监听 1 个任务")
	waitText(t, tt, "接收提醒的 leader：小A（当前会话）")
	if !tt.HasText("累计已提醒 2 次") {
		t.Fatal("展开后应显示已经投递过的监听提醒次数")
	}
	if !tt.HasText("每任务每小时最多 6 次") {
		t.Fatal("展开后应说明每小时配额按任务独立计算")
	}
	if !tt.HasText("长任务 ≥ 20 分钟") || !tt.HasText("无活动 ≥ 3 分钟") || !tt.HasText("冷却 10 分钟") {
		t.Fatalf("展开后应显示当前生效的监听阈值: %v", tt.Texts())
	}

	// 设置页保存会调用 ReloadTeamWatchLoop 并 Publish;浮窗上的阈值跟着新配置立即更新。
	a.ReloadTeamWatchLoop(app.TeamWatchConfig{Enabled: true, Interval: time.Hour, LongAlert: 5 * time.Minute})
	h.Publish(a)
	waitHasText(t, tt, "长任务 ≥ 5 分钟")

	// 提醒投递后 WatchCount 增长;下一次 Publish 必须把新次数推给浮窗。
	a.Tasks[0].WatchCount = 3
	h.Publish(a)
	waitHasText(t, tt, "累计已提醒 3 次")
	// 任务结束后 running 数变化,头部应从「监听 1 个任务」回到待命。
	a.Tasks[0].Status = app.TeamTaskDone
	h.Publish(a)
	waitText(t, tt, "运行中 · 待命")
	shot(t, tt, "team-watch-panel-open.png")
}

func TestTeamWatchPanelShowsDisabled(t *testing.T) {
	_, _, tt := teamWatchPanelApp(t, false)
	settleOverlay(tt)
	if err := clickDock(tt, 1); err != nil {
		t.Fatalf("点 leader 监听停靠图标展开失败: %v", err)
	}
	waitText(t, tt, "已关闭")
	waitText(t, tt, "leader 监听")
	if !tt.HasText("本机后台监听已关闭") {
		t.Fatal("关闭监听时应直接说明不会扫描或提醒 leader")
	}
}

func TestTeamWatchPanelHiddenOutsideTeam(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	settleOverlay(tt)
	// 只有回顾(等待连接)一枚停靠图标;点第二个位置不该展开任何监听内容。
	_ = clickDock(tt, 1)
	if n := countText(tt, "leader 监听"); n != 0 {
		t.Fatalf("不属于项目组的会话不应出现 leader 监听浮窗: 找到 %d 个", n)
	}
}

// TestStatusPanelsCoexistWithTodo 守住三张卡能同时挂在右上角:任务卡最上、
// 回顾其次、监听最下,彼此不重叠;不能因为新卡加入就把任务卡挤没。
func TestStatusPanelsCoexistWithTodo(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小A", Workspace: t.TempDir(),
		Caps: &app.Capabilities{Plugins: []string{"retrospect"}},
	}}
	a.Teams = []*app.Team{{ID: 7, Name: "前端组", LeaderID: 1,
		Members: []app.TeamMember{{BotID: 1, Role: app.TeamRoleLeader}}}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].TeamID = 7
	a.Sessions[0].Todo = &app.Todo{Title: "发布", Steps: []app.TodoStep{
		{Content: "写代码", Status: "completed"},
		{Content: "跑测试", Status: "in_progress"},
	}}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now(),
		Review: &app.ReviewInfo{Action: "remember", Written: 1, Reason: "记住偏好"},
	}}
	a.Tasks = []*app.TeamTask{{ID: 5, TeamID: 7, BotID: 1, Status: app.TeamTaskRunning}}
	a.StartTeamWatchLoop(app.TeamWatchConfig{Enabled: true, Interval: time.Hour})
	t.Cleanup(a.StopTeamWatchLoop)

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	waitText(t, tt, "发布")

	// 三张浮窗都收起后只停靠三枚图标,按 任务→回顾→监听 从上到下排列;
	// 逐枚点开验证各自的落点,证明没有因为新卡加入而把别的图标挤没。
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("收起任务卡失败: %v", err)
	}
	waitNoText(t, tt, "发布")
	for _, gone := range []string{"任务", "回顾", "leader 监听"} {
		if countText(tt, gone) != 0 {
			t.Fatalf("三张浮窗收起后只应有图标,不应出现标题 %q: %v", gone, tt.Texts())
		}
	}
	for _, gone := range []string{"已开启 ·", "运行中 ·"} {
		if tt.HasText(gone) {
			t.Fatalf("三张浮窗收起后不应出现状态文字 %q: %v", gone, tt.Texts())
		}
	}
	shot(t, tt, "status-panels-collapsed-icons.png")

	// 第一枚:任务。
	if err := clickDock(tt, 0); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "发布")
	if err := tt.Click("任务"); err != nil {
		t.Fatal(err)
	}
	waitNoText(t, tt, "发布")
	// 第二枚:回顾。
	if err := clickDock(tt, 1); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "已开启 · 记住 1 条")
	if err := tt.Click("回顾"); err != nil {
		t.Fatal(err)
	}
	waitNoText(t, tt, "已开启 · 记住 1 条")
	// 第三枚:leader 监听。
	if err := clickDock(tt, 2); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "运行中 · 监听 1 个任务")
	shot(t, tt, "status-panels-watch-expanded.png")
}

// settleOverlay 给插件事件与首个渲染帧留出时间。
func settleOverlay(tt *mui.Tester) {
	for i := 0; i < 12; i++ {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		// 插件 runtime 在独立 goroutine 启动；只推虚拟时钟不保证首次装载已
		// 完成。留几毫秒真实等待，避免前一个测试的调度把首帧拖到点击之后。
		time.Sleep(5 * time.Millisecond)
	}
}

// clickDock 点右上角停靠的第 index 枚收起图标(窗口 1180×820,侧栏 276)。
// 图标 36×36、贴右 4 DIP、纵向间距 8:中心 x=1150,y=125+44*index。
func clickDock(tt *mui.Tester, index int) error {
	tt.ClickAt(1150, float32(125+44*index))
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	return nil
}
