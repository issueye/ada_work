package app

// 机器人模板:随应用交付的内置角色模板(提示词/权限/模型/图标/技能),
// 创建机器人时按 key 取用。模板不含本机路径、env、id —— 那些属于具体实例。
// 用户自存模板与机器人导出/导入已移除,不再有第二套资料来源。

import (
	"fmt"
	"sort"
	"strings"
)

// BotTemplate 是一份机器人资料模板。
type BotTemplate struct {
	// Key 是模板的稳定标识,模型在 bot_add 里用它;小写字母/数字/连字符。
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	// Soul 是模板带的人格/语气/价值观:创建机器人时写进它的 SOUL.md。
	Soul       string `json:"soul,omitempty"`
	Permission string `json:"permission,omitempty"`
	Model      string `json:"model,omitempty"`
	Thinking   string `json:"thinking,omitempty"`
	Icon       string `json:"icon,omitempty"`
	Color      string `json:"color,omitempty"`
	// Skills 是模板配套的技能 id；创建机器人时写进它的私有技能目录。
	Skills []string `json:"skills,omitempty"`
	// Builtin 表示这是随应用提供的角色模板，不可删除、也不保存在配置里。
	Builtin bool `json:"builtin,omitempty"`
}

// BotTemplates 返回内置角色模板(按 key 排序,便于展示与稳定输出)。
func (a *App) BotTemplates() []BotTemplate {
	out := BuiltinBotTemplates()
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// BotTemplateByKey 按 key 找模板(大小写不敏感,忽略首尾空白)。
func (a *App) BotTemplateByKey(key string) *BotTemplate {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	for _, t := range builtinBotTemplates {
		if strings.EqualFold(t.Key, key) {
			out := cloneBuiltinTemplate(t)
			return &out
		}
	}
	return nil
}

// cloneBotTemplate 防止调用方改到内置模板的共享切片。
func cloneBotTemplate(t BotTemplate) BotTemplate {
	t.Skills = append([]string(nil), t.Skills...)
	return t
}

// applyTemplate 把模板填进一份机器人资料;**已有值优先**(调用方显式给的字段
// 不能被模板悄悄覆盖)。返回实际用到的模板。
func (a *App) applyTemplate(b Bot, key string) (Bot, *BotTemplate, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return b, nil, nil
	}
	t := a.BotTemplateByKey(key)
	if t == nil {
		known := make([]string, 0, len(builtinBotTemplates))
		for _, v := range a.BotTemplates() {
			known = append(known, v.Key)
		}
		return b, nil, fmt.Errorf("机器人模板 %q 不存在(可用模板: %s)", key, strings.Join(known, ", "))
	}
	if strings.TrimSpace(b.Name) == "" {
		b.Name = t.Name
	}
	if strings.TrimSpace(b.Description) == "" {
		b.Description = t.Description
	}
	if strings.TrimSpace(b.Instruction) == "" {
		b.Instruction = t.Instruction
	}
	if strings.TrimSpace(b.Soul) == "" {
		b.Soul = t.Soul
	}
	if strings.TrimSpace(b.Permission) == "" {
		b.Permission = t.Permission
	}
	if strings.TrimSpace(b.Model) == "" {
		b.Model = t.Model
	}
	if strings.TrimSpace(b.Thinking) == "" {
		b.Thinking = t.Thinking
	}
	if strings.TrimSpace(b.Icon) == "" {
		b.Icon = t.Icon
	}
	if strings.TrimSpace(b.Color) == "" {
		b.Color = t.Color
	}
	b.Template = t.Key
	return b, t, nil
}
