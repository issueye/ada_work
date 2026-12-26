package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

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
		parts = append(parts, "批量执行类子任务用 subagent role=\"executor\"(模型 "+executor+")")
	}
	return "\n【模型分工】" + strings.Join(parts, ";") +
		"。主会话负责理解、规划与收敛汇报,不要把批量执行堆在主上下文;汇报会按模型汇总用量。"
}

// reportModelUsage 按模型汇总本轮用量:主会话用量(Usage.Model)与
// 子任务 details 里的 model+usage。无数据返回空,不编造。
func reportModelUsage(s *Session, m *Message) []string {
	type agg struct{ in, out, cache, calls int }
	byModel := map[string]*agg{}
	add := func(model string, in, out, cache int) {
		model = strings.TrimSpace(model)
		if model == "" || (in == 0 && out == 0) {
			return
		}
		a := byModel[model]
		if a == nil {
			a = &agg{}
			byModel[model] = a
		}
		a.in += in
		a.out += out
		a.cache += cache
		a.calls++
	}
	if s != nil && s.Usage != nil {
		add(s.Usage.Model, s.Usage.InputTokens, s.Usage.OutputTokens, s.Usage.CacheRead)
	}
	if m != nil {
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
			label := d.Subagent.Model
			if r := strings.TrimSpace(d.Subagent.Role); r != "" && label != "" {
				label = r + " · " + label
			}
			add(label, d.Subagent.Usage.InputTokens, d.Subagent.Usage.OutputTokens, d.Subagent.Usage.CacheRead)
		}
	}
	if len(byModel) == 0 {
		return nil
	}
	names := make([]string, 0, len(byModel))
	for n := range byModel {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, n := range names {
		a := byModel[n]
		line := fmt.Sprintf("%s：输入 %d · 输出 %d", n, a.in, a.out)
		if a.cache > 0 {
			line += fmt.Sprintf(" · 缓存读 %d", a.cache)
		}
		out = append(out, line)
	}
	return out
}
