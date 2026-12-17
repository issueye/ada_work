package app

import (
	"os"
	"path/filepath"
	"testing"
)

func twoBotApp(t *testing.T, ws string) (*App, *Team, *Bot, *Bot) {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(TeamInput{Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	return a, tm, a.Bots[0], a.Bots[1]
}

// 取消进行中的 copy 任务要连任务进程一起停掉。
// 以前只取消了轮次:轮次收尾时任务状态已经不是运行中,收尾函数直接返回,
// StopTask 永远不会执行。
func TestCancelCopyTaskStopsTaskProcess(t *testing.T) {
	a, tm, leader, member := twoBotApp(t, t.TempDir())
	eng := &taskRecordingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CancelTeamTask(tm.ID, leader.ID, task.ID); err != nil {
		t.Fatal(err)
	}
	if !eng.stoppedTask {
		t.Fatalf("取消后没有停任务进程: status=%q", task.Status)
	}
	// 轮次稍后才收尾,这时不能再碰任务(也不能把状态改回去)。
	s := a.SessionByID(task.SessionID)
	a.BotTurnDone(member.ID, lastTurnID(s), "")
	if task.Status != TeamTaskCanceled {
		t.Fatalf("取消状态被改写: %q", task.Status)
	}
}

// 删除机器人:它名下没结束的任务一并取消,任务进程停掉。
func TestDeleteBotStopsItsTaskProcesses(t *testing.T) {
	a, tm, leader, member := twoBotApp(t, t.TempDir())
	eng := &taskRecordingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	running, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务一", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务二", "y", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != TeamTaskRunning || second.SessionID == 0 {
		t.Fatalf("同机器人不同会话的第二个任务应并行启动: %+v", second)
	}
	if n := a.ActiveTaskCount(member.ID); n != 2 {
		t.Fatalf("进行中的任务数不对: %d", n)
	}

	rem, ok := a.DeleteBot(member.ID)
	if !ok {
		t.Fatal("机器人应存在")
	}
	if running.Status != TeamTaskCanceled || second.Status != TeamTaskCanceled {
		t.Fatalf("任务应一并取消: %q %q", running.Status, second.Status)
	}
	if !eng.stoppedTask {
		t.Fatal("运行中的任务进程应被停掉")
	}
	// 撤销移除:任务保持已取消,不会自己活过来。
	a.RestoreBot(rem)
	if running.Status != TeamTaskCanceled {
		t.Fatalf("撤销后任务不应恢复运行: %q", running.Status)
	}
}

// 把成员移出项目组:它的任务先取消,原因写明是因为移出。
func TestRemoveMemberCancelsTheirTasks(t *testing.T) {
	a, tm, leader, member := twoBotApp(t, t.TempDir())
	eng := &taskRecordingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveTeamMember(tm.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	if task.Status != TeamTaskCanceled || task.Error != "执行者已移出项目组" {
		t.Fatalf("任务应取消并写明原因: status=%q error=%q", task.Status, task.Error)
	}
	if !eng.stoppedTask {
		t.Fatal("任务进程应被停掉")
	}
	if a.ActiveTaskCount(member.ID) != 0 {
		t.Fatal("移出后不该再有未结束的任务")
	}
	// 没有任务的成员照常移出,不受影响。
	other := &Bot{ID: 3, Name: "小C", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	if err := a.AddTeamMember(tm.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveTeamMember(tm.ID, other.ID); err != nil {
		t.Fatalf("移出没有任务的成员失败: %v", err)
	}
}

// 排着好几个任务的成员被移出:这些任务应该原地取消。边取消边派下一个的话,
// 还没轮到的排队任务会被一个个先起起来再停掉——copy 任务起一次就要复制一遍项目。
func TestRemoveMemberDoesNotStartQueuedTasks(t *testing.T) {
	a, tm, leader, member := twoBotApp(t, t.TempDir())
	a.Engine = &taskRecordingEngine{}
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	// 机器人等换进程时派下来的任务会排队；移出成员时应原地取消，不能先启动。
	a.Bots[1].restartPending = true
	var queued []*TeamTask
	for _, title := range []string{"排队零", "排队一", "排队二", "排队三"} {
		task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, title, "x", "", false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != TeamTaskQueued {
			t.Fatalf("%s 应该排队: %q", title, task.Status)
		}
		queued = append(queued, task)
	}

	if err := a.RemoveTeamMember(tm.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	for _, task := range queued {
		if task.Status != TeamTaskCanceled || task.Error != "执行者已移出项目组" {
			t.Fatalf("排队任务应原地取消并写明原因: status=%q error=%q", task.Status, task.Error)
		}
		if task.SessionID != 0 || !task.StartedAt.IsZero() {
			t.Fatalf("排队任务不该被先起起来再取消: session=%d started=%v", task.SessionID, task.StartedAt)
		}
		// 副本路径在指派时就分配好了,但项目不该被复制。
		if _, err := os.Stat(task.CopyPath); !os.IsNotExist(err) {
			t.Fatalf("排队任务不该先复制一份项目: copy=%q err=%v", task.CopyPath, err)
		}
	}
}

// 删除项目组:运行中的 copy 任务同样停掉任务进程。
func TestDeleteTeamStopsTaskProcesses(t *testing.T) {
	a, tm, leader, member := twoBotApp(t, t.TempDir())
	eng := &taskRecordingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteTeam(tm.ID); err != nil {
		t.Fatal(err)
	}
	if !eng.stoppedTask {
		t.Fatal("删项目组时应停掉任务进程")
	}
	if _, serr := os.Stat(task.CopyPath); !os.IsNotExist(serr) {
		t.Fatalf("任务副本应随项目组清理: %v", serr)
	}
}
