package app

// bot_add 可以指定项目组:给了 team 就在组里建,成员身份先于进程启动写好。
// 只有该组的 leader 能这样建——成员名单归 leader 管,别人不能替它扩编。

import (
	"path/filepath"
	"strings"
	"testing"
)

// teamAddApp 造一个项目组:发起方是 leader,另有一名普通成员。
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
		Name: "处方流转项目组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	return a, team
}

// TestAddBotByOpsJoinsTeam 守住主路径:leader 给了 team 就进组,身份与工作目录都按组来。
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
	// 角色:发起方是 leader,新成员是普通成员。
	if role := a.TeamByID(team.ID).MemberRole(bot.ID); role != TeamRoleMember {
		t.Fatalf("应入组为普通成员,得到 %q", role)
	}
}

// TestAddBotByOpsTeamRequiresLeader 守住扩编权:普通成员和组外机器人不能替 leader 往组里加人。
func TestAddBotByOpsTeamRequiresLeader(t *testing.T) {
	a, team := teamAddApp(t)
	a.Bots = append(a.Bots, &Bot{ID: 3, Name: "组外机器人", Workspace: t.TempDir(), Permission: PermissionFull})
	before := len(a.Bots)
	for _, from := range []int{2, 3} {
		_, err := a.AddBotByOps(from, BotCreateInput{Name: "新组员", Team: team.Name})
		if err == nil || !strings.Contains(err.Error(), "leader 能添加成员") {
			t.Fatalf("机器人 %d 不是 leader,应被拒绝,实际 %v", from, err)
		}
	}
	if len(a.Bots) != before {
		t.Fatal("被拒绝时不该留下半个机器人")
	}
}

// TestAddBotByOpsTeamEmptyRejected 守住空组:没有 leader 就没人能替它扩编,
// 第一名成员由用户在界面里创建。
func TestAddBotByOpsTeamEmptyRejected(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull}}}
	a.nextID = 10
	team, err := a.CreateTeam(TeamInput{Name: "空组", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.AddBotByOps(1, BotCreateInput{Name: "第一个", Team: "空组"})
	if err == nil || !strings.Contains(err.Error(), "还没有 leader") {
		t.Fatalf("空组应报「还没有 leader」,实际 %v", err)
	}
	if len(a.Bots) != 1 {
		t.Fatal("被拒绝时不该留下半个机器人")
	}
	if got := a.TeamByID(team.ID); got.LeaderID != 0 || len(got.Members) != 0 {
		t.Fatalf("空组应保持原样: %+v", got)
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
	if _, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	}); err != nil {
		t.Fatal(err)
	}
	_, err := a.AddBotByOps(1, BotCreateInput{
		Name: "越权组员", Team: "组", Permission: PermissionFull,
	})
	if err == nil || !strings.Contains(err.Error(), "不能高于") {
		t.Fatalf("组员的权限也不能高于发起方,实际 %v", err)
	}
}

// TestAddBotByOpsTeamMemberCap 守住成员上限:组满时明确报错且不建机器人。
func TestAddBotByOpsTeamMemberCap(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "发起方", Workspace: t.TempDir(), Permission: PermissionFull}},
	}
	a.nextID = 10
	team, err := a.CreateTeam(TeamInput{
		Name: "满组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 发起方自己是 leader;再塞到上限,避免依赖上限的具体数值。
	for i := 0; i < MaxTeamMembers-1; i++ {
		b, err := a.newBot(Bot{Name: "成员" + string(rune('A'+i)), Workspace: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		a.attachTeamMember(team, b.ID)
	}
	before := len(a.Bots)
	_, err = a.AddBotByOps(1, BotCreateInput{Name: "挤不进去", Team: "满组"})
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("组满时应收敛为错误,实际 %v", err)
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
