package ui

import (
	"os"
	"path/filepath"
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
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Tasks = []*app.BotTask{
		{ID: 80, LeaderID: tm.LeaderID, BotID: 2, Title: "独立验收接口改动", Status: app.BotTaskRunning,
			Isolation: app.IsolationCopy},
		{ID: 79, LeaderID: tm.LeaderID, BotID: 2, Title: "等待写测试", Status: app.BotTaskQueued},
		{ID: 77, LeaderID: tm.LeaderID, BotID: 2, Title: "修复登录页", Status: app.BotTaskDone,
			SessionID: 88, Result: "已修复登录问题\n测试通过"},
		{ID: 75, LeaderID: tm.LeaderID, BotID: 2, Title: "补充文档", Status: app.BotTaskFailed,
			Error: "文件夹不存在"},
	}
	u := New(a)
	u.teamBoardUp = true
	u.teamBoardID = tm.LeaderID
	tt := mui.NewTester(u.Root, 1000, 800)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("任务板 · 小A"); !ok {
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

// TestTaskBoardResolveSection 守住冲突逐文件裁决区：折叠计数、页面内展开、
// 每行三按钮，点「取副本」真的写回基准工作区并清掉冲突（不新增弹窗）。
func TestTaskBoardResolveSection(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	copyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, "a.txt"), []byte("member"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: ws, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	task := &app.BotTask{
		ID: 90, LeaderID: tm.LeaderID, BotID: 2, Title: "冲突任务", Status: app.BotTaskDone, Workspace: ws,
		Isolation: app.IsolationCopy, CopyPath: copyDir,
		MergeStatus: app.BotTaskMergeConflict, Conflicts: []string{"a.txt"},
		DiffFileStats: []string{"a.txt (+1 -1)"},
	}
	a.Tasks = []*app.BotTask{task}
	u := New(a)
	u.teamBoardUp = true
	u.teamBoardID = tm.LeaderID
	tt := mui.NewTester(u.Root, 1000, 800)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("待裁决 1 个文件（冲突 1）"); !ok {
		t.Fatalf("应显示待裁决计数: %v", tt.Texts())
	}
	if err := tt.Click("展开裁决"); err != nil {
		t.Fatalf("点展开裁决失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"a.txt (+1 -1)", "取副本", "取源", "跳过"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("展开后应有 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("取副本"); err != nil {
		t.Fatalf("点取副本失败: %v", err)
	}
	tt.Frame()
	if got, _ := os.ReadFile(filepath.Join(ws, "a.txt")); string(got) != "member" {
		t.Fatalf("取副本应写回基准工作区，得到 %q", got)
	}
	if len(task.Conflicts) != 0 || task.MergeStatus != app.BotTaskMergeApplied {
		t.Fatalf("裁决后冲突应清掉: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
	if _, ok := tt.Find("待裁决 1 个文件（冲突 1）"); ok {
		t.Fatal("全部裁决后裁决区应消失")
	}
}
