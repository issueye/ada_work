package tools

// args.go 是工具参数的「宽容入口」:模型常把其它工具生态的参数惯例
// (old_string/new_string、content、file_path…)带进来。seam 层按目标工具
// 自己的 schema 做别名归一——只在目标字段存在、别名不是该工具的合法字段、
// 且目标字段缺失时改名,绝不覆盖模型显式给的值。归一发生时附一句提示,
// 让模型下次直接用对名字,而不是每轮靠归一兜底。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// argAliases 是「目标字段 → 常见别名」表。只收跨生态高频惯例,不收猜测。
var argAliases = map[string][]string{
	"old":        {"old_string", "oldString", "old_text", "oldText", "original", "search", "find"},
	"new":        {"new_string", "newString", "new_text", "newText", "replacement", "replace"},
	"text":       {"content", "body", "message"},
	"content":    {"text", "body"},
	"path":       {"file_path", "filePath", "filepath", "file", "filename", "file_name"},
	"command":    {"cmd", "shell", "script"},
	"query":      {"q", "keyword", "keywords", "search_query"},
	"pattern":    {"regex", "regexp", "glob"},
	"title":      {"name", "heading"},
	"name":       {"title"},
	"all":        {"replace_all", "replaceAll", "all_occurrences"},
	"limit":      {"max", "max_results", "maxResults", "count"},
	"offset":     {"start", "skip"},
	"steps":      {"items", "todos", "tasks"},
	"status":     {"state"},
	"acceptance": {"acceptance_criteria", "acceptanceCriteria", "criteria", "verify"},
	"evidence":   {"proof", "verification", "result_evidence"},
}

// normalizeArgs 按 schema 归一参数别名,返回新参数与归一说明(无归一时说明为空)。
// 参数不是 JSON 对象或 schema 无 properties 时原样返回,校验交给 validateArgs。
func normalizeArgs(s *schema.Schema, raw json.RawMessage) (json.RawMessage, []string) {
	if s == nil || len(raw) == 0 {
		return raw, nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return raw, nil
	}
	var notes []string
	out, changed := normalizeValue(s.Raw(), v, &notes)
	if !changed {
		return raw, nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw, nil
	}
	return b, notes
}

func normalizeValue(node map[string]any, v any, notes *[]string) (any, bool) {
	if node == nil {
		return v, false
	}
	switch val := v.(type) {
	case map[string]any:
		props, _ := node["properties"].(map[string]any)
		if len(props) == 0 {
			return v, false
		}
		changed := false
		// 先归一本层别名,再递归子字段(steps[].acceptance 等嵌套惯例同样处理)。
		targets := make([]string, 0, len(props))
		for name := range props {
			targets = append(targets, name)
		}
		sort.Strings(targets)
		for _, target := range targets {
			if _, ok := val[target]; ok {
				continue
			}
			for _, alias := range argAliases[target] {
				got, ok := val[alias]
				if !ok {
					continue
				}
				if _, isProp := props[alias]; isProp {
					continue // 别名本身是合法字段时不抢:语义以 schema 为准
				}
				val[target] = got
				delete(val, alias)
				*notes = append(*notes, fmt.Sprintf("%s→%s", alias, target))
				changed = true
				break
			}
		}
		for name, sub := range props {
			cur, ok := val[name]
			if !ok {
				continue
			}
			subNode, _ := sub.(map[string]any)
			if nv, ch := normalizeValue(subNode, cur, notes); ch {
				val[name] = nv
				changed = true
			}
		}
		return val, changed
	case []any:
		items, _ := node["items"].(map[string]any)
		if items == nil {
			return v, false
		}
		changed := false
		for i, item := range val {
			if nv, ch := normalizeValue(items, item, notes); ch {
				val[i] = nv
				changed = true
			}
		}
		return val, changed
	}
	return v, false
}

// aliasNote 把归一说明拼成给模型的一句提示。
func aliasNote(tool string, notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return fmt.Sprintf("【参数已归一】%s 的参数 %s;下次请直接用归一后的参数名。", tool, strings.Join(notes, "、"))
}

// validateArgsRich 在 schema 校验失败时给出可操作错误:缺什么、收到了什么
// 未知字段、未知字段最像哪个合法字段、以及一份必填参数骨架示例。
// 只报「缺少必填字段 new」时模型只能猜,真实会话里猜了 19 次。
func validateArgsRich(tool string, s *schema.Schema, raw json.RawMessage) error {
	if err := validateArgs(s, raw); err != nil {
		return seamerr.New(seamerr.ErrSchema, "tools", schemaHint(tool, s, raw, err), false)
	}
	return nil
}

func schemaHint(tool string, s *schema.Schema, raw json.RawMessage, cause error) string {
	var sb strings.Builder
	msg := cause.Error()
	if i := strings.LastIndex(msg, ": $"); i >= 0 {
		msg = msg[i+2:]
	}
	fmt.Fprintf(&sb, "工具 %s 参数不符合 schema: %s", tool, msg)
	props, _ := s.Raw()["properties"].(map[string]any)
	if len(props) == 0 {
		return sb.String()
	}
	var got map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &got)
	}
	known := make([]string, 0, len(props))
	for name := range props {
		known = append(known, name)
	}
	sort.Strings(known)
	var unknown []string
	for name := range got {
		if _, ok := props[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		sb.WriteString(";你传了未知字段 " + strings.Join(unknown, "、"))
		for _, u := range unknown {
			if guess := didYouMean(u, known); guess != "" {
				fmt.Fprintf(&sb, ";%s 是否指 %s?", u, guess)
			}
		}
	}
	sb.WriteString(";本工具参数: " + strings.Join(known, "/"))
	if example := argsExample(s.Raw()); example != "" {
		sb.WriteString(";示例: " + example)
	}
	return sb.String()
}

// didYouMean 先查别名表,再查编辑距离(≤2 或互为前缀)。
func didYouMean(got string, known []string) string {
	for _, name := range known {
		for _, alias := range argAliases[name] {
			if alias == got {
				return name
			}
		}
	}
	best, bestDist := "", 3
	for _, name := range known {
		d := editDistance(strings.ToLower(got), strings.ToLower(name))
		if strings.HasPrefix(strings.ToLower(got), strings.ToLower(name)) ||
			strings.HasPrefix(strings.ToLower(name), strings.ToLower(got)) {
			d = min(d, 2)
		}
		if d < bestDist {
			best, bestDist = name, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			cur[j] = min(min(cur[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// argsExample 按 required 字段生成骨架示例(值用类型占位,不编造业务内容)。
func argsExample(node map[string]any) string {
	props, _ := node["properties"].(map[string]any)
	required, _ := node["required"].([]any)
	if len(required) == 0 {
		return ""
	}
	parts := make([]string, 0, len(required))
	for _, r := range required {
		name, _ := r.(string)
		if name == "" {
			continue
		}
		typ := "string"
		if sub, ok := props[name].(map[string]any); ok {
			if t, ok := sub["type"].(string); ok {
				typ = t
			}
		}
		var placeholder string
		switch typ {
		case "integer", "number":
			placeholder = "0"
		case "boolean":
			placeholder = "false"
		case "array":
			placeholder = "[]"
		case "object":
			placeholder = "{}"
		default:
			placeholder = `"<` + name + `>"`
		}
		parts = append(parts, fmt.Sprintf("%q:%s", name, placeholder))
	}
	if len(parts) == 0 {
		return ""
	}
	return "{" + strings.Join(parts, ",") + "}"
}
