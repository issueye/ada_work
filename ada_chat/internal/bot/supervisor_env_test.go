package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestApplyBotEnv 守住注入规则:机器人自己的变量能覆盖全局,但宿主保留的不能。
func TestApplyBotEnv(t *testing.T) {
	env := []string{"BASE=1", EnvName + "=old"}
	out := applyBotEnv(env, map[string]string{
		"ADA_LLM_API_KEY":     "sk-bot",
		EnvName:               "hijack",
		EnvPermission:         "danger-full-access",
		"ADA_GO_AGENT_PRESET": "evil.json",
	})
	seen := map[string]string{}
	for _, kv := range out {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				seen[kv[:i]] = kv[i+1:]
				break
			}
		}
	}
	if seen["ADA_LLM_API_KEY"] != "sk-bot" {
		t.Fatalf("机器人自己的变量应注入: %v", seen)
	}
	if seen[EnvName] != "old" {
		t.Fatalf("宿主保留变量不能被覆盖: %v", seen)
	}
	if _, ok := seen["ADA_GO_AGENT_PRESET"]; ok {
		t.Fatalf("preset 不能被机器人环境覆盖: %v", seen)
	}
	if _, ok := seen[EnvPermission]; ok {
		t.Fatalf("权限不能被机器人环境变量覆盖: %v", seen)
	}
}

// TestBaseEnvInjectsPermission 守住权限注入:空权限按工作区修改注入,显式档位原样注入。
func TestBaseEnvInjectsPermission(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	empty := &app.Bot{Name: "默认", Workspace: t.TempDir()}
	if got := envValue(sup.baseEnv(empty), EnvPermission); got != app.PermissionWorkspace {
		t.Fatalf("空权限应注入工作区修改,实际 %q", got)
	}
	ro := &app.Bot{Name: "只读", Workspace: t.TempDir(), Permission: app.PermissionReadOnly}
	if got := envValue(sup.baseEnv(ro), EnvPermission); got != app.PermissionReadOnly {
		t.Fatalf("应注入机器人自己的权限,实际 %q", got)
	}
}

// TestBaseEnvInjectsThinking 守住思考等级注入:机器人自己的选择 > 模型的设置;
// 都没有时不注入(不发送 reasoning_effort)。
func TestBaseEnvInjectsThinking(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{
		Model: "global-model", ActiveProvider: "p",
		Providers: []app.Provider{{
			ID: "p", Model: "global-model",
			Models: []app.ModelSpec{{ID: "global-model", Thinking: "medium"}},
		}},
		AgentPreset: "preset.json",
	}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bot{Name: "小张", Workspace: t.TempDir(), Thinking: "high"}
	if got := envValue(sup.baseEnv(b), "ADA_LLM_THINKING"); got != "high" {
		t.Fatalf("应注入机器人自己选的思考等级,实际 %q", got)
	}

	// 没选时跟随模型配置。
	other := &app.Bot{Name: "小李", Workspace: t.TempDir()}
	if got := envValue(sup.baseEnv(other), "ADA_LLM_THINKING"); got != "medium" {
		t.Fatalf("没选思考等级时应跟随模型,实际 %q", got)
	}

	// 模型也没配置时不注入空变量。
	empty := &app.App{Prefs: app.Prefs{
		Model: "plain", ActiveProvider: "p",
		Providers:   []app.Provider{{ID: "p", Model: "plain", Models: []app.ModelSpec{{ID: "plain"}}}},
		AgentPreset: "preset.json",
	}}
	sup2, err := NewSupervisor(empty)
	if err != nil {
		t.Fatal(err)
	}
	plain := &app.Bot{Name: "小王", Workspace: t.TempDir()}
	if _, ok := envLookup(sup2.baseEnv(plain), "ADA_LLM_THINKING"); ok {
		t.Fatalf("没有思考等级时不应注入 ADA_LLM_THINKING")
	}
}

// envLookup 报告 env 里是否有这个变量;与 envValue 分开,空值也要能区分「没注入」。
func envLookup(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

// envValue 从 KEY=VALUE 列表里取一个值。
func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

// TestBaseEnvInjectsBotSkillScope 守住机器人私有技能的作用域注入:
// 项目组成员共享同一个工作区,没有这两条环境变量,agent 的 bot 作用域就会
// 退化成「组里所有成员共享」——用户看到的正是「给他建技能却建成了项目组技能」。
func TestBaseEnvInjectsBotSkillScope(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}}
	a.Bots = []*app.Bot{
		{ID: 7, Name: "独立", Workspace: t.TempDir()},
		{ID: 8, Name: "组长", Workspace: t.TempDir()},
		{ID: 9, Name: "成员", Workspace: t.TempDir()},
	}
	teamWS := t.TempDir()
	if _, err := a.CreateTeam(app.TeamInput{Name: "小组", Workspace: teamWS, LeaderID: 8, Members: []int{8, 9}}); err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}

	// 独立机器人:私有目录在它自己的工作区下。
	own := a.BotByID(7)
	root := filepath.Join(own.Workspace, ".ada", "bot-skills")
	if got := envValue(sup.baseEnv(own), "ADA_SKILL_BOT_ROOT"); got != root {
		t.Fatalf("ADA_SKILL_BOT_ROOT 应为 %q,实际 %q", root, got)
	}
	if got := envValue(sup.baseEnv(own), "ADA_SKILL_BOT"); got != filepath.Join(root, "7") {
		t.Fatalf("ADA_SKILL_BOT 应为 <root>/7,实际 %q", got)
	}
	if got := envValue(sup.baseEnv(own), "ADA_BOT_ID"); got != "7" {
		t.Fatalf("ADA_BOT_ID 应为 7,实际 %q", got)
	}

	// 组成员:落点跟组基准工作区走,且两个成员的目录**不同**——这正是「只给
	// 这个机器人」能被表达出来的前提。
	leader, member := a.BotByID(8), a.BotByID(9)
	leaderDir := envValue(sup.baseEnv(leader), "ADA_SKILL_BOT")
	memberDir := envValue(sup.baseEnv(member), "ADA_SKILL_BOT")
	if leaderDir != filepath.Join(teamWS, ".ada", "bot-skills", "8") {
		t.Fatalf("组长私有目录应在组基准下,实际 %q", leaderDir)
	}
	if memberDir != filepath.Join(teamWS, ".ada", "bot-skills", "9") {
		t.Fatalf("成员私有目录应在组基准下,实际 %q", memberDir)
	}
	if leaderDir == memberDir {
		t.Fatal("组内不同机器人的私有技能目录不能相同")
	}
}

// TestBaseEnvUsesBotModel 守住模型注入优先级:机器人自己的选择 > 供应商默认;
// 机器人环境变量里的 ADA_LLM_MODEL 仍然最高(高级覆盖)。
func TestBaseEnvUsesBotModel(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{
		Model: "global-model", Provider: "openai", Endpoint: "https://example.com/v1",
		AgentPreset: "preset.json",
	}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bot{Name: "小张", Workspace: t.TempDir(), Model: "bot-model"}
	if got := envValue(sup.baseEnv(b), "ADA_LLM_MODEL"); got != "bot-model" {
		t.Fatalf("应注入机器人自己选的模型,实际 %q", got)
	}

	other := &app.Bot{Name: "小李", Workspace: t.TempDir()}
	if got := envValue(sup.baseEnv(other), "ADA_LLM_MODEL"); got != "global-model" {
		t.Fatalf("没选模型时应回落到供应商默认,实际 %q", got)
	}

	// 环境变量是高级覆盖:同名变量优先于模型选择。
	b.Env = map[string]string{"ADA_LLM_MODEL": "manual-model"}
	if got := envValue(sup.baseEnv(b), "ADA_LLM_MODEL"); got != "manual-model" {
		t.Fatalf("机器人环境变量应覆盖模型选择,实际 %q", got)
	}
}
