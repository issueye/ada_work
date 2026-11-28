package ui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestScheduleDialog 守住定时任务对话框:从用户区入口打开、新增后列表出现、
// 启停与删除都落到共享清单(.ada/schedules.json)。
func TestScheduleDialog(t *testing.T) {
	a := baseApp(t)
	ws := t.TempDir()
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	// 从左下角用户区打开「定时任务」。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("定时任务"); err != nil {
		t.Fatalf("点定时任务入口失败: %v", err)
	}
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"新建任务", "任务名", "调度", "内容", "添加"} {
		if !tt.HasText(want) {
			t.Fatalf("对话框缺少 %q", want)
		}
	}
	shot(t, tt, "schedule-dialog.png")

	// 键盘填表:任务名 → Tab → cron → Tab → 内容(焦点顺序与视觉顺序一致)。
	if err := tt.Click("任务名"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("早报")
	tt.Key(0, mui.KeyTab)
	tt.Type("0 9 * * *")
	tt.Key(0, mui.KeyTab)
	tt.Type("总结今天的趋势")
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatalf("点添加失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	tasks := a.Schedules(1)
	if len(tasks) != 1 || tasks[0].Cron != "0 9 * * *" || tasks[0].Title != "早报" {
		t.Fatalf("添加后应有 1 条任务: %+v", tasks)
	}
	if _, err := os.Stat(filepath.Join(ws, ".ada", "schedules.json")); err != nil {
		t.Fatalf("清单应落盘: %v", err)
	}
	if !tt.HasText("早报") || !tt.HasText("0 9 * * *") {
		t.Fatalf("列表应显示任务标题与 cron: %v", tt.Texts())
	}
	shot(t, tt, "schedule-dialog-added.png")

	// 启停:切到停用。
	if err := tt.Click("启停"); err != nil {
		t.Fatalf("点启停失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if list := a.Schedules(1); len(list) != 1 || list[0].Enabled {
		t.Fatalf("任务应已停用: %+v", list)
	}
	if !tt.HasText("停用") {
		t.Fatalf("列表应显示停用状态")
	}

	// 删除:清空。
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点删除失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if list := a.Schedules(1); len(list) != 0 {
		t.Fatalf("删除后应为空: %+v", list)
	}
}
