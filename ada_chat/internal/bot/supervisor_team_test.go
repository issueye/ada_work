package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBaseEnvUsesTeamWorkspace 守住团队成员进程的 cwd/env:项目目录仍是组基准工作区,
// 但技能/记忆/MCP/清单都指向**家目录**,不再落在工作区的 .ada 里。
func TestBaseEnvUsesTeamWorkspace(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}, Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	ws := t.TempDir()
	team, err := a.CreateTeam(app.TeamInput{
		Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := a.BotByID(1)
	env := sup.baseEnv(b)
	if got := envValue(env, EnvWorkspace); got != ws {
		t.Fatalf("团队成员应注入项目组工作区, got %q", got)
	}
	if got := envValue(env, "ADA_SKILL_TEAM"); got != a.TeamSkillDir(team.ID) {
		t.Fatalf("组技能目录应在组家目录, got %q", got)
	}
	if got := envValue(env, "ADA_SKILL_BOT"); got != a.BotSkillDir(1) {
		t.Fatalf("私有技能目录应在机器人家目录, got %q", got)
	}
	if got := envValue(env, "ADA_RPC_MEMORY_FILE"); got != a.BotMemoryFile(1) {
		t.Fatalf("成员个人记忆应在自己家目录, got %q", got)
	}
	if got := envValue(env, "ADA_RPC_MCP_FILE"); got != a.TeamMCPFile(team.ID) {
		t.Fatalf("团队 MCP 应在组家目录, got %q", got)
	}
	if got := envValue(env, "ADA_RPC_DISABLE_PLUGINS"); got != "" {
		t.Fatalf("成员不再被固定停用任务插件, got %q", got)
	}
	dirs := envValue(env, "ADA_RPC_PLUGIN_DIRS")
	for _, want := range []string{
		filepath.Join(ws, ".ada", "plugins"), // 项目自带
		a.TeamPluginsDir(team.ID),            // 组共享
		a.BotPluginsDir(1),                   // 机器人自带
	} {
		if !strings.Contains(dirs, want) {
			t.Fatalf("插件目录应含 %q, got %q", want, dirs)
		}
	}

	// 关掉「共享插件」:组的插件目录不再给成员进程,项目自带和机器人自带的不受影响,
	// 组技能照常共享(那是另一回事)。以前开关不生效,关掉后组的插件照样装。
	share := false
	if _, err := a.UpdateTeam(team.ID, app.TeamInput{Name: team.Name, SharePlugins: &share}); err != nil {
		t.Fatal(err)
	}
	env = sup.baseEnv(b)
	dirs = envValue(env, "ADA_RPC_PLUGIN_DIRS")
	if strings.Contains(dirs, a.TeamPluginsDir(team.ID)) {
		t.Fatalf("共享插件关着时不该注入组的插件目录, got %q", dirs)
	}
	for _, want := range []string{filepath.Join(ws, ".ada", "plugins"), a.BotPluginsDir(1)} {
		if !strings.Contains(dirs, want) {
			t.Fatalf("关掉共享插件不该影响 %q, got %q", want, dirs)
		}
	}
	if got := envValue(env, "ADA_SKILL_TEAM"); got != a.TeamSkillDir(team.ID) {
		t.Fatalf("组技能目录与共享插件开关无关, got %q", got)
	}

	// 任务实例:项目目录(副本)cwd 变,家目录里的清单不变。
	clone := *b
	clone.TaskID = 9
	clone.TaskWorkspace = a.TeamCopyDir(team.ID, 9)
	if got := envValue(sup.baseEnv(&clone), EnvWorkspace); got != clone.TaskWorkspace {
		t.Fatalf("任务实例应使用任务副本 cwd, got %q", got)
	}
	if got := envValue(sup.baseEnv(&clone), "ADA_RPC_MEMORY_FILE"); got != a.BotMemoryFile(1) {
		t.Fatalf("任务实例也应读写家目录里的记忆, got %q", got)
	}
	if app.InstanceKey(&clone) == app.InstanceKey(b) {
		t.Fatal("任务实例的 InstanceKey 应带 task 维度")
	}
	if key := app.InstanceKey(b); key == "" || !contains(key, "team:") || !contains(key, "bot:") {
		t.Fatalf("团队成员的 InstanceKey 应带 team/bot: %q", key)
	}
	if team.ID == 0 || a.TeamOfBot(2) == nil {
		t.Fatal("项目组没建好")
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
