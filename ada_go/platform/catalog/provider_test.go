package catalog

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

func manifestsForProvider() []*plugin.Manifest {
	return []*plugin.Manifest{
		{ID: "agent-loop", Config: map[string]any{"model": "replay"}},
		{ID: "llm-replay", Config: map[string]any{"defaultModel": "replay"}},
		{ID: "llm-openai", Disabled: true, Config: map[string]any{}},
	}
}

// TestApplySwitch 覆盖一次机械切换:启用目标、停用另一个、合并配置、改写 agent 模型。
func TestApplySwitch(t *testing.T) {
	ms := manifestsForProvider()
	sw := Switch{
		EnableID: "llm-openai", DisableID: "llm-replay", AgentID: "agent-loop", Model: "mock-model",
		Config: map[string]any{
			"endpoint": "https://example.com/v1", "model": "mock-model", "apiKeyEnv": "ADA_LLM_API_KEY",
		},
	}
	if err := ApplySwitch(ms, sw); err != nil {
		t.Fatalf("切换失败: %v", err)
	}
	openaiM := findManifest(ms, "llm-openai")
	replayM := findManifest(ms, "llm-replay")
	if openaiM.Disabled {
		t.Fatal("llm-openai 应启用")
	}
	if !replayM.Disabled {
		t.Fatal("llm-replay 应停用")
	}
	for key, want := range sw.Config {
		if got := openaiM.Config[key]; got != want {
			t.Fatalf("%s=%v, want %v", key, got, want)
		}
	}
	if got := findManifest(ms, "agent-loop").Config["model"]; got != "mock-model" {
		t.Fatalf("agent-loop model=%v", got)
	}
}

// TestApplySwitchMissingTarget 启用目标不在 preset 时必须报错,不能静默回落;
// 停用目标不存在则忽略(允许宿主只带一个 provider 的 preset)。
func TestApplySwitchMissingTarget(t *testing.T) {
	if err := ApplySwitch(nil, Switch{EnableID: "llm-openai"}); err == nil ||
		!strings.Contains(err.Error(), "preset 不包含 llm-openai") {
		t.Fatalf("缺启用目标应报错,得到 %v", err)
	}
	ms := []*plugin.Manifest{{ID: "llm-openai"}}
	if err := ApplySwitch(ms, Switch{EnableID: "llm-openai", DisableID: "llm-missing"}); err != nil {
		t.Fatalf("缺停用目标应忽略: %v", err)
	}
}

// TestApplySwitchKeepsModelWithoutValue Model 为空时不改 agent 模型,保留 preset 选择。
func TestApplySwitchKeepsModelWithoutValue(t *testing.T) {
	ms := manifestsForProvider()
	if err := ApplySwitch(ms, Switch{EnableID: "llm-replay", AgentID: "agent-loop"}); err != nil {
		t.Fatalf("切换失败: %v", err)
	}
	if got := findManifest(ms, "agent-loop").Config["model"]; got != "replay" {
		t.Fatalf("空 Model 不应改写 agent-loop: %v", got)
	}
}

// TestEnabled 守住「preset 里是否已有一个生效的实现」:存在且未禁用才算启用。
func TestEnabled(t *testing.T) {
	ms := manifestsForProvider()
	if Enabled(ms, "llm-openai") {
		t.Fatal("Disabled 的清单不算启用")
	}
	if !Enabled(ms, "llm-replay") {
		t.Fatal("未禁用的清单应算启用")
	}
	if Enabled(ms, "missing") {
		t.Fatal("不存在的清单不算启用")
	}
}

// TestPickModel 守住模型选择:want 在 models 列表里就用它;否则回落默认模型与 fallback。
func TestPickModel(t *testing.T) {
	ms := []*plugin.Manifest{
		{ID: "llm-replay", Config: map[string]any{
			"defaultModel": "replay",
			"models": []any{
				map[string]any{"id": "replay"},
				map[string]any{"id": "replay-fast"},
			},
		}},
	}
	if got := PickModel(ms, "llm-replay", "replay-fast", "fallback"); got != "replay-fast" {
		t.Fatalf("列表里的模型应被选中: %v", got)
	}
	if got := PickModel(ms, "llm-replay", "no-such-model", "fallback"); got != "replay" {
		t.Fatalf("未知模型应回落 defaultModel: %v", got)
	}
	if got := PickModel(ms, "missing", "x", "fallback"); got != "fallback" {
		t.Fatalf("缺清单应回落 fallback: %v", got)
	}
}
