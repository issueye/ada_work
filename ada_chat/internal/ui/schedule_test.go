package ui_test

// 定时任务的管理面板由内置 UI 插件 chat-schedule 渲染(弹窗、列表、新建表单都在
// ScheduleCard.aui);宿主只提供用户区入口与 host.schedule.* 数据服务。
//
// 这组用例是「内置插件也走插件路径」的回归:新增/启停/删除都必须落到共享清单
// (.ada/schedules.json),而那个文件同时也是 agent 的 schedule-helper 读写的那一份。

import (
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// scheduleApp 造一份「一个机器人 + 一个会话」的工作台,并接上插件宿主。
func scheduleApp(t *testing.T) (*app.App, *ui.UI, *mui.Tester, string) {
	t.Helper()
	a := baseApp(t)
	ws := t.TempDir()
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, u, tt, ws
}

// openScheduleDialog 从用户区打开定时任务面板;面板由插件画,要等它渲染出来。
func openScheduleDialog(t *testing.T, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("定时任务"); err != nil {
		t.Fatalf("点定时任务入口失败: %v", err)
	}
	waitText(t, tt, "新建任务")
}

// TestSchedulePluginDialog 守住「定时任务面板由内置插件 chat-schedule 渲染」:
// 入口在用户区,面板内容(标题/说明/清单路径/空态/新建区)都由 ScheduleCard.aui 画。
//
// 这里**不模拟键盘填表**:.aui 的 TextInput 在 mygo tester 里没有可寻址的
// label/placeholder,只能按标签名找控件;而新增/启停/删除这些写路径已经在
// internal/plugins/schedule_test.go 里对 host.schedule.* 逐条验证过了
// (含非法 cron 被拒、清单落盘、nextAt 计算)。UI 测试只负责「画出来了、能开关」。
func TestSchedulePluginDialog(t *testing.T) {
	a, _, tt, ws := scheduleApp(t)

	openScheduleDialog(t, tt)
	for _, want := range []string{"定时任务", "新建任务", "添加", "还没有定时任务"} {
		if !tt.HasText(want) {
			t.Fatalf("面板缺少 %q", want)
		}
	}
	// 面板要显示当前机器人的清单路径:用户才能确认自己改的是哪个工作区。
	if !tt.HasText(filepath.Join(ws, ".ada", "schedules.json")) {
		t.Fatalf("面板应显示清单路径")
	}

	// 面板打开时不该改动任何数据。
	if list := a.Schedules(1); len(list) != 0 {
		t.Fatalf("只是打开面板,不应新增任务: %+v", list)
	}
}

// TestSchedulePanelCloseAfterMenuOpen 守住「从用户菜单打开后,点一次关闭就生效」。
// 旧 Go 实现没在入口收起 Popover:第一次点击只是把菜单关掉,弹窗要点两次。
func TestSchedulePanelCloseAfterMenuOpen(t *testing.T) {
	_, _, tt, _ := scheduleApp(t)

	openScheduleDialog(t, tt)
	if _, ok := tt.Find("新建任务"); !ok {
		t.Fatal("定时任务面板应已打开")
	}
	if _, ok := tt.Find("明暗切换"); ok {
		t.Fatal("打开面板后 Popover 应已收起")
	}

	// 关闭也归插件:右上角 × 与 Esc 都关掉它自己画的弹窗。
	if err := tt.Click("×"); err != nil {
		t.Fatalf("点关闭 × 失败: %v", err)
	}
	waitNoText(t, tt, "新建任务")
}
