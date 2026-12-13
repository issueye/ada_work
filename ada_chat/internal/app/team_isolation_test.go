package app

import (
	"strings"
	"testing"
)

// worktree 隔离只有常量,没有实现:建组、改组都明确拒绝,不让它被存下来。
func TestCreateTeamRejectsWorktree(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	a.nextID = 10
	for _, raw := range []string{"worktree", " WorkTree "} {
		if _, err := a.CreateTeam(TeamInput{Name: "组", Workspace: t.TempDir(), Isolation: raw}); err == nil ||
			!strings.Contains(err.Error(), "worktree 隔离尚未实现") {
			t.Fatalf("isolation=%q 应被拒绝,实际 %v", raw, err)
		}
	}
	if len(a.Teams) != 0 {
		t.Fatal("被拒绝时不该留下项目组")
	}
	// 实现了的两种照常接受,空值默认 copy。
	shared, err := a.CreateTeam(TeamInput{Name: "共享", Workspace: t.TempDir(), Isolation: "shared"})
	if err != nil || shared.Isolation != TeamIsolationShared {
		t.Fatalf("shared 应被接受: %+v %v", shared, err)
	}
	def, err := a.CreateTeam(TeamInput{Name: "默认", Workspace: t.TempDir()})
	if err != nil || def.Isolation != TeamIsolationCopy {
		t.Fatalf("默认应为 copy: %+v %v", def, err)
	}
}

func TestUpdateTeamRejectsWorktree(t *testing.T) {
	a, team := teamAddApp(t)
	// 连同改名一起提交也要整体拒绝:不能留下改了一半的项目组。
	if _, err := a.UpdateTeam(team.ID, TeamInput{Name: "改过的名字", Isolation: "worktree"}); err == nil ||
		!strings.Contains(err.Error(), "worktree 隔离尚未实现") {
		t.Fatalf("改成 worktree 应被拒绝,实际 %v", err)
	}
	if team.Name != "处方流转项目组" || team.Isolation != TeamIsolationCopy {
		t.Fatalf("被拒绝时项目组应保持原样: %+v", team)
	}
	// copy 与 shared 之间可以切换。
	got, err := a.UpdateTeam(team.ID, TeamInput{Name: team.Name, Isolation: TeamIsolationShared})
	if err != nil || got.Isolation != TeamIsolationShared {
		t.Fatalf("改成 shared 应生效: %+v %v", got, err)
	}
}

// 存量数据里可能已经有 worktree 组(以前选了会被原样保存):派单时明确报错,
// 而不是悄悄按 shared 跑。
func TestWorktreeTeamRejectsAssign(t *testing.T) {
	a, leader, member, tm := teamTaskFixture(t)
	tm.Isolation = TeamIsolationWorktree

	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "任务", "x", "", false, nil)
	if err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Fatalf("worktree 组派单应报错,实际 %v", err)
	}
	if task != nil || len(a.Tasks) != 0 {
		t.Fatalf("不应留下任务: %+v %d", task, len(a.Tasks))
	}
}

func TestIsolationLabel(t *testing.T) {
	for in, want := range map[string]string{
		"":                    "项目副本（copy）",
		TeamIsolationCopy:     "项目副本（copy）",
		TeamIsolationShared:   "共享工作区（shared）",
		TeamIsolationWorktree: "git worktree（尚未实现，任务不会派发）",
	} {
		if got := IsolationLabel(in); got != want {
			t.Errorf("IsolationLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
