package tts

// 聚合 TTS 的朗读文本预处理：把 Markdown（报告、聊天消息、代码块、表格等）
// 转成适合 Edge TTS / SSML 及各厂商接口朗读的纯文本。
//
// 为什么要清洗：Markdown 的 #、**、反引号、竖线、尖括号、裸链接若直接送入
// SSML，轻则被逐字念出（「星号星号」「井号」），重则因未闭合标签或特殊字符
// 触发上游解析/审核错误。代码块与表格不逐行朗读，改为一句摘要占位。
//
// 该处理放在服务端入口，Web 试听、移动端聚合引擎与直接调用 /v1/audio/speech
// 的客户端都会自动生效；对已经清洗过的纯文本再次调用是幂等的。

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	cleanImageRe = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	cleanLinkRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	cleanURLRe   = regexp.MustCompile(`https?://\S+`)
	// 只剥离真正的 HTML 标签（< 后紧跟字母、/ 或 !），避免误伤 "a < b & c > d" 这类比较表达式。
	cleanHTMLRe   = regexp.MustCompile(`<[A-Za-z/!][^>]*>`)
	cleanHashRe   = regexp.MustCompile(`\b[0-9a-fA-F]{7,64}\b`)
	cleanPathRe   = regexp.MustCompile(`(?:[A-Za-z]:)?[\\/]?(?:[~.\w-]+[\\/])+[~.\w-]+`)
	cleanBoldRe   = regexp.MustCompile(`\*\*(.+?)\*\*|__(.+?)__`)
	cleanStrikeRe = regexp.MustCompile(`~~(.+?)~~`)
	cleanItalicRe = regexp.MustCompile(`\*([^*]+?)\*`)
)

// CleanText 把 Markdown 文本转为可朗读的纯文本，保留段落换行。
func CleanText(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = stripZeroWidth(s)
	lines := strings.Split(s, "\n")
	var blocks []string
	var para []string
	flush := func() {
		if len(para) == 0 {
			return
		}
		if text := strings.TrimSpace(strings.Join(para, "\n")); text != "" {
			blocks = append(blocks, text)
		}
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		// 代码围栏：不读代码内容，只读行数。
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			flush()
			fence := trimmed[:3]
			n := 0
			for i++; i < len(lines); i++ {
				if strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
					break
				}
				n++
			}
			blocks = append(blocks, fmt.Sprintf("代码块，%d 行。", n))
			continue
		}
		// GFM 表格：表头 + 分隔行 + 数据行，只读摘要。
		if isTableRow(trimmed) && i+1 < len(lines) && isTableSep(lines[i+1]) {
			flush()
			header := tableCells(trimmed)
			rows := 0
			for i += 2; i < len(lines) && isTableRow(strings.TrimSpace(lines[i])); i++ {
				rows++
			}
			i--
			text := fmt.Sprintf("表格，%d 行 %d 列", rows, len(header))
			if len(header) > 0 {
				text += "，表头是" + strings.Join(header, "、")
			}
			blocks = append(blocks, text+"。")
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		if isRule(trimmed) {
			flush()
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			flush()
			title := cleanInline(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			if title != "" {
				blocks = append(blocks, title)
			}
			continue
		}
		if text := cleanInline(stripLinePrefix(trimmed)); text != "" {
			para = append(para, text)
		}
	}
	flush()
	return strings.Join(blocks, "\n")
}

func stripZeroWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\uFEFF', '\u200B', '\u200C', '\u200D', '\u2060', '\uFE0F':
			return -1
		}
		return r
	}, s)
}

func isRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	for _, r := range s {
		if r != '-' && r != '*' && r != '_' && r != ' ' {
			return false
		}
	}
	return strings.Count(s, "-")+strings.Count(s, "*")+strings.Count(s, "_") >= 3
}

func isTableRow(s string) bool { return strings.Contains(s, "|") }

func isTableSep(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "-") || !strings.Contains(s, "|") {
		return false
	}
	for _, r := range s {
		if r != '|' && r != '-' && r != ':' && r != ' ' {
			return false
		}
	}
	return true
}

func tableCells(row string) []string {
	row = strings.Trim(strings.TrimSpace(row), "|")
	var cells []string
	for _, cell := range strings.Split(row, "|") {
		if text := cleanInline(strings.TrimSpace(cell)); text != "" {
			cells = append(cells, text)
		}
	}
	return cells
}

// stripLinePrefix 去掉引用/列表符号（可嵌套，如 "> - item"）。
func stripLinePrefix(s string) string {
	for {
		t := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(t, ">"):
			s = t[1:]
		case strings.HasPrefix(t, "- [ ] ") || strings.HasPrefix(t, "- [x] ") || strings.HasPrefix(t, "- [X] "):
			s = t[6:]
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "+ "):
			s = t[2:]
		default:
			if n := orderedPrefixLen(t); n > 0 {
				s = t[n:]
				continue
			}
			return t
		}
	}
}

func orderedPrefixLen(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 3 || i+1 >= len(s) {
		return 0
	}
	if (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return i + 2
	}
	return 0
}

// cleanInline 剥行内 Markdown 并做朗读化替换：图片跳过、链接只读文本、
// 反引号保留内容、加粗/斜体/删除线去标记、URL 跳过、路径只读文件名、
// 长哈希跳过、短哈希读作「提交」。
func cleanInline(s string) string {
	s = cleanImageRe.ReplaceAllString(s, "")
	s = cleanLinkRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "`", "")
	s = cleanURLRe.ReplaceAllString(s, "")
	s = cleanHTMLRe.ReplaceAllString(s, "")
	s = cleanBoldRe.ReplaceAllStringFunc(s, func(m string) string {
		if a := cleanBoldRe.FindStringSubmatch(m); a != nil {
			if a[1] != "" {
				return a[1]
			}
			return a[2]
		}
		return m
	})
	s = cleanStrikeRe.ReplaceAllString(s, "$1")
	s = cleanItalicRe.ReplaceAllString(s, "$1")
	s = cleanPathRe.ReplaceAllStringFunc(s, func(p string) string {
		base := p[strings.LastIndexAny(p, `/\`)+1:]
		if strings.Contains(base, ".") || hasLetter(p) && !isNumericPath(p) {
			return base
		}
		return p
	})
	s = cleanHashRe.ReplaceAllStringFunc(s, func(h string) string {
		hasDigit, hasLetter := false, false
		for _, r := range h {
			switch {
			case r >= '0' && r <= '9':
				hasDigit = true
			case r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F':
				hasLetter = true
			}
		}
		if !hasDigit || !hasLetter {
			return h
		}
		if len(h) > 12 {
			return ""
		}
		return "提交 " + strings.Join(strings.Split(h, ""), " ")
	})
	s = strings.ReplaceAll(s, "提交 提交 ", "提交 ")
	return strings.Join(strings.Fields(s), " ")
}

func hasLetter(s string) bool {
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func isNumericPath(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' || r == '/' || r == '\\' || r == '.' {
			continue
		}
		return false
	}
	return true
}
