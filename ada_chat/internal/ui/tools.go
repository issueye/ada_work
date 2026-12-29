package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/app"
)

// toolPrimaryKeys 是每个工具最该露在外面的那个参数:一行标题里能看懂的
// 就是它(命令、路径、模式…),其余参数仍然只在展开后显示。
var toolPrimaryKeys = []string{
	"command", "cmd", "path", "file", "pattern", "query", "reason", "url", "name", "id", "preset",
}

// toolParamLine 把调用参数压成一行,跟在工具名后面。
//
// 只取**主参数**:run_shell 露出它自己声明的 title(旧记录没有 title 才回退命令),
// 读写露出路径。没有主参数的插件工具按 k=v 平铺(最多三个标量),这样新工具
// 不加配置也能看得懂。
// 值里的换行与连续空白压成单个空格——标题是一行,换行会把后面的状态挤走。
func toolParamLine(call *app.ToolCall) string {
	if call == nil || strings.TrimSpace(call.Args) == "" {
		return ""
	}
	args := parseToolArgs(call.Args)
	if args == nil {
		return ""
	}
	// title 是给模型用的卡片标题（新调用必传），不是要执行的命令；只对声明了该参数的
	// run_shell 生效，避免其他工具碰巧有 title 字段就被改了卡片摘要。
	if call.Name == "run_shell" {
		if title, ok := scalarArg(args["title"]); ok && title != "" {
			return title
		}
	}
	for _, key := range toolPrimaryKeys {
		if v, ok := scalarArg(args[key]); ok && v != "" {
			return v
		}
	}
	// 没有主参数:按字段名排序平铺,拼成「k=v」——顺序稳定,同一工具每次一样。
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, 3)
	for _, k := range keys {
		if len(parts) == 3 {
			parts = append(parts, "…")
			break
		}
		v, ok := scalarArg(args[k])
		if !ok || v == "" {
			continue
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, ", ")
}

// scalarArg 把参数值转成一行文本;对象/数组这类结构不展开(展开会把标题撑爆)。
func scalarArg(v any) (string, bool) {
	switch value := v.(type) {
	case string:
		return collapseSpace(value), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(value), true
	default:
		return "", false
	}
}

// collapseSpace 把换行与连续空白压成单个空格,并砍掉超长的值:
// 标题只显示一行,真正的完整参数在展开的卡片里。
func collapseSpace(s string) string {
	const maxRunes = 200
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// ToolParamLineForTest 暴露给外部测试的薄包装:只测「参数压成一行」这一件事,
// 不必为了断言标题文本去搭整套界面。
func ToolParamLineForTest(call *app.ToolCall) string { return toolParamLine(call) }

func toolTook(call *app.ToolCall) string {
	if call.State == app.ToolRunning {
		return ""
	}
	if call.Took <= 0 {
		return ""
	}
	if call.Took < time.Second {
		return strconv.Itoa(int(call.Took/time.Millisecond)) + "ms"
	}
	return strconv.FormatFloat(call.Took.Seconds(), 'f', 1, 64) + "s"
}

// toolResultPrefersMarkdown 只在结果确实带 Markdown 结构时才按报告排版，
// 避免把 shell 输出里的单换行当成段落空格。
func toolResultPrefersMarkdown(s string) bool {
	bullets, tableRows := 0, 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") ||
			strings.HasPrefix(t, "> ") || strings.HasPrefix(t, "```") {
			return true
		}
		if strings.HasPrefix(t, "|") {
			tableRows++
			if tableRows >= 2 {
				return true
			}
		}
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || toolOrderedListItem(t) {
			bullets++
			if bullets >= 2 {
				return true
			}
		}
	}
	return false
}

func toolOrderedListItem(t string) bool {
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && t[i+1] == ' '
}
