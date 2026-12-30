package ui_test

// 定时任务的管理界面是 page.main 整页:从左侧插件抽屉点「定时任务」进入,
// 列表与新建表单都在 ScheduleCard.tsx;宿主提供页头/返回栏与 host.schedule.* 数据服务。
//
// 这组用例是「内置插件也走插件路径」的回归:新增/启停/删除都必须落到共享清单
// (.ada/schedules.json),而那个文件同时也是 agent 的 schedule-helper 读写的那一份。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// scheduleApp 造一份「一个机器人 + 一个会话」的工作台,并接上插件宿主。
func scheduleApp(t *testing.T) (*app.App, *ui.UI, *hostui.Tester, string) {
	t.Helper()
	a := baseApp(t)
	ws := t.TempDir()
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	t.Cleanup(h.Stop)

	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	return a, u, tt, ws
}

// openScheduleDialog 从侧栏底部的插件面板打开定时任务整页(沿用旧 helper 名);面板由插件画,
// 要等它渲染出来。
func openScheduleDialog(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	openPluginFromTray(t, tt, "定时任务")
	waitText(t, tt, "新建任务")
}

// TestSchedulePluginDialog 守住「定时任务是 page.main 整页」:
// 宿主画页头与返回栏,页面内容(清单路径/刷新/空态/新建区)由 ScheduleCard.tsx 画。
//
// 这里**不模拟键盘填表**:.tsx 的 TextInput 在 mygo tester 里没有可寻址的
// label/placeholder,只能按标签名找控件;而新增/启停/删除这些写路径已经在
// internal/plugins/schedule_test.go 里对 host.schedule.* 逐条验证过了
// (含非法 cron 被拒、清单落盘、nextAt 计算)。UI 测试只负责「画出来了、能开关」。
func TestSchedulePluginDialog(t *testing.T) {
	a, _, tt, _ := scheduleApp(t)

	openScheduleDialog(t, tt)
	for _, want := range []string{"定时任务", "新建任务", "添加", "还没有定时任务"} {
		if !tt.HasText(want) {
			t.Fatalf("面板缺少 %q", want)
		}
	}
	if !tt.HasText("返回对话") || !tt.HasText("刷新") {
		t.Fatalf("定时任务整页应有宿主返回栏与刷新入口: %v", tt.Texts())
	}
	if hasSendButton(tt) {
		t.Fatal("定时任务整页接管主区后不应再画对话输入框")
	}
	if tt.HasText("新增服务器") {
		t.Fatal("打开定时任务整页时不应把同样声明 page.main 的 MCP 页也画出来")
	}
	// 面板要显示当前机器人的清单路径:用户才能确认自己改的是哪个工作区。
	if !tt.HasText(a.SchedulePath(1)) {
		t.Fatalf("面板应显示清单路径")
	}

	// 面板打开时不该改动任何数据。
	if list := a.Schedules(1); len(list) != 0 {
		t.Fatalf("只是打开面板,不应新增任务: %+v", list)
	}
	shot(t, tt, "schedule-page.png")
}

// TestSchedulePanelCloseAfterMenuOpen 守住「从插件面板打开后,点一次关闭就生效」。
// 旧 Go 实现没在入口收起入口弹层:第一次点击只是把菜单关掉,弹窗要点两次。
func TestSchedulePanelCloseAfterMenuOpen(t *testing.T) {
	_, _, tt, _ := scheduleApp(t)

	openScheduleDialog(t, tt)
	if _, ok := tt.Find("新建任务"); !ok {
		t.Fatal("定时任务面板应已打开")
	}
	if _, ok := tt.Find("明暗切换"); ok {
		t.Fatal("打开面板后用户菜单应已收起")
	}
	if _, ok := tt.Find("插件列表"); ok {
		t.Fatal("打开插件后插件面板应已收起")
	}

	// 返回对话:宿主收回 page.main,插件内容消失、对话输入框回来。
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	waitNoText(t, tt, "新建任务")
	waitText(t, tt, "发送")
}

// TestScheduleDeleteNeedsInlineConfirm 守住删除内联确认:点「删除」
// 只武装不落盘,点「确认删除」才真删;取消则保留任务。
func TestScheduleDeleteNeedsInlineConfirm(t *testing.T) {
	a, _, tt, _ := scheduleApp(t)
	if _, err := a.AddSchedule(1, "晨间简报", "0 9 * * *", "总结新闻"); err != nil {
		t.Fatalf("预置定时任务: %v", err)
	}
	openScheduleDialog(t, tt)
	waitText(t, tt, "晨间简报")

	clickRoleButton(t, tt, "删除 晨间简报")
	waitText(t, tt, "确认删除")
	if list := a.Schedules(1); len(list) != 1 {
		t.Fatalf("点删除只应武装确认,不应落盘删除: %+v", list)
	}
	clickRoleButton(t, tt, "取消删除")
	waitNoText(t, tt, "确认删除")
	if list := a.Schedules(1); len(list) != 1 {
		t.Fatalf("取消后任务应保留: %+v", list)
	}

	clickRoleButton(t, tt, "删除 晨间简报")
	waitText(t, tt, "确认删除")
	clickRoleButton(t, tt, "确认删除 晨间简报")
	waitText(t, tt, "定时任务已删除")
	if list := a.Schedules(1); len(list) != 0 {
		t.Fatalf("确认删除后任务应落盘删除: %+v", list)
	}
}
