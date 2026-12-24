package bridge_test

// system-prompt(TS)与 JS 侧环境变量白名单:
//   - 机器人 instruction 由宿主以 ADA_BOT_INSTRUCTION 注入,必须进入系统提示;
//   - TS 插件只能读到 ADA_BOT_* 这组身份变量,ADA_LLM_API_KEY 等不得可见;
//   - section 顺序与标题沿用 Go 版:Identity(0) → Bot Instruction(5) → Rules(10) → Tools(20)。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_jsrt/jsrt"
)

func mountSystemPromptTS(t *testing.T, cfg map[string]any) *prompts.Engine {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-prompts", nil)
	mountInto(t, app, "../../plugins/core/system-prompt", cfg)
	engine, err := contract.Service[*prompts.Engine](app.Root(), "prompts")
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestSystemPromptIncludesBotInstruction(t *testing.T) {
	t.Setenv("ADA_BOT_INSTRUCTION", "  你是「通用助手」，称呼用户为「老板」。  ")
	engine := mountSystemPromptTS(t, map[string]any{
		"identity": "默认身份",
		"rules":    []string{"只读工作区", ""},
		"tools":    "工具说明",
	})

	asm, err := engine.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	byTitle := map[string]prompts.Section{}
	for _, s := range asm.Sections {
		byTitle[s.Title] = s
	}
	bot, ok := byTitle["Bot Instruction"]
	if !ok {
		t.Fatalf("缺少 Bot Instruction 段: %+v", asm.Sections)
	}
	if bot.Body != "你是「通用助手」，称呼用户为「老板」。" {
		t.Fatalf("instruction 未按 Go 版 trim: %q", bot.Body)
	}
	if bot.Order != 5 || bot.Scope != prompts.ScopeSession {
		t.Fatalf("bot-instruction 的 order/scope 不符: %+v", bot)
	}
	for key, section := range map[string]prompts.Section{
		"identity": byTitle["Identity"], "bot-instruction": bot,
		"rules": byTitle["Rules"], "tools": byTitle["Tools"],
	} {
		if section.Key != key {
			t.Fatalf("section key 应沿用 Go 版的 %q,实际 %q", key, section.Key)
		}
	}
	if byTitle["Identity"].Order != 0 || byTitle["Identity"].Body != "默认身份" {
		t.Fatalf("Identity 段不符: %+v", byTitle["Identity"])
	}
	if byTitle["Rules"].Body != "- 只读工作区\n" {
		t.Fatalf("Rules 拼接不符: %q", byTitle["Rules"].Body)
	}
	if byTitle["Tools"].Order != 20 || byTitle["Tools"].Body != "工具说明" {
		t.Fatalf("Tools 段不符: %+v", byTitle["Tools"])
	}
	if !strings.Contains(asm.Text, "## Bot Instruction\n你是「通用助手」") {
		t.Fatalf("系统提示缺少 instruction 段:\n%s", asm.Text)
	}
	if strings.Index(asm.Text, "## Identity") > strings.Index(asm.Text, "## Bot Instruction") ||
		strings.Index(asm.Text, "## Bot Instruction") > strings.Index(asm.Text, "## Rules") {
		t.Fatalf("section 顺序不符:\n%s", asm.Text)
	}
}

func TestSystemPromptEmptyInstructionSkipped(t *testing.T) {
	t.Setenv("ADA_BOT_INSTRUCTION", "   ")
	engine := mountSystemPromptTS(t, map[string]any{"identity": "默认身份"})
	asm, err := engine.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	for _, s := range asm.Sections {
		if s.Title == "Bot Instruction" {
			t.Fatalf("空 instruction 不应注册空段: %+v", s)
		}
	}
	if !strings.Contains(asm.Text, "## Identity\n默认身份") {
		t.Fatalf("默认 identity 应保留:\n%s", asm.Text)
	}
}

// TestBridgeEnvWhitelist 守住 TS 侧环境变量的边界:
// 只有 ADA_BOT_* 身份变量可见,密钥与非身份变量一律不可见。
func TestBridgeEnvWhitelist(t *testing.T) {
	t.Setenv("ADA_BOT_INSTRUCTION", "ibot")
	t.Setenv("ADA_BOT_NAME", "探针")
	t.Setenv("ADA_LLM_API_KEY", "sk-secret")
	t.Setenv("ADA_GO_AGENT_PRESET", "/presets/rpc.json")

	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	art := buildArtifact(t, map[string]string{
		"plugin.ts": `import process from "node:process"
type Ctx = { provide: (name: string, value: unknown) => void }
export function apply(ctx: Ctx) {
  ctx.provide("env.probe", {
    instruction: process.env.ADA_BOT_INSTRUCTION || "",
    name: process.env.ADA_BOT_NAME || "",
    apiKey: process.env.ADA_LLM_API_KEY || "",
    preset: process.env.ADA_GO_AGENT_PRESET || "",
  })
}`,
	})
	p, err := bridge.New(bridge.Options{Name: "env-probe", Artifact: art})
	if err != nil {
		t.Fatal(err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("未就绪: %v", err)
	}
	raw, err := app.Root().Service("env.probe")
	if err != nil {
		t.Fatal(err)
	}
	svc, ok := raw.(*jsrt.Service)
	if !ok {
		t.Fatalf("服务类型不对: %T", raw)
	}
	data := svc.Data()
	if data["instruction"] != "ibot" || data["name"] != "探针" {
		t.Fatalf("ADA_BOT_* 应可见: %+v", data)
	}
	if data["apiKey"] != "" || data["preset"] != "" {
		t.Fatalf("白名单外的环境变量不应可见: %+v", data)
	}
}
