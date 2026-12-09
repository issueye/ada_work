package plugins

// host.schedule.* 的数据路径:插件面板只负责画,清单读写与校验都在这里。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// scheduleHost 造一个「一个机器人 + 一个会话」的插件宿主。
func scheduleHost(t *testing.T) (*Host, string) {
	t.Helper()
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", BotID: 1}}
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}

	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	h.Publish(a)
	return h, ws
}

// TestScheduleHostServices 守住 host.schedule.* 的读写与校验:
// 新增落到共享清单、启停与删除改同一份文件、非法 cron 由 App 拒绝。
func TestScheduleHostServices(t *testing.T) {
	h, ws := scheduleHost(t)

	info := h.scheduleInfo()
	if !info.HasBot {
		t.Fatalf("有会话时应能定位机器人: %+v", info)
	}
	if len(info.Tasks) != 0 {
		t.Fatalf("初始应为空: %+v", info.Tasks)
	}

	got, err := h.addSchedule("早报", "0 9 * * *", "总结今天的趋势")
	if err != nil {
		t.Fatalf("新建失败: %v", err)
	}
	if len(got.Tasks) != 1 {
		t.Fatalf("应有 1 条任务: %+v", got.Tasks)
	}
	task := got.Tasks[0]
	if task.Title != "早报" || task.Cron != "0 9 * * *" {
		t.Fatalf("字段不符: %+v", task)
	}
	// NextAt 由宿主算(插件不再重复实现 cron),有值才说明启用中的任务能算出下次触发。
	if task.NextAt == "" {
		t.Fatalf("启用中的合法 cron 应有下次触发时间: %+v", task)
	}
	// 与 agent 的 schedule-helper 共享同一份文件,落盘是契约的一部分。
	if _, err := os.Stat(filepath.Join(ws, ".ada", "schedules.json")); err != nil {
		t.Fatalf("清单应落盘: %v", err)
	}

	r, err := h.toggleSchedule(task.ID)
	if err != nil {
		t.Fatalf("启停失败: %v", err)
	}
	if r.Enabled {
		t.Fatal("第一次启停应变成停用")
	}

	after, err := h.deleteSchedule(task.ID)
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if len(after.Tasks) != 0 {
		t.Fatalf("删除后应为空: %+v", after.Tasks)
	}
}

// TestScheduleHostRejectsBadCron 守住「校验仍由 App 做」:
// 插件不重复实现 cron 解析,所以非法表达式必须在宿主服务这一层就报错。
func TestScheduleHostRejectsBadCron(t *testing.T) {
	h, _ := scheduleHost(t)
	if _, err := h.addSchedule("坏任务", "not a cron", "x"); err == nil {
		t.Fatal("非法 cron 应被拒绝")
	}
	if info := h.scheduleInfo(); len(info.Tasks) != 0 {
		t.Fatalf("被拒绝的任务不应落盘: %+v", info.Tasks)
	}
}

// TestScheduleHostWithoutSession 没有会话时明确报错,不猜一个默认机器人。
func TestScheduleHostWithoutSession(t *testing.T) {
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	h.Publish(a)

	info := h.scheduleInfo()
	if info.HasBot || info.Error == "" {
		t.Fatalf("没有会话时应给出明确错误: %+v", info)
	}
	if _, err := h.addSchedule("x", "0 9 * * *", "y"); err == nil {
		t.Fatal("没有会话时新建应失败")
	}
}
