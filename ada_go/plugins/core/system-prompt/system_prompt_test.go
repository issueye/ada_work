package systemprompt

// 机器人 instruction 由宿主以 ADA_BOT_INSTRUCTION 注入；system-prompt 必须把它
// 并进系统提示，否则模型永远看不到机器人自己的提示词。

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
)

func TestBuildSectionsIncludesBotInstruction(t *testing.T) {
	sections := buildSections(config{Tools: "工具说明"}, "你是「通用助手」，称呼用户为「老板」。")
	if len(sections) != 4 {
		t.Fatalf("应返回 identity/bot-instruction/rules/tools 四段: %+v", sections)
	}
	byKey := map[string]prompts.Section{}
	for _, s := range sections {
		byKey[s.Key] = s
	}
	bot, ok := byKey["bot-instruction"]
	if !ok || bot.Body != "你是「通用助手」，称呼用户为「老板」。" || bot.Order != 5 {
		t.Fatalf("bot instruction 段不符: %+v", bot)
	}
	if bot.Scope != prompts.ScopeSession {
		t.Fatalf("bot instruction 应与会话同作用域: %+v", bot)
	}
	if byKey["tools"].Body != "工具说明" {
		t.Fatalf("preset 的 tools 不应被覆盖: %+v", byKey["tools"])
	}
}

func TestBuildSectionsEmptyInstruction(t *testing.T) {
	sections := buildSections(config{Identity: "默认身份"}, "   ")
	for _, s := range sections {
		if s.Key == "bot-instruction" {
			t.Fatalf("空 instruction 不应注册空段: %+v", s)
		}
	}
	if sections[0].Body != "默认身份" {
		t.Fatalf("默认 identity 应保留: %+v", sections[0])
	}
}
