package app

import (
	"strings"
	"testing"
	"time"
)

type stopCancelEngine struct {
	recordingBotEngine
	cancels []int
}

func (e *stopCancelEngine) Cancel(_ int, turn int) error {
	e.cancels = append(e.cancels, turn)
	return nil
}

// runningMemberSession 在成员名下造一条正在生成的普通会话（不经过任务调度）。
func runningMemberSession(t *testing.T, a *App, botID int, text string) (*Session, int) {
	t.Helper()
	s, err := a.NewBotSession(botID)
	if err != nil {
		t.Fatal(err)
	}
	turn := a.id()
	s.Messages = []*Message{{ID: turn, Role: RoleAssistant, Text: text, Streaming: true, At: a.now()}}
	s.Preview = text
	s.Updated = a.now()
	return s, turn
}

// TestTeamStopSessionOnlyLeaderCanStopMemberSession 守住 leader 权限、停止当前回合、
// 清掉排队消息并通知引擎取消这一轮。
func TestTeamStopSessionOnlyLeaderCanStopMemberSession(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	eng := &stopCancelEngine{}
	a.Engine = eng
	s, turn := runningMemberSession(t, a, member.ID, "还在输出")
	s.Queue = []string{"下一条"}

	if _, err := a.TeamStopSession(tm.ID, member.ID, leader.ID, 0, ""); err == nil {
		t.Fatal("普通成员不能扮演 leader 停止别人的会话")
	}
	if _, err := a.TeamStopSession(tm.ID, leader.ID, leader.ID, 0, ""); err == nil {
		t.Fatal("leader 不能用这个工具停止自己的会话")
	}
	if len(eng.cancels) != 0 || !s.Running() {
		t.Fatal("被拒绝的调用不能影响正在生成的回合")
	}

	out, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, 0, "测试停止")
	if err != nil {
		t.Fatalf("leader 停止成员会话失败: %v", err)
	}
	if out.BotID != member.ID || out.BotName != member.Name || out.SessionID != s.ID || out.TaskID != 0 {
		t.Fatalf("停止结果不对: %+v", out)
	}
	if s.Running() {
		t.Fatal("停止后会话不应再是生成中")
	}
	if got := s.Messages[len(s.Messages)-1].Text; !strings.Contains(got, "已停止生成") {
		t.Fatalf("消息应标注已停止: %q", got)
	}
	if s.Queue != nil {
		t.Fatalf("停止后排队消息应清空: %v", s.Queue)
	}
	if len(eng.cancels) != 1 || eng.cancels[0] != turn {
		t.Fatalf("应只向引擎取消这一轮: %v", eng.cancels)
	}
	if _, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, 0, ""); err == nil ||
		!strings.Contains(err.Error(), "没有正在生成") {
		t.Fatalf("已经停止的会话再停应明确报错: %v", err)
	}
}

// TestTeamStopSessionCancelsLinkedTask 守住正在执行团队任务的会话：停止当前会话后，
// 任务也必须收尾为 canceled，不能留下永远 running 的幽灵任务。
func TestTeamStopSessionCancelsLinkedTask(t *testing.T) {
	a, leader, member, team, task, _ := steerTestTask(t)
	eng := &stopCancelEngine{}
	a.Engine = eng
	s := a.SessionByID(task.SessionID)
	if s == nil || !s.Running() {
		t.Fatal("夹具应有正在生成的任务会话")
	}
	out, err := a.TeamStopSession(team.ID, leader.ID, member.ID, 0, "leader 叫停")
	if err != nil {
		t.Fatalf("停止任务会话失败: %v", err)
	}
	if out.TaskID != task.ID || out.TaskStatus != TeamTaskCanceled {
		t.Fatalf("停止结果应带上取消的任务: %+v", out)
	}
	after := a.TeamTaskByID(task.ID)
	if after == nil || after.Status != TeamTaskCanceled {
		t.Fatalf("关联任务应取消: %+v", after)
	}
	if after.Error != "leader 叫停" || after.EndedAt.IsZero() {
		t.Fatalf("取消原因/结束时间未落: %+v", after)
	}
	if s.Running() || !strings.Contains(s.Messages[len(s.Messages)-1].Text, "已停止生成") {
		t.Fatalf("任务会话的当前回合没有停下: %+v", s.Messages[len(s.Messages)-1])
	}
	if len(eng.cancels) != 1 {
		t.Fatalf("取消应只通知引擎一次: %v", eng.cancels)
	}
	select {
	case <-a.TeamTaskWaitChan(task.ID):
	default:
		t.Fatal("取消后应关闭等待通道")
	}
}

// TestTeamStopSessionExplicitSession 守住 targetSessionId：只能指目标成员自己的会话，
// 非活动/不属于成员的 id 都应明确拒绝。
func TestTeamStopSessionExplicitSession(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	a.Engine = &stopCancelEngine{}
	s, _ := runningMemberSession(t, a, member.ID, "普通会话")
	other, _ := runningMemberSession(t, a, leader.ID, "别人的")

	if _, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, other.ID, ""); err == nil {
		t.Fatal("不能停止不属于目标成员的会话")
	}
	if _, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, 999999, ""); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	out, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, s.ID, "")
	if err != nil || out.SessionID != s.ID {
		t.Fatalf("显式 targetSessionId 应停止它: %+v %v", out, err)
	}
	if other.Running() == false {
		t.Fatal("不能误停别人的会话")
	}

	idle := &Session{ID: a.id(), BotID: member.ID, Title: "空闲", Updated: time.Now()}
	a.Sessions = append(a.Sessions, idle)
	if _, err := a.TeamStopSession(tm.ID, leader.ID, member.ID, idle.ID, ""); err == nil {
		t.Fatal("没有在生成的会话应拒绝")
	}
}
