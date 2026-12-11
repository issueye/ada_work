package app

// 删除机器人时把它从项目组里摘掉:侧栏的「N 人」与实际画出来的组员必须一致。
// 撤销(移除后的「撤销」)要按原角色放回去,包括 leader 位。

import (
	"path/filepath"
	"testing"
)

func TestDeleteBotDetachesFromTeam(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := New()
	leader, err := a.AddBot(Bot{Name: "甲", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	member, err := a.AddBot(Bot{Name: "乙", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(),
		LeaderID: leader.ID, Members: []int{member.ID},
	})
	if err != nil {
		t.Fatalf("建项目组失败: %v", err)
	}

	// 删掉普通成员:组里只剩 leader,人数跟着降。
	rem, ok := a.DeleteBot(member.ID)
	if !ok {
		t.Fatal("移除失败")
	}
	if rem.TeamID != team.ID || rem.TeamRole != TeamRoleMember {
		t.Fatalf("移除现场应记下项目组归属: %+v", rem)
	}
	if len(team.Members) != 1 || team.Members[0].BotID != leader.ID || team.LeaderID != leader.ID {
		t.Fatalf("删掉成员后组里应只剩 leader: %+v", team.Members)
	}

	// 撤销:成员回到原来的位置与角色。
	a.RestoreBot(rem)
	if team.MemberRole(member.ID) != TeamRoleMember || len(team.Members) != 2 {
		t.Fatalf("撤销后成员应回到组里: %+v", team.Members)
	}

	// 删掉 leader:leader 顺延给剩下的成员,缓存的 leader 会话作废。
	a.DeleteBot(leader.ID)
	if team.LeaderID != member.ID {
		t.Fatalf("leader 应顺延给剩下的成员,得到 %d", team.LeaderID)
	}
	if team.MemberRole(member.ID) != TeamRoleLeader {
		t.Fatalf("顺延上来的成员角色应变成 leader: %+v", team.Members)
	}
	if team.SessionID != 0 {
		t.Fatalf("leader 换人后缓存的 leader 会话应清掉,得到 %d", team.SessionID)
	}

	// 删掉最后一个成员:组退回空组,leader 归零,但组本身保留。
	a.DeleteBot(member.ID)
	if len(team.Members) != 0 || team.LeaderID != 0 {
		t.Fatalf("最后一个成员删掉后应是空组: members=%+v leader=%d", team.Members, team.LeaderID)
	}
	if a.TeamByID(team.ID) == nil {
		t.Fatal("空组不该被删掉")
	}
}

// TestRestoreLeaderReclaimsTeam 撤销被删掉的 leader:夺回 leader 位,顺延上来的成员降回 member。
func TestRestoreLeaderReclaimsTeam(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := New()
	leader, err := a.AddBot(Bot{Name: "甲", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	member, err := a.AddBot(Bot{Name: "乙", Workspace: dir})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(),
		LeaderID: leader.ID, Members: []int{member.ID},
	})
	if err != nil {
		t.Fatalf("建项目组失败: %v", err)
	}

	rem, ok := a.DeleteBot(leader.ID)
	if !ok {
		t.Fatal("移除失败")
	}
	if team.LeaderID != member.ID {
		t.Fatalf("先确认 leader 已顺延,得到 %d", team.LeaderID)
	}
	a.RestoreBot(rem)
	if team.LeaderID != leader.ID {
		t.Fatalf("撤销后应夺回 leader 位,得到 %d", team.LeaderID)
	}
	if team.MemberRole(leader.ID) != TeamRoleLeader || team.MemberRole(member.ID) != TeamRoleMember {
		t.Fatalf("撤销后角色不对: %+v", team.Members)
	}
}
