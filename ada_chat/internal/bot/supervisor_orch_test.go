package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBaseEnvUsesTeamWorkspace 守住团队成员进程的 cwd/env:项目目录仍是组基准工作区,
// 但技能/记忆/MCP/清单都指向**家目录**,不再落在工作区的 .ada 里。
func TestBaseEnvUsesOrchestration(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	cfgDir := t.TempDir()
	restoreCfg := app.SetConfigPath(filepath.Join(cfgDir, "config.json"))
	defer restoreCfg()

	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}, Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	ws := t.TempDir()
	orch, err := a.SetOrchestration(1, app.OrchInput{Workspace: ws, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := a.BotByID(1)
	env := sup.baseEnv(b)
	if got := envValue(env, EnvWorkspace); got != b.Workspace {
		t.Fatalf("leader 常驻应注入自己的工作区, got %q", got)
	}
	if got := envValue(env, "ADA_SKILL_LEADER"); got != a.OrchSkillDir(orch.LeaderID) {
		t.Fatalf("编排技能目录应在 leader 家目录, got %q", got)
	}
	if got := envValue(env, "ADA_SKILL_BOT"); got != a.BotSkillDir(1) {
		t.Fatalf("私有技能目录应在机器人家目录, got %q", got)
	}
	if got := envValue(env, "ADA_RPC_MCP_FILE"); got != a.OrchMCPFile(orch.LeaderID) {
		t.Fatalf("编排 MCP 应在 leader 家目录, got %q", got)
	}
	// consent 记录显式注入成员机器人自己的数据目录(批 G3):
	// 机器人写 pending、桌面读同一份,不靠推导猜位置。
	if got := envValue(env, "ADA_RPC_PLUGIN_CONSENT_FILE"); got != a.BotPluginConsentFile(1) {
		t.Fatalf("consent 记录应注入机器人数据目录, got %q want %q", got, a.BotPluginConsentFile(1))
	}
	if got := envValue(env, "ADA_RPC_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("成员不再被固定停用任务插件, got %q", got)
	}
	// 插件目录带等级前缀按等级序注入:全局、编排共享、项目、机器人
	// (等级模型见 docs/plugin-levels.md)。
	dirs := envValue(env, "ADA_RPC_PLUGIN_DIRS")
	wantDirs := strings.Join([]string{
		"global=" + filepath.Join(cfgDir, ".ada", "plugins"),
		"shared=" + a.OrchPluginsDir(orch.LeaderID),
		"workspace=" + filepath.Join(b.Workspace, ".ada", "plugins"),
		"private=" + a.BotPluginsDir(1),
	}, string(os.PathListSeparator))
	if dirs != wantDirs {
		t.Fatalf("插件目录等级序不对:\n got %q\nwant %q", dirs, wantDirs)
	}

	// 关掉「共享插件」:组的插件目录不再给成员进程,项目自带和机器人自带的不受影响,
	// 组技能照常共享(那是另一回事)。以前开关不生效,关掉后组的插件照样装。
	share := false
	if _, err := a.SetOrchestration(orch.LeaderID, app.OrchInput{Workspace: ws, Members: []int{1, 2}, SharePlugins: &share}); err != nil {
		t.Fatal(err)
	}
	env = sup.baseEnv(b)
	dirs = envValue(env, "ADA_RPC_PLUGIN_DIRS")
	if strings.Contains(dirs, "shared=") {
		t.Fatalf("共享插件关着时不该注入编排共享目录, got %q", dirs)
	}
	for _, want := range []string{"global=", "workspace=" + filepath.Join(b.Workspace, ".ada", "plugins"), "private=" + a.BotPluginsDir(1)} {
		if !strings.Contains(dirs, want) {
			t.Fatalf("关掉共享插件不该影响 %q, got %q", want, dirs)
		}
	}
	if got := envValue(env, "ADA_SKILL_LEADER"); got != a.OrchSkillDir(orch.LeaderID) {
		t.Fatalf("编排技能目录与共享插件开关无关, got %q", got)
	}

	// 任务实例:项目目录(副本)cwd 变,家目录里的清单不变。
	clone := *b
	clone.TaskID = 9
	clone.LeaderID = orch.LeaderID
	clone.TaskWorkspace = a.BotTaskCopyDir(orch.LeaderID, 9)
	if got := envValue(sup.baseEnv(&clone), EnvWorkspace); got != clone.TaskWorkspace {
		t.Fatalf("任务实例应使用任务副本 cwd, got %q", got)
	}
	if app.InstanceKey(&clone) == app.InstanceKey(b) {
		t.Fatal("任务实例的 InstanceKey 应带 task 维度")
	}
	if key := app.InstanceKey(&clone); !contains(key, "bot:") || !contains(key, "task:") {
		t.Fatalf("任务克隆的 InstanceKey 应带 bot/task: %q", key)
	}
	if orch.LeaderID == 0 || len(a.LeadersOf(2)) != 1 {
		t.Fatal("编排没建好")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
