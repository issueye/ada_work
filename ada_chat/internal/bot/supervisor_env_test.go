package bot

import (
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
