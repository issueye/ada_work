package app

// 删除机器人时把它从各编排名单里摘掉;撤销按原角色放回去。
// 删 leader 时编排随机器人一起走(不再顺延),撤销后编排也回来。

import (
	"path/filepath"
	"testing"
)

func TestDeleteBotDetachesFromOrchestration(t *testing.T) {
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
	orch, err := a.SetOrchestration(leader.ID, OrchInput{Workspace: t.TempDir(), Members: []int{member.ID}, MemberRoles: map[int]string{member.ID: "程序员"}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}

	// 删掉普通成员:名单只剩 leader,移除现场记下归属与角色。
	rem, ok := a.DeleteBot(member.ID)
	if !ok {
		t.Fatal("移除失败")
	}
	if len(rem.Memberships) != 1 || rem.Memberships[0].LeaderID != leader.ID || rem.Memberships[0].Role != "程序员" {
		t.Fatalf("移除现场应记下名单归属: %+v", rem.Memberships)
	}
	if len(orch.Members) != 1 || orch.Members[0].BotID != leader.ID {
		t.Fatalf("删掉成员后名单应只剩 leader: %+v", orch.Members)
	}

	// 撤销:成员按原角色回到名单。
	a.RestoreBot(rem)
	if orch.MemberRole(member.ID) != "程序员" || len(orch.Members) != 2 {
		t.Fatalf("撤销后成员应按原角色回到名单: %+v", orch.Members)
	}

	// 删掉 leader:编排随机器人走,成员机器人本身保留、不再属于任何名单。
	remLeader, ok := a.DeleteBot(leader.ID)
	if !ok {
		t.Fatal("移除 leader 失败")
	}
	if a.OrchestrationOf(leader.ID) != nil {
		t.Fatal("leader 被删后编排不应还在")
	}
	if a.BotByID(member.ID) == nil || len(a.LeadersOf(member.ID)) != 0 {
		t.Fatal("成员机器人应保留且不在任何名单")
	}

	// 撤销 leader:编排与名单一起回来。
	a.RestoreBot(remLeader)
	orch = a.OrchestrationOf(leader.ID)
	if orch == nil || orch.MemberRole(leader.ID) != OrchRoleLeader || orch.MemberRole(member.ID) != "程序员" {
		t.Fatalf("撤销后编排应恢复: %+v", orch)
	}
}
