package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
	openai "github.com/issueye/ada_go_v2/plugins/provider/llm-openai"
)

func TestBindWorkspaceToCwdMCPFile(t *testing.T) {
	cwd := t.TempDir()
	m := &plugin.Manifest{ID: "mcp-client"}
	bindWorkspaceToCwd([]*plugin.Manifest{m}, cwd)
	want := filepath.Join(cwd, ".ada", "mcp.json")
	if got, _ := m.Config["file"].(string); got != want {
		t.Fatalf("mcp-client file = %q, want %q", got, want)
	}
}

func providerManifests() []*plugin.Manifest {
	return []*plugin.Manifest{
		{ID: "agent-loop", Config: map[string]any{"model": "replay"}},
		{ID: "llm-replay", Config: map[string]any{"defaultModel": "replay", "models": []any{
			map[string]any{"id": "replay"},
			map[string]any{"id": "replay-fast"},
		}}},
		{ID: "llm-openai", Disabled: true, Config: map[string]any{}},
	}
}

// TestProviderOverrideOpenAI 宿主选 OpenAI 兼容端点:启用 openai、停用 replay,
// 端点/模型取环境变量,缺省用 provider 默认值。
func TestProviderOverrideOpenAI(t *testing.T) {
	ms := providerManifests()
	env := map[string]string{
		"ADA_LLM_PROVIDER": "openai",
		"ADA_LLM_ENDPOINT": "https://example.com/v1",
		"ADA_LLM_MODEL":    "mock-model",
	}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	openaiM := manifestByID(ms, "llm-openai")
	replayM := manifestByID(ms, "llm-replay")
	if openaiM.Disabled || !replayM.Disabled {
		t.Fatalf("openai/replay 启用状态不符: openai=%v replay=%v", openaiM.Disabled, replayM.Disabled)
	}
	if openaiM.Config["endpoint"] != "https://example.com/v1" || openaiM.Config["model"] != "mock-model" {
		t.Fatalf("端点/模型未写入: %v", openaiM.Config)
	}
	if openaiM.Config["apiKeyEnv"] != "ADA_LLM_API_KEY" {
		t.Fatalf("apiKeyEnv=%v", openaiM.Config["apiKeyEnv"])
	}
	if got := manifestByID(ms, "agent-loop").Config["model"]; got != "mock-model" {
		t.Fatalf("agent-loop model=%v", got)
	}

	// 只给 provider 时用 llm-openai 的默认端点与模型。
	ms = providerManifests()
	env = map[string]string{"ADA_LLM_PROVIDER": "openai"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "llm-openai").Config; got["endpoint"] != openai.DefaultEndpoint || got["model"] != openai.DefaultModel {
		t.Fatalf("默认值未生效: %v", got)
	}
}

// TestProviderOverrideReplay 切回回放:选 preset 里存在的模型,未知模型回落默认。
func TestProviderOverrideReplay(t *testing.T) {
	ms := providerManifests()
	env := map[string]string{"ADA_LLM_PROVIDER": "replay", "ADA_LLM_MODEL": "replay-fast"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "agent-loop").Config["model"]; got != "replay-fast" {
		t.Fatalf("应使用列表里的回放模型: %v", got)
	}

	ms = providerManifests()
	env = map[string]string{"ADA_LLM_PROVIDER": "replay", "ADA_LLM_MODEL": "no-such-model"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "agent-loop").Config["model"]; got != "replay" {
		t.Fatalf("未知模型应回落默认: %v", got)
	}
}

// TestProviderOverrideEmptyAndUnknown 空 provider 跟随 preset;未知 provider 与缺插件报错。
func TestProviderOverrideEmptyAndUnknown(t *testing.T) {
	ms := providerManifests()
	if err := providerOverride(ms, func(string) string { return "" }); err != nil {
		t.Fatalf("空 provider 应跟随 preset: %v", err)
	}
	if err := providerOverride(ms, func(string) string { return "vendor-x" }); err == nil ||
		!strings.Contains(err.Error(), "未知的 LLM provider") {
		t.Fatalf("未知 provider 应报错,得到 %v", err)
	}
	if err := providerOverride(nil, func(string) string { return "openai" }); err == nil {
		t.Fatal("preset 缺 llm-openai 时应报错,不能静默回落")
	}
}

// TestProviderOverrideThinking 守住思考等级的宿主通道:ADA_LLM_THINKING 写进
// llm-openai 的 reasoningEffort;没设置时不覆盖 preset 的配置。
func TestProviderOverrideThinking(t *testing.T) {
	ms := providerManifests()
	env := map[string]string{"ADA_LLM_PROVIDER": "openai", "ADA_LLM_THINKING": "high"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "llm-openai").Config["reasoningEffort"]; got != "high" {
		t.Fatalf("思考等级未写入: %v", got)
	}

	ms = providerManifests()
	env = map[string]string{"ADA_LLM_PROVIDER": "openai"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if _, ok := manifestByID(ms, "llm-openai").Config["reasoningEffort"]; ok {
		t.Fatalf("没设置思考等级时不应写配置: %v", manifestByID(ms, "llm-openai").Config)
	}
}

// TestProviderOverrideThinkingWithoutProvider 没显式选 provider 时,preset 已启用
// llm-openai 才应用思考等级;被禁用时不把它打开,也不动它的配置。
func TestProviderOverrideThinkingWithoutProvider(t *testing.T) {
	ms := providerManifests()
	ms[2].Disabled = false
	env := map[string]string{"ADA_LLM_THINKING": "low"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "llm-openai").Config["reasoningEffort"]; got != "low" {
		t.Fatalf("已启用的 llm-openai 应拿到思考等级: %v", got)
	}

	ms = providerManifests()
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if !manifestByID(ms, "llm-openai").Disabled {
		t.Fatal("preset 禁用的 provider 不应被思考等级打开")
	}
	if _, ok := manifestByID(ms, "llm-openai").Config["reasoningEffort"]; ok {
		t.Fatal("被禁用的 provider 不应写入思考等级")
	}
}

// 桌面模型设置里的上下文窗口与摘要阈值走宿主环境下发：窗口进入 llm-openai.models
// 供 agent-loop 算阈值，百分比进入 agent-loop.compactThreshold。
func TestProviderOverrideContextWindowAndSummaryThreshold(t *testing.T) {
	ms := providerManifests()
	env := map[string]string{
		"ADA_LLM_PROVIDER":          "openai",
		"ADA_LLM_MODEL":             "deepseek-flash",
		"ADA_LLM_CONTEXT_WINDOW":    "1000000",
		"ADA_LLM_SUMMARY_THRESHOLD": "80",
	}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	models, ok := manifestByID(ms, "llm-openai").Config["models"].([]map[string]any)
	if !ok || len(models) != 1 || models[0]["id"] != "deepseek-flash" || models[0]["contextWindow"] != 1000000 {
		t.Fatalf("模型上下文窗口未下发: %#v", manifestByID(ms, "llm-openai").Config["models"])
	}
	if got := manifestByID(ms, "agent-loop").Config["compactThreshold"]; got != 80 {
		t.Fatalf("摘要阈值未下发: %v", got)
	}

	ms = providerManifests()
	env = map[string]string{"ADA_LLM_PROVIDER": "openai", "ADA_LLM_CONTEXT_WINDOW": "0", "ADA_LLM_SUMMARY_THRESHOLD": "bad"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	if _, ok := manifestByID(ms, "llm-openai").Config["models"]; ok {
		t.Fatalf("未设置窗口时不应写 models: %v", manifestByID(ms, "llm-openai").Config)
	}
	if _, ok := manifestByID(ms, "agent-loop").Config["compactThreshold"]; ok {
		t.Fatalf("未设置阈值时不应写 compactThreshold: %v", manifestByID(ms, "agent-loop").Config)
	}
}

func manifestByID(manifests []*plugin.Manifest, id string) *plugin.Manifest {
	for _, m := range manifests {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// TestProviderOverrideThinkingSyncsWatch 守批 S:思考档位同步给
// reasoning-budget 作软预算降档起点;没启用 reasoning-budget 时不写、
// 没设档位时不覆盖 preset 手写值。
func TestProviderOverrideThinkingSyncsWatch(t *testing.T) {
	ms := append(providerManifests(), &plugin.Manifest{ID: "reasoning-budget", Config: map[string]any{}})
	env := map[string]string{"ADA_LLM_PROVIDER": "openai", "ADA_LLM_THINKING": "max"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "reasoning-budget").Config["reasoningEffort"]; got != "max" {
		t.Fatalf("reasoning-budget 应拿到思考档位 max: %v", got)
	}

	ms = append(providerManifests(), &plugin.Manifest{ID: "reasoning-budget", Config: map[string]any{"reasoningEffort": "high"}})
	env = map[string]string{"ADA_LLM_PROVIDER": "openai"}
	if err := providerOverride(ms, func(k string) string { return env[k] }); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "reasoning-budget").Config["reasoningEffort"]; got != "high" {
		t.Fatalf("没设档位不应覆盖 preset 手写值: %v", got)
	}
}
