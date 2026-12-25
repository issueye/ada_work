package app

import (
	"strings"
	"testing"
)

// worktree 隔离只有常量,没有实现:建组、改组都明确拒绝,不让它被存下来。
func TestSetOrchestrationRejectsWorktree(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	a.nextID = 10
	for _, raw := range []string{"worktree", " WorkTree "} {
		if _, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Isolation: raw}); err == nil ||
			!strings.Contains(err.Error(), "worktree 隔离尚未实现") {
			t.Fatalf("isolation=%q 应被拒绝,实际 %v", raw, err)
		}
	}
	if a.OrchestrationOf(1) != nil {
		t.Fatal("被拒绝时不该留下编排")
	}
	// 实现了的两种照常接受;新建时空值默认 copy。
	shared, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Isolation: "shared"})
	if err != nil || shared.Isolation != IsolationShared {
		t.Fatalf("shared 应被接受: %+v %v", shared, err)
	}
	a2 := &App{Bots: []*Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	def, err := a2.SetOrchestration(1, OrchInput{Workspace: t.TempDir()})
	if err != nil || def.Isolation != IsolationCopy {
		t.Fatalf("新建默认应为 copy: %+v %v", def, err)
	}
}

func TestUpdateOrchestrationRejectsWorktree(t *testing.T) {
	a, team := orchAddApp(t)
	// 连同改名一起提交也要整体拒绝:不能留下改了一半的项目组。
	if _, err := a.SetOrchestration(team.LeaderID, OrchInput{Workspace: team.Workspace, Members: team.MemberIDs(), Isolation: "worktree"}); err == nil ||
		!strings.Contains(err.Error(), "worktree 隔离尚未实现") {
		t.Fatalf("改成 worktree 应被拒绝,实际 %v", err)
	}
	if team.Isolation != IsolationCopy {
		t.Fatalf("被拒绝时编排应保持原样: %+v", team)
	}
	// copy 与 shared 之间可以切换。
	got, err := a.SetOrchestration(team.LeaderID, OrchInput{Workspace: team.Workspace, Members: team.MemberIDs(), Isolation: IsolationShared})
	if err != nil || got.Isolation != IsolationShared {
		t.Fatalf("改成 shared 应生效: %+v %v", got, err)
	}
}

// 存量数据里可能已经有 worktree 组(以前选了会被原样保存):派单时明确报错,
// 而不是悄悄按 shared 跑。
func TestWorktreeTeamRejectsAssign(t *testing.T) {
	a, leader, member, tm := botTaskFixture(t)
	tm.Isolation = IsolationWorktree

	task, err := a.BotTaskAssign(leader.ID, member.ID, "任务", "x", "", false, nil)
	if err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Fatalf("worktree 组派单应报错,实际 %v", err)
	}
	if task != nil || len(a.Tasks) != 0 {
		t.Fatalf("不应留下任务: %+v %d", task, len(a.Tasks))
	}
}

func TestIsolationLabel(t *testing.T) {
	for in, want := range map[string]string{
		"":                "任务副本（copy）",
		IsolationCopy:     "任务副本（copy）",
		IsolationShared:   "共享工作区（shared）",
		IsolationWorktree: "git worktree（尚未实现，任务不会派发）",
	} {
		if got := IsolationLabel(in); got != want {
			t.Errorf("IsolationLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
