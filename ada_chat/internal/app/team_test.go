package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func newTeamFixture(t *testing.T, bots int) (*App, []*Bot) {
	t.Helper()
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{}
	list := make([]*Bot, 0, bots)
	id := 1
	for id <= bots {
		ws := t.TempDir()
		b := &Bot{ID: id, Name: "bot" + string(rune('a'+id-1)), Workspace: ws}
		a.Bots = append(a.Bots, b)
		list = append(list, b)
		id++
	}
	return a, list
}

func TestCreateTeamAndEffectiveWorkspace(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	ws := t.TempDir()
	team, err := a.CreateTeam(TeamInput{
		Name: "前端重构组", Workspace: ws, LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if team.ID == 0 || team.LeaderID != bots[0].ID || len(team.Members) != 2 {
		t.Fatalf("项目组字段不对: %+v", team)
	}
	if team.MemberRole(bots[0].ID) != TeamRoleLeader || team.MemberRole(bots[1].ID) != TeamRoleMember {
		t.Fatalf("角色不对: %+v", team.Members)
	}
	if !team.SharePlugins {
		t.Fatal("共享插件应默认开启")
	}
	if team.Isolation != TeamIsolationCopy {
		t.Fatalf("默认隔离模式应为 copy, got %q", team.Isolation)
	}
	if got := a.EffectiveWorkspace(bots[0]); got != ws {
		t.Fatalf("团队成员应使用团队工作区: %s", got)
	}
	clone := *bots[0]
	clone.TaskID = 12
	clone.TaskWorkspace = filepath.Join(ws, ".ada", "team", "copies", "task-12")
	if got := a.EffectiveWorkspace(&clone); got != clone.TaskWorkspace {
		t.Fatalf("任务实例应使用任务副本: %s", got)
	}
	if InstanceKey(&clone) == InstanceKey(bots[0]) {
		t.Fatal("任务实例的 InstanceKey 应带 task 维度")
	}
	if got := a.EffectiveWorkspace(bots[1]); got != ws {
		t.Fatalf("团队成员应使用团队工作区: %s", got)
	}
	if a.TeamOfBot(bots[0].ID) != team || a.TeamOfBot(3) != nil {
		t.Fatal("TeamOfBot 解析不对")
	}
}

func TestCreateTeamConstraints(t *testing.T) {
	a, bots := newTeamFixture(t, 3)
	ws := t.TempDir()
	base := TeamInput{Name: "组", Workspace: ws, LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID}}
	if _, err := a.CreateTeam(base); err != nil {
		t.Fatal(err)
	}
	// 同名
	if _, err := a.CreateTeam(base); err == nil {
		t.Fatal("同名项目组应拒绝")
	}
	// 工作区嵌套
	nested := filepath.Join(ws, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	other := TeamInput{Name: "组2", Workspace: nested, LeaderID: bots[2].ID, Members: []int{bots[2].ID}}
	if _, err := a.CreateTeam(other); err == nil {
		t.Fatal("嵌套工作区应拒绝")
	}
	// 机器人已在别的项目组
	other.Name, other.Workspace = "组3", t.TempDir()
	other.Members = []int{bots[2].ID, bots[1].ID}
	if _, err := a.CreateTeam(other); err == nil {
		t.Fatal("成员已在其它项目组应拒绝")
	}
	// 成员不存在
	other.Members = []int{bots[2].ID, 99}
	other.Name = "组4"
	if _, err := a.CreateTeam(other); err == nil {
		t.Fatal("不存在的成员应拒绝")
	}
	// 名字空
	if _, err := a.CreateTeam(TeamInput{Workspace: t.TempDir(), LeaderID: bots[2].ID, Members: []int{bots[2].ID}}); err == nil {
		t.Fatal("空名字应拒绝")
	}
}

func TestTeamMembershipAndLeaderTransfer(t *testing.T) {
	a, bots := newTeamFixture(t, 3)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.AddTeamMember(team.ID, bots[2].ID); err != nil {
		t.Fatal(err)
	}
	if !team.HasMember(bots[2].ID) || len(team.Members) != 3 {
		t.Fatalf("添加成员失败: %+v", team.Members)
	}
	if err := a.AddTeamMember(team.ID, bots[2].ID); err == nil {
		t.Fatal("重复加入应拒绝")
	}
	if err := a.RemoveTeamMember(team.ID, bots[0].ID); err == nil {
		t.Fatal("不能直接移出 leader")
	}
	if err := a.SetTeamLeader(team.ID, bots[2].ID); err != nil {
		t.Fatal(err)
	}
	if team.LeaderID != bots[2].ID || team.MemberRole(bots[2].ID) != TeamRoleLeader ||
		team.MemberRole(bots[0].ID) != TeamRoleMember {
		t.Fatalf("转移 leader 后角色不对: %+v", team.Members)
	}
	if err := a.RemoveTeamMember(team.ID, bots[0].ID); err != nil {
		t.Fatal(err)
	}
	if team.HasMember(bots[0].ID) || a.TeamOfBot(bots[0].ID) != nil {
		t.Fatal("移出后不应还属于项目组")
	}
}

func TestTeamStateRoundTrip(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, state)
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID}, Isolation: TeamIsolationShared,
		SharePlugins: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	b := &App{}
	b.restore()
	if len(b.Teams) != 1 {
		t.Fatalf("恢复项目组失败: %+v", b.Teams)
	}
	got := b.Teams[0]
	if got.ID != team.ID || got.Name != team.Name || got.Workspace != team.Workspace {
		t.Fatalf("项目组字段丢失: %+v", got)
	}
	if got.LeaderID != bots[0].ID || len(got.Members) != 2 {
		t.Fatalf("成员丢失: %+v", got.Members)
	}
	if got.Isolation != TeamIsolationShared || got.SharePlugins {
		t.Fatalf("设置丢失: %+v", got)
	}
	if b.TeamOfBot(bots[1].ID) == nil {
		t.Fatal("恢复后 TeamOfBot 失败")
	}
}

func TestDeleteTeamCleansTasksAndSessions(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := a.OpenTeamChat(team.ID)
	a.Tasks = append(a.Tasks, &TeamTask{
		ID: 77, TeamID: team.ID, BotID: bots[1].ID, SessionID: s.ID,
		Title: "任务", Status: TeamTaskDone, wait: make(chan struct{}),
	})
	if err := a.DeleteTeam(team.ID); err != nil {
		t.Fatal(err)
	}
	if len(a.Teams) != 0 || len(a.Tasks) != 0 || len(a.Sessions) != 0 {
		t.Fatalf("删除清理不完整: teams=%d tasks=%d sessions=%d", len(a.Teams), len(a.Tasks), len(a.Sessions))
	}
	if a.ActiveID != 0 || a.BotByID(bots[0].ID).TeamID != 0 {
		t.Fatalf("active/teamId 没清理: active=%d bot=%+v", a.ActiveID, bots[0])
	}
}

func TestTeamPreamble(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := a.OpenTeamChat(team.ID)
	if s == nil {
		t.Fatal("leader 会话没有创建")
	}
	p := a.TeamPreambleFor(s.ID)
	if !strings.Contains(p, "你是 leader") || !strings.Contains(p, bots[1].Name) ||
		!strings.Contains(p, team.Workspace) || !strings.Contains(p, "基准工作区") {
		t.Fatalf("leader 前置说明不对:\n%s", p)
	}
	if !strings.Contains(p, "不要亲自改代码") || !strings.Contains(p, "team_progress") ||
		!strings.Contains(p, "team_steer") || !strings.Contains(p, "team_stop_session") ||
		!strings.Contains(p, "branchFromSessionId") || !strings.Contains(p, "监控执行") {
		t.Fatalf("leader 说明应明确只协调+监控纠偏职责:\n%s", p)
	}
	member := &Session{ID: 99, BotID: bots[1].ID, TeamID: team.ID}
	a.Sessions = append(a.Sessions, member)
	pm := a.TeamPreambleFor(member.ID)
	if !strings.Contains(pm, "你是成员") || strings.Contains(pm, "你是 leader") {
		t.Fatalf("成员前置说明不对:\n%s", pm)
	}
	if !strings.Contains(pm, "leader 提示/警告") {
		t.Fatalf("成员说明应要求收到 leader 提示/警告后纠正:\n%s", pm)
	}
	// 非团队会话为空。
	if got := a.TeamPreambleFor(-1); got != "" {
		t.Fatalf("未知会话不应有前置说明: %q", got)
	}
}

func TestCreateEmptyTeamThenFirstMemberBecomesLeader(t *testing.T) {
	a, _ := newTeamFixture(t, 0)
	ws := t.TempDir()
	team, err := a.CreateTeam(TeamInput{Name: "空组", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	if len(team.Members) != 0 || team.LeaderID != 0 {
		t.Fatalf("先建组应得到空组: %+v", team)
	}
	// 空组没有 leader，也就没有可开的 leader 会话。
	if s := a.OpenTeamChat(team.ID); s != nil {
		t.Fatalf("空组不应创建会话: %+v", s)
	}

	first, err := a.CreateTeamMember(team.ID, Bot{Name: "小A", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	if team.LeaderID != first.ID || team.MemberRole(first.ID) != TeamRoleLeader {
		t.Fatalf("第一个组员应自动成为 leader: %+v", team)
	}
	if a.TeamOfBot(first.ID) != team || first.TeamID != team.ID {
		t.Fatalf("组员身份没写进机器人: %+v", first)
	}
	if got := a.EffectiveWorkspace(first); got != ws {
		t.Fatalf("组员应使用项目组工作区: %s", got)
	}

	second, err := a.CreateTeamMember(team.ID, Bot{Name: "小B", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	if team.MemberRole(second.ID) != TeamRoleMember {
		t.Fatalf("后加入的组员应是普通成员: %+v", team.Members)
	}
	if s := a.OpenTeamChat(team.ID); s == nil || s.BotID != first.ID {
		t.Fatalf("leader 会话应挂在第一个组员上: %+v", s)
	}
}

func TestEmptyTeamSurvivesRestore(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, state)
	a, _ := newTeamFixture(t, 0)
	ws := t.TempDir()
	team, err := a.CreateTeam(TeamInput{Name: "空组", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}

	b := &App{}
	b.restore()
	if len(b.Teams) != 1 {
		t.Fatalf("空组重启后不应消失: %+v", b.Teams)
	}
	got := b.Teams[0]
	if got.ID != team.ID || len(got.Members) != 0 || got.LeaderID != 0 {
		t.Fatalf("空组字段不对: %+v", got)
	}
	// 恢复后仍然按同一规则补 leader。
	bot, err := b.CreateTeamMember(got.ID, Bot{Name: "小A", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	if got.LeaderID != bot.ID || got.MemberRole(bot.ID) != TeamRoleLeader {
		t.Fatalf("恢复后的空组第一个组员应成为 leader: %+v", got)
	}
}

func TestCreateTeamWithMembersRequiresLeader(t *testing.T) {
	a, bots := newTeamFixture(t, 1)
	if _, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), Members: []int{bots[0].ID},
	}); err == nil {
		t.Fatal("给了成员却没给 leader 应拒绝")
	}
}

func boolPtr(v bool) *bool { return &v }

// TestTeamHomePathCustom 守住「项目组自己本身的路径」:可以指定,留空按 id 落在数据目录下,
// 目录必须存在且不能与别的组共用;改/清空都生效。
func TestTeamHomePathCustom(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a, bots := newTeamFixture(t, 1)
	home := t.TempDir()
	team, err := a.CreateTeam(TeamInput{Name: "有家", Workspace: t.TempDir(), Home: home})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	if team.Home != home || a.TeamHome(team.ID) != home {
		t.Fatalf("自定义目录未生效: home=%q TeamHome=%q", team.Home, a.TeamHome(team.ID))
	}
	// 组技能/记忆等都跟着这个目录走。
	if got := a.TeamSkillDir(team.ID); got != filepath.Join(home, "skills") {
		t.Fatalf("组技能目录应在家目录下: %q", got)
	}
	if got := a.TeamMemoryFile(team.ID); got != filepath.Join(home, "memory.json") {
		t.Fatalf("团队记忆应在家目录下: %q", got)
	}

	// 留空:按 id 落在 <数据根>/teams/<id>。
	plain, err := a.CreateTeam(TeamInput{Name: "默认", Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	want := filepath.Join(a.HomeRoot(), "teams", strconv.Itoa(plain.ID))
	if plain.Home != "" || a.TeamHome(plain.ID) != want {
		t.Fatalf("默认目录不对: Home=%q TeamHome=%q want=%q", plain.Home, a.TeamHome(plain.ID), want)
	}
	_ = bots

	// 不存在的目录拒绝。
	if _, err := a.CreateTeam(TeamInput{Name: "坏的", Workspace: t.TempDir(), Home: filepath.Join(home, "nope")}); err == nil {
		t.Fatal("不存在的目录应被拒绝")
	}
	// 与已有组共用拒绝。
	if _, err := a.CreateTeam(TeamInput{Name: "撞车的", Workspace: t.TempDir(), Home: home}); err == nil ||
		!strings.Contains(err.Error(), "已被项目组") {
		t.Fatalf("与已有组共用目录应被拒绝: %v", err)
	}

	// 改到另一个目录;再清空回到默认。
	other := t.TempDir()
	if _, err := a.UpdateTeam(plain.ID, TeamInput{Name: "默认", Home: other}); err != nil {
		t.Fatalf("改目录失败: %v", err)
	}
	if a.TeamHome(plain.ID) != other {
		t.Fatalf("改目录未生效: %q", a.TeamHome(plain.ID))
	}
	if _, err := a.UpdateTeam(plain.ID, TeamInput{Name: "默认", Home: ""}); err != nil {
		t.Fatalf("清空目录失败: %v", err)
	}
	if a.TeamHome(plain.ID) != want {
		t.Fatalf("清空后应回到默认: %q want %q", a.TeamHome(plain.ID), want)
	}
}
