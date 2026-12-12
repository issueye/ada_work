package bot

// 用户停用的插件要注入机器人进程(ADA_RPC_DISABLE_PLUGINS)。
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
	if got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_RPC_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("没有停用时不该注入, got %q", got)
	}

	if _, err := a.SetPluginEnabled("memory-helper", false); err != nil {
		t.Fatal(err)
	}
	got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_RPC_DISABLE_PLUGINS")
	if !strings.Contains(got, "memory-helper") {
		t.Fatalf("停用的插件应注入进程环境, got %q", got)
	}
}

// TestTeamNoLongerDisablesTaskHelpers 守住解绑后的简化:
// 成员的记忆/任务/定时任务都在各自家目录,不再共写同一个文件,
// 「团队成员固定停用 task-helper/schedule-helper」的硬约束随之取消。
func TestTeamNoLongerDisablesTaskHelpers(t *testing.T) {
	sup, a := newToggleSup(t)
	a.Teams = []*app.Team{{
		ID: 7, Name: "小组", Workspace: t.TempDir(), LeaderID: 1,
		Members: []app.TeamMember{{BotID: 1, Role: app.TeamRoleLeader}},
	}}
	if got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_RPC_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("团队成员不该再被固定停用任务插件, got %q", got)
	}
	// 用户停用的插件仍然生效。
	if _, err := a.SetPluginEnabled("memory-helper", false); err != nil {
		t.Fatal(err)
	}
	got := envValue(sup.baseEnv(a.BotByID(1)), "ADA_RPC_DISABLE_PLUGINS")
	if !strings.Contains(got, "memory-helper") {
		t.Fatalf("用户停用应注入, got %q", got)
	}
	if strings.Contains(got, "task-helper") {
		t.Fatalf("团队成员不应再被固定停用 task-helper, got %q", got)
	}
}
