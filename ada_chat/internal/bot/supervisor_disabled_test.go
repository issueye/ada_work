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

// TestOrchMembersAreNotImplicitlyDisabled 守住解绑后的简化:
// 成员的记忆/任务/定时任务都在各自家目录,不再共写同一个文件,
// 宿主不再为团队成员追加固定停用项，只保留用户显式停用。
func TestOrchMembersAreNotImplicitlyDisabled(t *testing.T) {
	sup, a := newToggleSup(t)
	a.BotByID(1).Orchestration = &app.Orchestration{
		Workspace: t.TempDir(),
		Members:   []app.OrchMember{{BotID: 1, Role: app.OrchRoleLeader}},
	}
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

// TestBotPluginOverrideReachesEnv 守住机器人层覆盖折算进注入:
// 显式开覆盖全局关、显式关进停用集、跟随随全局;固定停用( env 预存)
// 是硬约束,机器人显式开也摘不掉。
func TestBotPluginOverrideReachesEnv(t *testing.T) {
	sup, a := newToggleSup(t)
	restoreState := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restoreState()
	bot := a.BotByID(1)

	if _, err := a.SetPluginEnabled("global-off", false); err != nil {
		t.Fatal(err)
	}
	// 跟随:注入全局停用。
	if got := envValue(sup.baseEnv(bot), "ADA_RPC_DISABLE_PLUGINS"); got != "global-off" {
		t.Fatalf("跟随时应注入全局停用, got %q", got)
	}
	// 显式开覆盖全局关:不再注入(空集不注入变量)。
	if _, err := a.SetBotPluginOverride(1, "global-off", app.OverrideOn); err != nil {
		t.Fatal(err)
	}
	if got := envValue(sup.baseEnv(bot), "ADA_RPC_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("显式开后不该注入停用, got %q", got)
	}
	// 显式关:进停用集。
	if _, err := a.SetBotPluginOverride(1, "extra-off", app.OverrideOff); err != nil {
		t.Fatal(err)
	}
	if got := envValue(sup.baseEnv(bot), "ADA_RPC_DISABLE_PLUGINS"); got != "extra-off" {
		t.Fatalf("显式关应注入, got %q", got)
	}
	// 固定停用:env 预存的硬约束与有效集取并集,显式开覆盖不了。
	t.Setenv("ADA_RPC_DISABLE_PLUGINS", "global-off")
	if got := envValue(sup.baseEnv(bot), "ADA_RPC_DISABLE_PLUGINS"); got != "extra-off,global-off" {
		t.Fatalf("固定停用不可被机器人显式开覆盖, got %q", got)
	}
}
