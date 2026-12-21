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
		"TEMP":                "evil",
		"TMP":                 "evil",
		"TMPDIR":              "evil",
		"temp":                "evil",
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
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "temp"} {
		if _, ok := seen[key]; ok {
			t.Fatalf("临时目录变量不能被机器人环境变量覆盖: %s", key)
		}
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

// 模型参数里的上下文窗口/摘要阈值随进程环境下发，运行时才能按正确窗口触发自动压缩。
func TestBaseEnvInjectsContextSettings(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{
		Model: "global-model", ActiveProvider: "p", AgentPreset: "preset.json",
		Providers: []app.Provider{{ID: "p", Models: []app.ModelSpec{{
			ID: "global-model", ContextWindow: 1000000, SummaryThreshold: 75,
		}}}},
	}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bot{Name: "小张", Workspace: t.TempDir()}
	env := sup.baseEnv(b)
	if got := envValue(env, "ADA_LLM_CONTEXT_WINDOW"); got != "1000000" {
		t.Fatalf("上下文窗口应注入 1000000，实际 %q", got)
	}
	if got := envValue(env, "ADA_LLM_SUMMARY_THRESHOLD"); got != "75" {
		t.Fatalf("摘要阈值应注入 75，实际 %q", got)
	}

	a.Prefs.Providers[0].Models[0].SummaryThreshold = 0
	if _, ok := envLookup(sup.baseEnv(b), "ADA_LLM_SUMMARY_THRESHOLD"); ok {
		t.Fatal("模型未配置阈值时不应下发，应让运行时用默认值")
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

// TestBaseEnvInjectsBotSkillScope 守住技能作用域注入:私有/组技能都在家目录,
// 与工作区无关——同一组的两个成员家目录不同,「只给这个机器人」才表达得出来。
func TestBaseEnvInjectsBotSkillScope(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()
	a := &app.App{Prefs: app.Prefs{AgentPreset: "preset.json"}}
	a.Bots = []*app.Bot{
		{ID: 7, Name: "独立", Workspace: t.TempDir()},
		{ID: 8, Name: "组长", Workspace: t.TempDir()},
		{ID: 9, Name: "成员", Workspace: t.TempDir()},
	}
	if _, err := a.CreateTeam(app.TeamInput{Name: "小组", Workspace: t.TempDir(), LeaderID: 8, Members: []int{8, 9}}); err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}

	// 独立机器人:私有技能在家目录,没有组技能目录。
	own := a.BotByID(7)
	if got := envValue(sup.baseEnv(own), "ADA_SKILL_BOT"); got != a.BotSkillDir(7) {
		t.Fatalf("ADA_SKILL_BOT 应为 %q,实际 %q", a.BotSkillDir(7), got)
	}
	if got := envValue(sup.baseEnv(own), "ADA_SKILL_TEAM"); got != "" {
		t.Fatalf("不在组里不该注入组技能目录, got %q", got)
	}

	// 组成员:私有目录各自不同,组技能共享同一份。
	leader, member := a.BotByID(8), a.BotByID(9)
	leaderDir := envValue(sup.baseEnv(leader), "ADA_SKILL_BOT")
	memberDir := envValue(sup.baseEnv(member), "ADA_SKILL_BOT")
	if leaderDir != a.BotSkillDir(8) || memberDir != a.BotSkillDir(9) {
		t.Fatalf("组员私有目录应在各自家目录, got %q / %q", leaderDir, memberDir)
	}
	if leaderDir == memberDir {
		t.Fatal("组内不同机器人的私有技能目录不能相同")
	}
	if got := envValue(sup.baseEnv(leader), "ADA_SKILL_TEAM"); got != a.TeamSkillDir(a.TeamOfBot(8).ID) {
		t.Fatalf("组技能目录应为组家目录, got %q", got)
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

// TestBaseEnvEnablesRetrospectForRealProvider 守住「只对真实供应商打开会话回顾」:
// 回放 preset 默认关着它(回顾会多要一次模型调用,打乱回放脚本),
// 回放模式下不能注入 enable;用户 disable 仍由 agent 侧最后应用,这里只看注入。
func TestBaseEnvEnablesRetrospectForRealProvider(t *testing.T) {
	real := &app.App{Prefs: app.Prefs{Provider: "openai", AgentPreset: "preset.json"}}
	sup, err := NewSupervisor(real)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bot{Name: "小张", Workspace: t.TempDir()}
	if got := envValue(sup.baseEnv(b), "ADA_RPC_ENABLE_PLUGINS"); got != "retrospect" {
		t.Fatalf("真实供应商应打开回顾,实际 %q", got)
	}

	for _, kind := range []string{"replay", ""} {
		a := &app.App{Prefs: app.Prefs{Provider: kind, AgentPreset: "preset.json"}}
		s, err := NewSupervisor(a)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := envLookup(s.baseEnv(b), "ADA_RPC_ENABLE_PLUGINS"); ok {
			t.Fatalf("供应商 %q 不该打开回顾", kind)
		}
	}

	// 机器人自己的环境变量不能把宿主的开关顶掉。
	real.Bots = []*app.Bot{b}
	b.Env = map[string]string{"ADA_RPC_ENABLE_PLUGINS": "evil"}
	if got := envValue(sup.baseEnv(b), "ADA_RPC_ENABLE_PLUGINS"); got != "retrospect" {
		t.Fatalf("宿主保留变量应覆盖机器人环境,实际 %q", got)
	}
}
