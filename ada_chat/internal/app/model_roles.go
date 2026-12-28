package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// NormalizeSubagentRole 归一 subagent 分工角色:大小写/空白不敏感,
// 只认 planner/executor;空表示未指定,非法返回空且 ok=false,
// 调用方明示不静默当未指定。
func NormalizeSubagentRole(role string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "":
		return "", true
	case "planner", "executor":
		return strings.ToLower(strings.TrimSpace(role)), true
	}
	return "", false
}

// modelRolesPreamble 在机器人配了分工模型时注入:规划/审查子任务
// 带 role=planner、批量执行带 role=executor,宿主按 role 选模型;
// 未配置返回空,单模型行为不变。
func modelRolesPreamble(b *Bot) string {
	if b == nil {
		return ""
	}
	planner := strings.TrimSpace(b.PlannerModel)
	executor := strings.TrimSpace(b.ExecutorModel)
	if planner == "" && executor == "" {
		return ""
	}
	var parts []string
	if planner != "" {
		parts = append(parts, "规划/审查类子任务用 subagent role=\"planner\"(模型 "+planner+")")
	}
	if executor != "" {
		parts = append(parts, "批量执行类子任务用 subagent agent=\"execute\" role=\"executor\"(模型 "+executor+";executor 是 role 不是档案名)")
	}
	return "\n【模型分工】" + strings.Join(parts, ";") +
		"。主会话负责理解、规划与收敛汇报,不要把批量执行堆在主上下文;汇报会按模型汇总用量。"
}

// validateBotModel 校验一个机器人模型字段:空=跟随,放行;当前
// 供应商有模型清单时,非空值必须在清单里,否则保存时就明示
// 报错,不等派单时子任务拿着不存在的模型名静默失败。清单为空
// (还没配供应商)不拦,配置顺序不该被校验卡死。
func (a *App) validateBotModel(field, model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil
	}
	choices := a.ModelChoices()
	if len(choices) == 0 {
		return nil
	}
	for _, id := range choices {
		if id == model {
			return nil
		}
	}
	return fmt.Errorf("%s %q 不在当前供应商的模型列表里,请从列表选择或先在供应商里添加该模型", field, model)
}

// usagePart 是本轮用量按模型拆的一段。agent-loop 的本轮总量已含
// 子任务用量(工具用量计入本轮),拆段时主会话段要扣掉子任务段,
// 否则按模型汇总与费用估算都会双计。
type usagePart struct {
	model string // 实际模型 id(查单价用)
	label string // 展示名(子任务带 role 前缀)
	in    int
	out   int
	cache int
}

// subagentUsageParts 取本轮子任务 details 里的模型用量段。
func subagentUsageParts(m *Message) []usagePart {
	if m == nil {
		return nil
	}
	var parts []usagePart
	for _, c := range m.Tools {
		if c == nil || strings.ToLower(c.Name) != "subagent" {
			continue
		}
		var d struct {
			Subagent struct {
				Model string `json:"model"`
				Role  string `json:"role"`
				Usage struct {
					InputTokens  int `json:"inputTokens"`
					OutputTokens int `json:"outputTokens"`
					CacheRead    int `json:"cacheRead"`
				} `json:"usage"`
			} `json:"subagent"`
		}
		if json.Unmarshal([]byte(c.Details), &d) != nil {
			continue
		}
		model := strings.TrimSpace(d.Subagent.Model)
		if model == "" || (d.Subagent.Usage.InputTokens == 0 && d.Subagent.Usage.OutputTokens == 0) {
			continue
		}
		label := model
		if role, ok := NormalizeSubagentRole(d.Subagent.Role); ok && role != "" {
			label = role + " · " + model
		}
		parts = append(parts, usagePart{
			model: model, label: label,
			in: d.Subagent.Usage.InputTokens, out: d.Subagent.Usage.OutputTokens,
			cache: d.Subagent.Usage.CacheRead,
		})
	}
	return parts
}

// turnUsageParts 把本轮快照总量拆成主会话段+子任务段:主段 =
// 总量 − 子任务段之和(下限 0,子任务用量上报口径不一致时不
// 出现负数)。无快照返回 nil,成本不编造。
func turnUsageParts(m *Message) []usagePart {
	if m == nil || m.Usage == nil {
		return nil
	}
	return splitUsageParts(m.Usage, subagentUsageParts(m))
}

func splitUsageParts(total *Usage, subs []usagePart) []usagePart {
	if total == nil {
		return subs
	}
	main := usagePart{model: strings.TrimSpace(total.Model), label: strings.TrimSpace(total.Model),
		in: total.InputTokens, out: total.OutputTokens, cache: total.CacheRead}
	for _, sub := range subs {
		main.in -= sub.in
		main.out -= sub.out
		main.cache -= sub.cache
	}
	if main.in < 0 {
		main.in = 0
	}
	if main.out < 0 {
		main.out = 0
	}
	if main.cache < 0 {
		main.cache = 0
	}
	parts := make([]usagePart, 0, len(subs)+1)
	if main.model != "" && (main.in > 0 || main.out > 0) {
		parts = append(parts, main)
	}
	parts = append(parts, subs...)
	return parts
}

// reportModelUsage 按模型汇总本轮用量:认 Message.Usage 本轮快照
// 拆段(主段已扣子任务,不双计);旧轮次无快照时退回会话最近
// 用量同法拆段。无数据返回空,不编造。
func reportModelUsage(s *Session, m *Message) []string {
	var parts []usagePart
	if m != nil && m.Usage != nil {
		parts = turnUsageParts(m)
	} else if s != nil && s.Usage != nil {
		parts = splitUsageParts(s.Usage, subagentUsageParts(m))
	} else {
		parts = subagentUsageParts(m)
	}
	type agg struct{ in, out, cache int }
	byLabel := map[string]*agg{}
	for _, part := range parts {
		if part.label == "" || (part.in == 0 && part.out == 0) {
			continue
		}
		a := byLabel[part.label]
		if a == nil {
			a = &agg{}
			byLabel[part.label] = a
		}
		a.in += part.in
		a.out += part.out
		a.cache += part.cache
	}
	if len(byLabel) == 0 {
		return nil
	}
	names := make([]string, 0, len(byLabel))
	for n := range byLabel {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, n := range names {
		a := byLabel[n]
		line := fmt.Sprintf("%s：输入 %d · 输出 %d", n, a.in, a.out)
		if a.cache > 0 {
			line += fmt.Sprintf(" · 缓存读 %d", a.cache)
		}
		out = append(out, line)
	}
	return out
}
