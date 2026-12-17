package app

import (
	// fmt
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/bus"
)

func teamTaskFixture(t *testing.T) (*App, *Bot, *Bot, *Team) {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	return a, a.Bots[0], a.Bots[1], tm
}

func TestTeamTaskAssignAndDone(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "修复登录页", "把错误码统一", "k1", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != TeamTaskRunning || task.SessionID == 0 || task.BotID != member.ID {
		t.Fatalf("任务没有启动: %+v", task)
	}
	s := a.SessionByID(task.SessionID)
	if s == nil || s.TeamID != tm.ID || s.TaskID != task.ID || !strings.HasPrefix(s.Title, "任务 · 修复登录页") {
		t.Fatalf("任务会话不对: %+v", s)
	}
	if len(a.Engine.(*recordingBotEngine).sent) != 1 ||
		!strings.Contains(a.Engine.(*recordingBotEngine).sent[0], "【项目组任务】") {
		t.Fatalf("派发文本不对: %+v", a.Engine.(*recordingBotEngine).sent)
	}
	// 幂等键。
	again, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "另一个", "x", "k1", false, nil)
	if err != nil || again.ID != task.ID {
		t.Fatalf("同 key 应返回原任务: %+v %v", again, err)
	}
	turn := lastTurnID(s)
	a.BotTurnDone(member.ID, turn, "已修复，改动 src/login.tsx")
	select {
	case <-a.TeamTaskWaitChan(task.ID):
	case <-time.After(time.Second):
		t.Fatal("任务完成后等待通道应关闭")
	}
	if task.Status != TeamTaskDone || !strings.Contains(task.Result, "src/login.tsx") ||
		task.EndedAt.IsZero() || task.Elapsed < 0 {
		t.Fatalf("任务完成状态不对: %+v", task)
	}
	if got := a.TeamTaskCounts(tm.ID)[TeamTaskDone]; got != 1 {
		t.Fatalf("任务计数不对: %+v", a.TeamTaskCounts(tm.ID))
	}
	raw, err := os.ReadFile(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "result.md"))
	if err != nil || !strings.Contains(string(raw), "src/login.tsx") {
		t.Fatalf("result.md 未落盘: %v %s", err, raw)
	}
}

// TestTeamTaskEmptyResultFails 守住「空结果不算成功」：任务显示 done 但正文为空
// 会让 leader 误以为拿到了结论；结束时的任务会话总线订阅也应被回收。
func TestTeamTaskEmptyResultFails(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "空结果任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := a.SessionByID(task.SessionID)
	if s == nil {
		t.Fatal("任务会话不存在")
	}
	if _, err := a.BusSubscribe(member.ID, s.ID, "topic/t", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("任务订阅失败: %v", err)
	}

	a.BotTurnDone(member.ID, lastTurnID(s), "   ")
	if task.Status != TeamTaskFailed || !strings.Contains(task.Error, "empty-result") {
		t.Fatalf("空结果应判失败: %+v", task)
	}
	if task.Result != "" {
		t.Fatalf("空结果不应有正文: %+v", task)
	}
	if list := a.BusList(member.ID, s.ID); len(list.Subscriptions) != 0 {
		t.Fatalf("任务结束后应回收总线订阅: %+v", list.Subscriptions)
	}
}

func TestTeamTaskQueueFailureAndCancel(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	first, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务一", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Bots[1].restartPending = true
	second, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务二", "y", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != TeamTaskQueued || second.SessionID != 0 {
		t.Fatalf("第二个任务应排队: %+v", second)
	}
	// 第一个失败后，第二个自动开始。
	a.BotTurnFailed(member.ID, lastTurnID(a.SessionByID(first.SessionID)), "连接中断")
	if first.Status != TeamTaskFailed || !strings.Contains(first.Error, "连接中断") {
		t.Fatalf("失败状态不对: %+v", first)
	}
	if second.Status != TeamTaskRunning || second.SessionID == 0 {
		t.Fatalf("队列没有继续: %+v", second)
	}
	// 取消运行中的第二个。
	if _, err := a.CancelTeamTask(tm.ID, leader.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if second.Status != TeamTaskCanceled {
		t.Fatalf("取消状态不对: %+v", second)
	}
	// 普通成员不能取消别人的任务。
	third, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "任务三", "z", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CancelTeamTask(tm.ID, member.ID, third.ID); err != nil {
		t.Fatalf("执行者应能取消自己的任务: %v", err)
	}
}

func TestTeamTaskAsyncCompletionNotifiesLeader(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	leaderSession := a.OpenTeamChat(tm.ID)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "异步任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.SetTeamTaskOrigin(task.ID, leader.ID, leaderSession.ID)
	finishCopyTask(t, a, task, "异步结果")
	found := false
	for _, m := range a.SessionByID(leaderSession.ID).Messages {
		if strings.Contains(m.Text, "异步结果") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("任务完成后应把结果送回 leader 会话: %+v", a.SessionByID(leaderSession.ID).Messages)
	}
}

func TestTeamTaskTimeoutSweep(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "超时", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	task.TimeoutAt = time.Now().Add(-time.Second)
	ch := a.TeamTaskWaitChan(task.ID)
	a.sweepTeamTaskTimeouts(time.Now())
	if task.Status != TeamTaskTimeout || !strings.Contains(task.Error, "30 分钟") {
		t.Fatalf("超时状态不对: %+v", task)
	}
	select {
	case <-ch:
	default:
		t.Fatal("超时后等待通道应关闭")
	}
}

func TestTeamTaskResultPagingAndLimits(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "长结果", "x", "", true, []string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	if !task.ReadOnly || !task.Managed || len(task.WriteSet) != 1 {
		t.Fatalf("写集/只读标志不对: %+v", task)
	}
	s := a.SessionByID(task.SessionID)
	a.BotTurnDone(member.ID, lastTurnID(s), strings.Repeat("结", 7000))
	text, next, status, err := a.TeamTaskResult(tm.ID, task.ID, 0, 100)
	if err != nil || len([]rune(text)) != 100 || next != 100 || status != TeamTaskDone {
		t.Fatalf("分页不对: len=%d next=%d status=%s err=%v", len([]rune(text)), next, status, err)
	}
	if _, _, _, err := a.TeamTaskResult(tm.ID+1, task.ID, 0, 100); err == nil {
		t.Fatal("别的项目组不能读任务结果")
	}
}

// TestTeamTaskAssignRequiresNumericMemberID 守住 app 层也只按数字 botId 找目标：
// 0、未知 id 都不会经过名字解析，成员名不能再作为派单目标。
func TestTeamTaskAssignRequiresNumericMemberID(t *testing.T) {
	a, leader, _, tm := teamTaskFixture(t)
	for _, target := range []int{0, 99999, leader.ID, 3} {
		if _, err := a.TeamTaskAssign(tm.ID, leader.ID, target, "目标校验", "x", "", false, nil); err == nil {
			t.Fatalf("targetBotID=%d 应被拒绝", target)
		}
	}
}
