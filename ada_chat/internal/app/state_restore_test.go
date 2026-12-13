package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 恢复时查的是进程实际使用的目录:项目组成员跑在组的基准工作区里。
// 以前查的是机器人自己记的那个——自己那个没了会被错标成错误,组的没了反而发现不了。
func TestRestoreChecksEffectiveWorkspace(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	dir := t.TempDir()
	teamWS := filepath.Join(dir, "基准")
	if err := os.MkdirAll(teamWS, 0o755); err != nil {
		t.Fatal(err)
	}
	team := func() *Team {
		return &Team{ID: 5, Name: "前端组", Workspace: teamWS, LeaderID: 1, Members: []TeamMember{
			{BotID: 1, Role: TeamRoleLeader}, {BotID: 2, Role: TeamRoleMember},
		}}
	}
	gone := filepath.Join(dir, "不存在的目录")

	// 成员自己记的目录已经没了,但组的基准目录还在:照常可用。
	a := &App{
		Bots:  []*Bot{{ID: 1, Name: "组长", Workspace: gone, TeamID: 5}, {ID: 2, Name: "组员", Workspace: dir, TeamID: 5}},
		Teams: []*Team{team()},
	}
	a.normalizeRestored()
	for _, b := range a.Bots {
		if b.State != BotStopped || b.Err != "" {
			t.Fatalf("基准目录在,成员应可用: %+v", b)
		}
	}

	// 组的基准目录没了:每个成员都该标出来,错误里指的是基准目录,不是各自的目录。
	missing := &App{
		Bots:  []*Bot{{ID: 1, Name: "组长", Workspace: dir, TeamID: 5}, {ID: 2, Name: "组员", Workspace: dir, TeamID: 5}},
		Teams: []*Team{team()},
	}
	missing.Teams[0].Workspace = gone
	missing.normalizeRestored()
	for _, b := range missing.Bots {
		if b.State != BotError || !strings.Contains(b.Err, gone) {
			t.Fatalf("基准目录没了应标出成员: %+v", b)
		}
	}

	// 不在组里的机器人还是查自己的目录。
	lone := &App{Bots: []*Bot{{ID: 3, Name: "散人", Workspace: gone}}}
	lone.normalizeRestored()
	if lone.Bots[0].State != BotError {
		t.Fatalf("自己的目录没了应标出来: %+v", lone.Bots[0])
	}
}
