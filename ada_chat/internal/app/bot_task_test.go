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

func botTaskFixture(t *testing.T) (*App, *Bot, *Bot, *Orchestration) {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	return a, a.Bots[0], a.Bots[1], tm
}

func TestBotTaskAssignAndDone(t *testing.T) {
	a, leader, member, tm := botTaskFixture(t)
	task, err := a.BotTaskAssign(leader.ID, member.ID, "修复登录页", "把错误码统一", "k1", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != BotTaskRunning || task.SessionID == 0 || task.BotID != member.ID {
		t.Fatalf("任务没有启动: %+v", task)
	}
	s := a.SessionByID(task.SessionID)
	if s == nil || task.LeaderID != tm.LeaderID || s.TaskID != task.ID || !strings.HasPrefix(s.Title, "任务 · 修复登录页") {
		t.Fatalf("任务会话不对: %+v", s)
	}
	if len(a.Engine.(*recordingBotEngine).sent) != 1 ||
		!strings.Contains(a.Engine.(*recordingBotEngine).sent[0], "【编排任务】") {
		t.Fatalf("派发文本不对: %+v", a.Engine.(*recordingBotEngine).sent)
	}
	// 幂等键。
	again, err := a.BotTaskAssign(leader.ID, member.ID, "另一个", "x", "k1", false, nil)
	if err != nil || again.ID != task.ID {
		t.Fatalf("同 key 应返回原任务: %+v %v", again, err)
	}
	turn := lastTurnID(s)
	a.BotTurnDone(member.ID, turn, "已修复，改动 src/login.tsx")
	select {
	case <-a.BotTaskWaitChan(task.ID):
	case <-time.After(time.Second):
		t.Fatal("任务完成后等待通道应关闭")
	}
	if task.Status != BotTaskDone || !strings.Contains(task.Result, "src/login.tsx") ||
		task.EndedAt.IsZero() || task.Elapsed < 0 {
		t.Fatalf("任务完成状态不对: %+v", task)
	}
	if got := a.BotTaskCounts(tm.LeaderID)[BotTaskDone]; got != 1 {
		t.Fatalf("任务计数不对: %+v", a.BotTaskCounts(tm.LeaderID))
	}
	raw, err := os.ReadFile(filepath.Join(a.BotTaskDir(tm.LeaderID, task.ID), "result.md"))
	if err != nil || !strings.Contains(string(raw), "src/login.tsx") {
		t.Fatalf("result.md 未落盘: %v %s", err, raw)
	}
}

// TestBotTaskEmptyResultFails 守住「空结果不算成功」：任务显示 done 但正文为空
// 会让 leader 误以为拿到了结论；结束时的任务会话总线订阅也应被回收。
func TestBotTaskEmptyResultFails(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	task, err := a.BotTaskAssign(leader.ID, member.ID, "空结果任务", "x", "", false, nil)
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
	if task.Status != BotTaskFailed || !strings.Contains(task.Error, "empty-result") {
		t.Fatalf("空结果应判失败: %+v", task)
	}
	if task.Result != "" {
		t.Fatalf("空结果不应有正文: %+v", task)
	}
	if list := a.BusList(member.ID, s.ID); len(list.Subscriptions) != 0 {
		t.Fatalf("任务结束后应回收总线订阅: %+v", list.Subscriptions)
	}
}

func TestBotTaskQueueFailureAndCancel(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	first, err := a.BotTaskAssign(leader.ID, member.ID, "任务一", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Bots[1].restartPending = true
	second, err := a.BotTaskAssign(leader.ID, member.ID, "任务二", "y", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != BotTaskQueued || second.SessionID != 0 {
		t.Fatalf("第二个任务应排队: %+v", second)
	}
	// 第一个失败后，第二个自动开始。
	a.BotTurnFailed(member.ID, lastTurnID(a.SessionByID(first.SessionID)), "连接中断")
	if first.Status != BotTaskFailed || !strings.Contains(first.Error, "连接中断") {
		t.Fatalf("失败状态不对: %+v", first)
	}
	if second.Status != BotTaskRunning || second.SessionID == 0 {
		t.Fatalf("队列没有继续: %+v", second)
	}
	// 取消运行中的第二个。
	if _, err := a.CancelBotTask(leader.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if second.Status != BotTaskCanceled {
		t.Fatalf("取消状态不对: %+v", second)
	}
	// 普通成员不能取消别人的任务。
	third, err := a.BotTaskAssign(leader.ID, member.ID, "任务三", "z", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CancelBotTask(member.ID, third.ID); err != nil {
		t.Fatalf("执行者应能取消自己的任务: %v", err)
	}
}

func TestBotTaskAsyncCompletionNotifiesLeader(t *testing.T) {
	a, leader, member, tm := botTaskFixture(t)
	a.OpenLeaderChat(tm.LeaderID)
	leaderSession := a.Current()
	task, err := a.BotTaskAssign(leader.ID, member.ID, "异步任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.SetBotTaskOrigin(task.ID, leader.ID, leaderSession.ID)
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

func TestBotTaskTimeoutSweep(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	task, err := a.BotTaskAssign(leader.ID, member.ID, "超时", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	task.TimeoutAt = time.Now().Add(-time.Second)
	ch := a.BotTaskWaitChan(task.ID)
	a.sweepBotTaskTimeouts(time.Now())
	if task.Status != BotTaskTimeout || !strings.Contains(task.Error, "30 分钟") {
		t.Fatalf("超时状态不对: %+v", task)
	}
	select {
	case <-ch:
	default:
		t.Fatal("超时后等待通道应关闭")
	}
}

func TestBotTaskResultPagingAndLimits(t *testing.T) {
	a, leader, member, tm := botTaskFixture(t)
	task, err := a.BotTaskAssign(leader.ID, member.ID, "长结果", "x", "", true, []string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	if !task.ReadOnly || !task.Managed || len(task.WriteSet) != 1 {
		t.Fatalf("写集/只读标志不对: %+v", task)
	}
	s := a.SessionByID(task.SessionID)
	a.BotTurnDone(member.ID, lastTurnID(s), strings.Repeat("结", 7000))
	text, next, status, err := a.BotTaskResult(tm.LeaderID, task.ID, 0, 100)
	if err != nil || len([]rune(text)) != 100 || next != 100 || status != BotTaskDone {
		t.Fatalf("分页不对: len=%d next=%d status=%s err=%v", len([]rune(text)), next, status, err)
	}
	if _, _, _, err := a.BotTaskResult(tm.LeaderID+1, task.ID, 0, 100); err == nil {
		t.Fatal("别的编排不能读任务结果")
	}
}

// TestBotTaskAssignRequiresNumericMemberID 守住 app 层也只按数字 botId 找目标：
// 0、未知 id 都不会经过名字解析，成员名不能再作为派单目标。
func TestBotTaskAssignRequiresNumericMemberID(t *testing.T) {
	a, leader, _, _ := botTaskFixture(t)
	for _, target := range []int{0, 99999, leader.ID, 3} {
		if _, err := a.BotTaskAssign(leader.ID, target, "目标校验", "x", "", false, nil); err == nil {
			t.Fatalf("targetBotID=%d 应被拒绝", target)
		}
	}
}

// 批C:BotTask 可选 briefRefs 透传——落盘、成员 prompt 呈现、
// 大写去重;形态不对报错不建任务(不静默丢弃)。
func TestBotTaskAssignBriefRefs(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	// leader 契约在案:briefRefs 对照它校验(评审低 12)。
	a.Sessions = append(a.Sessions, &Session{ID: 900, BotID: leader.ID, Messages: []*Message{
		{ID: 901, Role: RoleAssistant, Brief: &TaskBrief{
			Deliverables: []BriefItem{{ID: "D1", Text: "交付"}},
			Acceptance:   []BriefItem{{ID: "A1", Text: "验收"}},
		}},
	}})
	task, err := a.BotTaskAssignFull(leader.ID, member.ID, "修登录页", "统一错误码", "", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"a1", "D1", "A1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(task.BriefRefs) != 2 || task.BriefRefs[0] != "A1" || task.BriefRefs[1] != "D1" {
		t.Fatalf("briefRefs 应大写去重落盘: %v", task.BriefRefs)
	}
	sent := a.Engine.(*recordingBotEngine).sent
	if len(sent) != 1 || !strings.Contains(sent[0], "关联契约条目：A1、D1") {
		t.Fatalf("成员 prompt 应呈现契约条目: %v", sent)
	}
	before := len(a.Tasks)
	if _, err := a.BotTaskAssignFull(leader.ID, member.ID, "坏引用", "x", "", false, nil,
		BotTaskAssignOptions{OriginSessionID: 900, BriefRefs: []string{"bogus"}}); err == nil ||
		!strings.Contains(err.Error(), "briefRefs") {
		t.Fatalf("形态不对的 briefRefs 应报错: %v", err)
	}
	if len(a.Tasks) != before {
		t.Fatal("briefRefs 非法不应建任务")
	}
	// 不带 briefRefs 的旧入口照常,字段为空。
	plain, err := a.BotTaskAssign(leader.ID, member.ID, "普通任务", "x", "", false, nil)
	if err != nil || len(plain.BriefRefs) != 0 {
		t.Fatalf("旧入口兼容: %+v %v", plain, err)
	}
}
