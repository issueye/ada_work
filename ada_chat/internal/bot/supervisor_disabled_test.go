package bot

// 用户停用的插件要注入机器人进程(ADA_RPC_DISABLE_PLUGINS)。
//
// 团队成员也不再被宿主隐式追加任何固定停用项，只保留用户自己的意图。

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

// TestTeamMembersAreNotImplicitlyDisabled 守住解绑后的简化:
// 成员的记忆/任务/定时任务都在各自家目录,不再共写同一个文件,
// 宿主不再为团队成员追加固定停用项，只保留用户显式停用。
func TestTeamMembersAreNotImplicitlyDisabled(t *testing.T) {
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
	if got != "memory-helper" {
		t.Fatalf("团队成员只应注入用户显式停用的插件, got %q", got)
	}
}
