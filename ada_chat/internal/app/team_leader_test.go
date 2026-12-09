package app

// 换 leader 之后,项目组的 leader 会话必须跟着换。
//
// 故障现象(界面):在「编辑项目组」里把 leader 从「通用助手」改成「项目经理」,
// 保存成功,但聊天头部仍显示「通用助手」。
//
// 原因是两处叠加:
//   - SetTeamLeader 只改 LeaderID 与成员角色,没动 t.SessionID;
//   - OpenTeamChat 只要缓存的会话没归档就复用,不校验它的 BotID 是否还是当前 leader。
//
// 现在把它写成一条不变量:项目组缓存的 leader 会话必须属于当前 leader。

import (
	"testing"
)

// newLeaderTeam 造一个两人项目组,leader 是 bot1。
func newLeaderTeam(t *testing.T) *App {
	t.Helper()
	a := &App{
		Bots: []*Bot{
			{ID: 1, Name: "通用助手", Workspace: t.TempDir()},
			{ID: 2, Name: "项目经理", Workspace: t.TempDir()},
		},
	}
	team, err := a.CreateTeam(TeamInput{
		Name: "处方流转项目组", Workspace: t.TempDir(), LeaderID: 1,
		Members: []int{1, 2},
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	_ = team
	return a
}

// TestTeamChatFollowsNewLeader 守住主路径:换 leader 后打开的是新 leader 的会话。
func TestTeamChatFollowsNewLeader(t *testing.T) {
	a := newLeaderTeam(t)
	team := a.Teams[0]

	s := a.OpenTeamChat(team.ID)
	if s == nil || s.BotID != 1 {
		t.Fatalf("初始 leader 会话应属于 bot1: %+v", s)
	}

	if err := a.SetTeamLeader(team.ID, 2); err != nil {
		t.Fatalf("换 leader 失败: %v", err)
	}
	if got := a.TeamByID(team.ID).LeaderID; got != 2 {
		t.Fatalf("LeaderID 未更新: %d", got)
	}

	s2 := a.OpenTeamChat(team.ID)
	if s2 == nil {
		t.Fatal("换 leader 后应能打开会话")
	}
	if s2.BotID != 2 {
		t.Fatalf("换 leader 后会话应属于 bot2(项目经理),实际 BotID=%d(%s)",
			s2.BotID, a.BotByID(s2.BotID).Name)
	}
	if a.TeamByID(team.ID).SessionID != s2.ID {
		t.Fatal("缓存的 SessionID 应指向新会话")
	}
}

// TestTeamChatReusesNewLeaderSession 守住「不重复建会话」:
// 新 leader 在组里已有会话时复用,而不是再挂一条。
func TestTeamChatReusesNewLeaderSession(t *testing.T) {
	a := newLeaderTeam(t)
	team := a.Teams[0]

	// 先给 bot2 造一条该组的会话(他先前以成员身份聊过)。
	mine := &Session{
		ID: a.id(), Title: "项目经理的组内会话", BotID: 2, TeamID: team.ID,
		Updated: a.now(),
	}
	a.Sessions = append([]*Session{mine}, a.Sessions...)

	if err := a.SetTeamLeader(team.ID, 2); err != nil {
		t.Fatal(err)
	}
	s := a.OpenTeamChat(team.ID)
	if s == nil || s.ID != mine.ID {
		t.Fatalf("应复用新 leader 已有的组内会话,得到 %+v", s)
	}
}

// TestSetTeamLeaderClearsStaleSession 守住写路径:
// 换 leader 时立刻清掉不属于新 leader 的缓存,不等下一次打开才发现。
func TestSetTeamLeaderClearsStaleSession(t *testing.T) {
	a := newLeaderTeam(t)
	team := a.Teams[0]

	a.OpenTeamChat(team.ID)
	if a.TeamByID(team.ID).SessionID == 0 {
		t.Fatal("前提:打开后应缓存 SessionID")
	}

	if err := a.SetTeamLeader(team.ID, 2); err != nil {
		t.Fatal(err)
	}
	if got := a.TeamByID(team.ID).SessionID; got != 0 {
		t.Fatalf("旧 leader 的会话应被清出缓存,仍是 %d", got)
	}
}

// TestSetTeamLeaderKeepsMatchingSession 守住反向:
// 同一个人再次设成 leader(或本来就是他)时不该无谓丢掉缓存。
func TestSetTeamLeaderKeepsMatchingSession(t *testing.T) {
	a := newLeaderTeam(t)
	team := a.Teams[0]

	s := a.OpenTeamChat(team.ID)
	// 把 leader 设成当前 leader 本人。
	if err := a.SetTeamLeader(team.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := a.TeamByID(team.ID).SessionID; got != s.ID {
		t.Fatalf("leader 没变时不该丢缓存: want %d, got %d", s.ID, got)
	}
}
