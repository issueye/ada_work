package app

// bot_add 可以指定项目组:给了 team 就在组里建,成员身份先于进程启动写好。

import (
	"path/filepath"
	"testing"
)

// teamAddApp 造一个发起方机器人 + 一个有两名成员的项目组。
func teamAddApp(t *testing.T) (*App, *Team) {
	t.Helper()
	a := &App{
		Bots: []*Bot{
			{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull},
			{ID: 2, Name: "老成员", Workspace: t.TempDir()},
		},
	}
	a.nextID = 10
	team, err := a.CreateTeam(TeamInput{
		Name: "处方流转项目组", Workspace: t.TempDir(), LeaderID: 2, Members: []int{2},
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	return a, team
}

// TestAddBotByOpsJoinsTeam 守住主路径:给了 team 就进组,身份与工作目录都按组来。
func TestAddBotByOpsJoinsTeam(t *testing.T) {
	a, team := teamAddApp(t)

	info, err := a.AddBotByOps(1, BotCreateInput{Name: "新组员", Team: "处方流转项目组"})
	if err != nil {
		t.Fatalf("建组员失败: %v", err)
	}
	if info.Team != team.Name {
		t.Fatalf("结果应回报所属项目组,得到 %q", info.Team)
	}
	bot := a.BotByID(info.ID)
	if bot == nil {
		t.Fatal("机器人应已创建")
	}
	if bot.TeamID != team.ID {
		t.Fatalf("机器人应属于项目组 %d,实际 TeamID=%d", team.ID, bot.TeamID)
	}
	if !a.TeamByID(team.ID).HasMember(bot.ID) {
		t.Fatal("应成为项目组成员")
	}
	// 成员的实际工作目录是组基准工作区,不是自己那个。
	if got := a.EffectiveWorkspace(bot); got != team.Workspace {
		t.Fatalf("组员工作目录应为组基准 %q,得到 %q", team.Workspace, got)
	}
	if info.Workspace != team.Workspace {
		t.Fatalf("结果里的 workspace 也应报组基准,得到 %q", info.Workspace)
	}
	// 角色:组里已有 leader,新成员是普通成员。
	if role := a.TeamByID(team.ID).MemberRole(bot.ID); role != TeamRoleMember {
		t.Fatalf("应入组为普通成员,得到 %q", role)
	}
}

// TestAddBotByOpsTeamLeaderWhenEmpty 守住空组:第一个进组的人自动成为 leader。
func TestAddBotByOpsTeamLeaderWhenEmpty(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull}}}
	a.nextID = 10
	team, err := a.CreateTeam(TeamInput{Name: "空组", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "第一个", Team: "空组"})
	if err != nil {
		t.Fatalf("空组建成员失败: %v", err)
	}
	if got := a.TeamByID(team.ID).LeaderID; got != info.ID {
		t.Fatalf("空组第一个成员应成为 leader,得到 %d", got)
	}
	if role := a.TeamByID(team.ID).MemberRole(info.ID); role != TeamRoleLeader {
		t.Fatalf("角色应为 leader,得到 %q", role)
	}
}

// TestAddBotByOpsTeamUnknown 守住未知项目组:明确报错,不静默降级成普通机器人。
func TestAddBotByOpsTeamUnknown(t *testing.T) {
	a, _ := teamAddApp(t)
	before := len(a.Bots)
	if _, err := a.AddBotByOps(1, BotCreateInput{Name: "想进组", Team: "不存在的组"}); err == nil {
		t.Fatal("未知项目组应报错")
	}
	if len(a.Bots) != before {
		t.Fatal("失败时不该留下半个机器人")
	}
}

// TestAddBotByOpsTeamRejectsConflictingWorkspace 守住「不默默忽略 workspace」:
// 组员的工作目录由组决定,另给了不同的目录要明说。
func TestAddBotByOpsTeamRejectsConflictingWorkspace(t *testing.T) {
	a, team := teamAddApp(t)
	other := t.TempDir()
	_, err := a.AddBotByOps(1, BotCreateInput{
		Name: "带目录的组员", Team: team.Name, Workspace: other,
	})
	if err == nil {
		t.Fatal("给了与组基准不同的 workspace 应报错,而不是默默忽略")
	}
	// 与组基准一致时允许(模型可能照抄 team_info 里的路径)。
	if _, err := a.AddBotByOps(1, BotCreateInput{
		Name: "目录一致", Team: team.Name, Workspace: team.Workspace,
	}); err != nil {
		t.Fatalf("与组基准一致的 workspace 应允许: %v", err)
	}
}

// TestAddBotByOpsTeamHonorsPermissionCeiling 守住门禁不被 team 参数绕过。
func TestAddBotByOpsTeamHonorsPermissionCeiling(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "只读发起方", Workspace: t.TempDir(), Permission: PermissionReadOnly}},
	}
	a.nextID = 10
	if _, err := a.CreateTeam(TeamInput{Name: "组", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddBotByOps(1, BotCreateInput{
		Name: "越权组员", Team: "组", Permission: PermissionFull,
	}); err == nil {
		t.Fatal("组员的权限也不能高于发起方")
	}
}

// TestAddBotByOpsTeamMemberCap 守住成员上限:组满时明确报错且不建机器人。
func TestAddBotByOpsTeamMemberCap(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull}},
	}
	a.nextID = 10
	team, err := a.CreateTeam(TeamInput{Name: "满组", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// 直接塞满成员,避免依赖上限的具体数值。
	for i := 0; i < MaxTeamMembers; i++ {
		b, err := a.newBot(Bot{Name: "成员" + string(rune('A'+i)), Workspace: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		a.attachTeamMember(team, b.ID)
	}
	before := len(a.Bots)
	if _, err := a.AddBotByOps(1, BotCreateInput{Name: "挤不进去", Team: "满组"}); err == nil {
		t.Fatal("组满时应收敛为错误")
	}
	if len(a.Bots) != before {
		t.Fatal("组满失败时不该留下半个机器人")
	}
}

// TestAddBotByOpsPlainStillWorks 守住向后兼容:不给 team 仍是普通机器人。
func TestAddBotByOpsPlainStillWorks(t *testing.T) {
	a, _ := teamAddApp(t)
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "普通机器人", Workspace: filepath.Join(t.TempDir())})
	if err != nil {
		t.Fatalf("普通机器人不该受影响: %v", err)
	}
	if info.Team != "" {
		t.Fatalf("普通机器人不该报项目组,得到 %q", info.Team)
	}
	if a.BotByID(info.ID).TeamID != 0 {
		t.Fatal("普通机器人不该有 TeamID")
	}
}
