// Package systemprompt 是 `core/system-prompt`:把 identity/rules/tools 说明注册为
// prompts seam 的 Section。
//
// 它不拼接整个系统提示——排序、预算与 waterfall 属于 seam/prompts 的引擎。
package systemprompt

import (
	"os"
	"strings"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
)

// PluginName 是插件 id。
const PluginName = "system-prompt"

// EnvInstruction 是桌面宿主按机器人注入的自定义系统提示词。
// 它必须由 agent 侧消费，否则 bot 的 instruction 只是存在宿主状态里、
// 模型永远看不到（进程重启后也不会出现在系统提示里）。
const EnvInstruction = "ADA_BOT_INSTRUCTION"

type config struct {
	Identity string   `json:"identity,omitempty"`
	Rules    []string `json:"rules,omitempty"`
	Tools    string   `json:"tools,omitempty"`
}

// Plugin 返回 system-prompt 插件:inject prompts,注册默认 section。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		engine, err := kernel.Service[*prompts.Engine](ctx, "prompts")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "system-prompt: 解析配置失败: %v", err)
		}

		for _, s := range buildSections(conf, os.Getenv(EnvInstruction)) {
			if s.Body == "" {
				continue
			}
			sec := s
			if _, err := ctx.Effect("prompt/"+sec.Key, func() (kernel.Dispose, error) {
				return engine.Section(sec)
			}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}).WithInject("prompts")
}

// buildSections 把 preset 的默认 section 与宿主注入的机器人提示词合并。
// 机器人的 instruction 跟在 Identity 之后、Rules 之前：它是「这个机器人是谁、
// 怎么做事」的补充，而不是覆盖 preset 的通用规则。
func buildSections(conf config, envInstruction string) []prompts.Section {
	sections := []prompts.Section{
		{Key: "identity", Title: "Identity", Body: conf.Identity, Order: 0, Scope: prompts.ScopeSession},
	}
	if instruction := strings.TrimSpace(envInstruction); instruction != "" {
		sections = append(sections, prompts.Section{
			Key: "bot-instruction", Title: "Bot Instruction",
			Body: instruction, Order: 5, Scope: prompts.ScopeSession,
		})
	}
	sections = append(sections,
		prompts.Section{Key: "rules", Title: "Rules", Body: joinRules(conf.Rules), Order: 10, Scope: prompts.ScopeSession},
		prompts.Section{Key: "tools", Title: "Tools", Body: conf.Tools, Order: 20, Scope: prompts.ScopeSession},
	)
	return sections
}

func joinRules(rules []string) string {
	out := ""
	for _, r := range rules {
		if r == "" {
			continue
		}
		out += "- " + r + "\n"
	}
	return out
}
