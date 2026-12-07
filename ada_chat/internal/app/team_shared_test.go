package app

import (
	"os"
	"path/filepath"
	"testing"
)

func sharedTaskFixture(t *testing.T) (*App, *Team, []*Bot, string) {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("readme"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
		{ID: 3, Name: "小C", Workspace: t.TempDir()},
		{ID: 4, Name: "小D", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2, 3, 4},
		Isolation: TeamIsolationShared,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	for _, b := range a.Bots {
		b.State = BotRunning
	}
	return a, tm, a.Bots, ws
}

func TestSharedTaskStrictScheduling(t *testing.T) {
	a, tm, bots, _ := sharedTaskFixture(t)
	t1, err := a.TeamTaskAssign(tm.ID, 1, "小B", "A", "x", "", false, []string{"src/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := a.TeamTaskAssign(tm.ID, 1, "小C", "B", "x", "", false, []string{"src/b.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if t1.Status != TeamTaskRunning || t2.Status != TeamTaskRunning {
		t.Fatalf("写集不相交应并行: %s %s", t1.Status, t2.Status)
	}
	t3, err := a.TeamTaskAssign(tm.ID, 1, "小B", "C", "x", "", false, []string{"src/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if t3.Status != TeamTaskQueued {
		t.Fatalf("重叠写集应排队: %s", t3.Status)
	}
	finishCopyTask(t, a, t1, "done")
	if t3.Status != TeamTaskRunning {
		t.Fatalf("前一个完成后应启动排队任务: %s", t3.Status)
	}
	if t2.Status != TeamTaskRunning {
		t.Fatalf("另一成员的写任务不应被影响: %s", t2.Status)
	}
	// 未声明写集的任务在写任务运行时应排队。
	t4, err := a.TeamTaskAssign(tm.ID, 1, "小B", "D", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if t4.Status != TeamTaskQueued {
		t.Fatalf("未声明写集应严格串行: %s", t4.Status)
	}
	// 只读任务可与写任务并行（换一个空闲成员）。
	t5, err := a.TeamTaskAssign(tm.ID, 1, "小D", "只读", "x", "", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if t5.Status != TeamTaskRunning {
		t.Fatalf("只读任务应可与写任务并行: %s", t5.Status)
	}
	_ = bots
}

func TestSharedTaskDetectsOutOfScopeChanges(t *testing.T) {
	a, tm, _, ws := sharedTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, 1, "小B", "只改 src", "x", "", false, []string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	if task.CopyPath != "" || task.Isolation != TeamIsolationShared {
		t.Fatalf("shared 任务不应有副本: %+v", task)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "done")
	if task.MergeStatus != TeamMergeApplied {
		t.Fatalf("状态不对: %+v", task)
	}
	if len(task.ChangedFiles) != 2 {
		t.Fatalf("变化清单不对: %+v", task.ChangedFiles)
	}
	if len(task.OutOfScope) != 1 || task.OutOfScope[0] != "README.md" {
		t.Fatalf("写集外检测不对: %+v", task.OutOfScope)
	}
}

func TestSharedReadOnlyTaskChangesAreOutOfScope(t *testing.T) {
	a, tm, _, ws := sharedTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, 1, "小B", "只读", "x", "", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "done")
	if len(task.OutOfScope) != 1 || task.OutOfScope[0] != "src/a.txt" {
		t.Fatalf("只读任务写文件应报越界: %+v", task.OutOfScope)
	}
}
