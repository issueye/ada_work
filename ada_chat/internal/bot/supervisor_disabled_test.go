package bot

// 用户停用的插件要注入机器人进程(ADA_ACP_DISABLE_PLUGINS)。
//
// 与「团队成员固定停用 task-helper/schedule-helper」取并集:
// 前者是用户意图,后者是数据一致性的硬约束,谁都不能覆盖谁。

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func newToggleSup(t *testing.T) (*Supervisor, *app.App) {
	t.Helper()
	dir := t.TempDir()
	restore := app.SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A"}}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	return sup, a
}

// TestDisabledPluginsReachBotEnv 守住停用列表真的进了进程环境。
func TestDisabledPluginsReachBotEnv(t *testing.T) {
	sup, a := newToggleSup(t)

	// 没停用时不该注入这个变量(空值不注入)。
	if got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_ACP_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("没有停用时不该注入, got %q", got)
	}

	if _, err := a.SetPluginEnabled("memory-helper", false); err != nil {
		t.Fatal(err)
	}
	got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_ACP_DISABLE_PLUGINS")
	if !strings.Contains(got, "memory-helper") {
		t.Fatalf("停用的插件应注入进程环境, got %q", got)
	}
}

// TestDisabledPluginsMergeWithTeam 守住并集:用户停用不能覆盖团队成员的硬约束。
func TestDisabledPluginsMergeWithTeam(t *testing.T) {
	sup, a := newToggleSup(t)
	if _, err := a.SetPluginEnabled("memory-helper", false); err != nil {
		t.Fatal(err)
	}
	// 真实的团队记录:TeamOfBot 按成员判定,光设 bot.TeamID 不生效。
	a.Teams = []*app.Team{{
		ID: 7, Name: "小组", Workspace: t.TempDir(), LeaderID: 1,
		Members: []app.TeamMember{{BotID: 1, Role: app.TeamRoleLeader}},
	}}
	got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_ACP_DISABLE_PLUGINS")
	for _, want := range []string{"memory-helper", "task-helper", "schedule-helper"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q(应为并集), got %q", want, got)
		}
	}
}
