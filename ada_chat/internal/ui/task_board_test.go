package ui

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// TestTeamBoardGroupsTasksWithCards 守住任务板的卡片化与状态分组：
// 任务不再是一整行大按钮，状态、执行者、结果摘要和操作分别有自己的位置。
func TestTeamBoardGroupsTasksWithCards(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "精简研发组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Tasks = []*app.TeamTask{
		{ID: 80, TeamID: tm.ID, BotID: 2, Title: "独立验收接口改动", Status: app.TeamTaskRunning,
			Isolation: app.TeamIsolationCopy},
		{ID: 79, TeamID: tm.ID, BotID: 2, Title: "等待写测试", Status: app.TeamTaskQueued},
		{ID: 77, TeamID: tm.ID, BotID: 2, Title: "修复登录页", Status: app.TeamTaskDone,
			SessionID: 88, Result: "已修复登录问题\n测试通过"},
		{ID: 75, TeamID: tm.ID, BotID: 2, Title: "补充文档", Status: app.TeamTaskFailed,
			Error: "文件夹不存在"},
	}
	u := New(a)
	u.teamBoardUp = true
	u.teamBoardID = tm.ID
	tt := mui.NewTester(u.Root, 1000, 800)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("任务板 · 精简研发组"); !ok {
		t.Fatal("应显示任务板")
	}
	for _, want := range []string{"进行中", "排队", "完成", "失败", "独立验收接口改动", "等待写测试", "修复登录页", "补充文档"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("任务板缺少 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("复制结果"); !ok {
		t.Fatal("有结果的任务应提供复制结果")
	}
	if _, ok := tt.Find("查看 #77"); !ok {
		t.Fatal("有会话的任务应提供查看入口")
	}
	teamShot(t, tt, "task-board-cards.png")
	if err := tt.Click("复制结果"); err != nil {
		t.Fatalf("点复制结果失败: %v", err)
	}
	if got := tt.Clipboard(); got != "已修复登录问题\n测试通过" {
		t.Fatalf("应复制完整结果，得到 %q", got)
	}
}
