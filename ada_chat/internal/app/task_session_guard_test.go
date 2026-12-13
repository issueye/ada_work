package app

import (
	"strings"
	"testing"

	"ada_chat/internal/bus"
)

// guardedSessionFixture 给成员(小B)派一个进行中的 copy 任务:它的任务会话是名下
// 最新的一条。各条投递入口都不该把消息送进这条会话。
func guardedSessionFixture(t *testing.T) (*App, *Team, *Bot, *Bot, *TeamTask, *Session) {
	t.Helper()
	a, leader, member, tm := teamTaskFixture(t)
	a.OpenTeamChat(tm.ID)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	taskSession := a.SessionByID(task.SessionID)
	if taskSession == nil || taskSession.TaskID == 0 {
		t.Fatal("任务会话应存在且带 TaskID")
	}
	// 任务会话是前插的:不设防的话它就是「小B 最近一条会话」。
	if a.Sessions[0].ID != taskSession.ID {
		t.Fatal("夹具不对: 任务会话应排在最前")
	}
	return a, tm, leader, member, task, taskSession
}

// 任务会话只读:用户输入进不去,别的机器人的消息也不能进。
func taskSessionUntouched(t *testing.T, s *Session) {
	t.Helper()
	if len(s.Queue) != 0 {
		t.Fatalf("消息排进了任务会话: %v", s.Queue)
	}
	for _, m := range s.Messages {
		if m.Role == RoleUser && strings.Contains(m.Text, "顺便") {
			t.Fatalf("消息被注入了任务会话: %q", m.Text)
		}
	}
}

func TestBotSendSkipsTaskSession(t *testing.T) {
	a, tm, leader, member, task, taskSession := guardedSessionFixture(t)
	leaderSession := a.OpenTeamChat(tm.ID)
	res, err := a.SendBotMessage(leader.ID, leaderSession.ID, member.ID, "顺便帮我看个问题", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == taskSession.ID {
		t.Fatalf("bot_send 落进了任务会话 #%d", taskSession.ID)
	}
	got := a.SessionByID(res.SessionID)
	if got == nil || got.BotID != member.ID || got.TaskID != 0 {
		t.Fatalf("应落到成员的一条普通会话: %+v", got)
	}
	taskSessionUntouched(t, taskSession)
	_ = task
}

func TestWakeSkipsTaskSession(t *testing.T) {
	a, _, leader, member, _, taskSession := guardedSessionFixture(t)
	res, err := a.WakeBot(leader.ID, member.Name, 0, "请继续")
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == taskSession.ID {
		t.Fatalf("bot_wake 落进了任务会话 #%d", taskSession.ID)
	}
	if got := a.SessionByID(res.SessionID); got == nil || got.TaskID != 0 {
		t.Fatalf("应落到成员的一条普通会话: %+v", got)
	}
	taskSessionUntouched(t, taskSession)
}

// 点名要唤醒任务会话:明确拒绝,而不是悄悄换一个会话。
func TestWakeToTaskSessionRejected(t *testing.T) {
	a, _, leader, member, _, taskSession := guardedSessionFixture(t)
	_, err := a.WakeBot(leader.ID, member.Name, taskSession.ID, "请继续")
	if err == nil || !strings.Contains(err.Error(), "托管任务会话") {
		t.Fatalf("点名唤醒任务会话应被拒绝: %v", err)
	}
	taskSessionUntouched(t, taskSession)
}

// bot_read 是只读的:点名任务会话可以读,用来查看任务过程。
func TestBotReadToTaskSessionAllowed(t *testing.T) {
	a, _, leader, member, task, taskSession := guardedSessionFixture(t)
	res, err := a.BotRecentMessages(member.ID, taskSession.ID, 10)
	if err != nil || res.SessionID != taskSession.ID || len(res.Messages) == 0 {
		t.Fatalf("点名读任务会话应允许: %+v %v", res, err)
	}
	// 不点名时跳过任务会话:成员没有别的会话就返回空,而不是读任务的。
	res, err = a.BotRecentMessages(member.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == taskSession.ID {
		t.Fatal("不点名时不该读到任务会话")
	}
	_ = leader
	_ = task
}

// 收件箱投递同样跳过任务会话。
func TestBusInboxSkipsTaskSession(t *testing.T) {
	a, _, leader, member, _, taskSession := guardedSessionFixture(t)
	leaderSession := a.OpenTeamChat(a.Teams[0].ID)
	if _, err := a.BusPublish(leader.ID, leaderSession.ID, bus.PublishRequest{
		Topic: "bot/" + itoa(member.ID) + "/inbox", Text: "顺便帮我看个问题",
	}); err != nil {
		t.Fatal(err)
	}
	taskSessionUntouched(t, taskSession)
	found := false
	for _, s := range a.Sessions {
		if s.BotID != member.ID || s.TaskID != 0 {
			continue
		}
		for _, m := range s.Messages {
			if strings.Contains(m.Text, "顺便帮我看个问题") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("消息应落到成员的一条普通会话")
	}
}

// 点机器人打开「最近一条会话」:不掉进只读的任务会话。
func TestOpenBotChatSkipsTaskSession(t *testing.T) {
	a, _, _, member, _, taskSession := guardedSessionFixture(t)
	if !a.OpenBotChat(member.ID) {
		t.Fatal("应能打开机器人")
	}
	if a.ActiveID == taskSession.ID {
		t.Fatalf("点机器人打开了任务会话 #%d", taskSession.ID)
	}
	if got := a.Current(); got == nil || got.TaskID != 0 || got.BotID != member.ID {
		t.Fatalf("应打开或新建一条普通会话: %+v", got)
	}
}

// 成员升为 leader 时,他名下最新的会话可能是一条任务会话:不能把它当成 leader 主会话。
func TestTeamChatSkipsTaskSessionOfNewLeader(t *testing.T) {
	a, tm, _, member, task, taskSession := guardedSessionFixture(t)
	if err := a.SetTeamLeader(tm.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	s := a.OpenTeamChat(tm.ID)
	if s == nil || s.ID == taskSession.ID {
		t.Fatalf("leader 主会话不该是任务会话: %+v", s)
	}
	if s.BotID != member.ID || s.TaskID != 0 || tm.SessionID != s.ID {
		t.Fatalf("应为新 leader 建一条普通会话并缓存: %+v team=%d", s, tm.SessionID)
	}
	_ = task
}
