package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 恢复时查机器人自己的工作区(常驻进程用自己的目录);编排基准没了不影响
// 成员常驻可用性,派单时再报错。基准为空的编排整份丢弃。
func TestRestoreChecksOwnWorkspace(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	dir := t.TempDir()
	baseWS := filepath.Join(dir, "基准")
	if err := os.MkdirAll(baseWS, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "不存在的目录")
	orch := func(ws string) *Orchestration {
		return &Orchestration{Workspace: ws, Members: []OrchMember{
			{BotID: 1, Role: OrchRoleLeader}, {BotID: 2, Role: OrchRoleMember},
		}}
	}

	// 成员自己目录在、基准没了:常驻照常可用。
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "leader", Workspace: dir, Orchestration: orch(gone)},
		{ID: 2, Name: "成员", Workspace: dir},
	}}
	a.normalizeRestored()
	for _, b := range a.Bots {
		if b.State != BotStopped || b.Err != "" {
			t.Fatalf("自己目录在应可用: %+v", b)
		}
	}
	if a.OrchestrationOf(1) == nil {
		t.Fatal("基准目录没了不应丢编排(派单时再报错)")
	}

	// 自己目录没了:标出来,错误指的是自己的目录。
	b := &App{Bots: []*Bot{
		{ID: 1, Name: "leader", Workspace: gone, Orchestration: orch(baseWS)},
		{ID: 2, Name: "成员", Workspace: dir},
	}}
	b.normalizeRestored()
	if b.Bots[0].State != BotError || !strings.Contains(b.Bots[0].Err, gone) {
		t.Fatalf("自己目录没了应标出: %+v", b.Bots[0])
	}
	if b.Bots[1].State != BotStopped {
		t.Fatalf("成员不受 leader 目录影响: %+v", b.Bots[1])
	}

	// 基准为空的编排整份丢弃;坏成员被清掉,leader 本人补齐。
	c := &App{Bots: []*Bot{
		{ID: 1, Name: "leader", Workspace: dir, Orchestration: &Orchestration{Members: []OrchMember{{BotID: 2}}}},
		{ID: 2, Name: "成员", Workspace: dir, Orchestration: &Orchestration{
			Workspace: baseWS, Members: []OrchMember{{BotID: 99}, {BotID: 1, Role: "程序员"}, {BotID: 1}},
		}},
	}}
	c.normalizeRestored()
	if c.OrchestrationOf(1) != nil {
		t.Fatal("基准为空的编排应丢弃")
	}
	got := c.OrchestrationOf(2)
	if got == nil || len(got.Members) != 2 || got.Members[0].BotID != 2 || got.MemberRole(1) != "程序员" {
		t.Fatalf("恢复归一化不对: %+v", got)
	}
}
