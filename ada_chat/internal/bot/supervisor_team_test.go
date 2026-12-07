package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestBaseEnvUsesTeamWorkspace 守住团队成员进程的 cwd/env 使用项目组基准工作区，
// 而不是机器人自己的原工作区。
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
	if got := envValue(sup.baseEnv(b), EnvWorkspace); got != ws {
		t.Fatalf("团队成员应注入项目组工作区, got %q", got)
	}
	if got := envValue(sup.baseEnv(b), "ADA_ACP_MEMORY_FILE"); !strings.Contains(got, "private-1.json") {
		t.Fatalf("团队成员应注入私有记忆路径, got %q", got)
	}
	if got := envValue(sup.baseEnv(b), "ADA_ACP_DISABLE_PLUGINS"); !strings.Contains(got, "task-helper") {
		t.Fatalf("团队成员应禁用共享任务文件工具, got %q", got)
	}
	if got := envValue(sup.baseEnv(b), "ADA_ACP_PLUGIN_DIRS"); got != filepath.Join(ws, ".ada", "plugins") {
		t.Fatalf("团队插件目录不对, got %q", got)
	}
	if got := envValue(sup.baseEnv(b), "ADA_ACP_MCP_FILE"); got != filepath.Join(ws, ".ada", "mcp.json") {
		t.Fatalf("团队 MCP 文件不对, got %q", got)
	}
	copyPath := filepath.Join(ws, ".ada", "team", "copies", "task-9")
	clone := *b
	clone.TaskID = 9
	clone.TaskWorkspace = copyPath
	if got := envValue(sup.baseEnv(&clone), EnvWorkspace); got != copyPath {
		t.Fatalf("任务实例应使用任务副本 cwd, got %q", got)
	}
	if got := envValue(sup.baseEnv(&clone), "ADA_ACP_PLUGIN_DIRS"); got != filepath.Join(copyPath, ".ada", "plugins") {
		t.Fatalf("任务实例插件目录应指向副本, got %q", got)
	}
	if got := envValue(sup.baseEnv(&clone), "ADA_ACP_MEMORY_FILE"); got != "" {
		t.Fatalf("copy 任务不应注入 shared 私有记忆路径, got %q", got)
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
