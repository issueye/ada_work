package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 本文件是报告朗读的文本预处理：把 Markdown 报告转成适合 TTS 逐句
// 朗读的分句队列。纯函数，不碰 UI 与原生层，可单测。
//
// 取舍说明：
// - 代码块不读内容，只读「代码块，N 行」；表格不逐行读数据，
// 只读「表格，R 行 C 列，表头是……」（R 为数据行数），长报告
// 听摘要时数据行逐行读只会淹没结论，需要细节看屏幕。
// - 长哈希（>12 位十六进制，含 64 位 SHA256）跳过，短哈希（7–12 位，提交号样式）
// 读作「提交」+ 逐字，避免 TTS 把哈希读成一串怪音。
// - 路径只读文件名，URL 跳过，图片跳过，链接只读文本。

const (
	// speechSummaryMaxRunes 是摘要模式上限：取首段结论，约
	// 140–200 字并截断在句界。
	speechSummaryMaxRunes = 200
	// speechSentenceMaxRunes 是全文模式单句上限，超了在逗号等
	// 次级标点处再切，Kokoro 单句合成不至于太长。
	speechSentenceMaxRunes = 120
)

// speechBlock 是预处理中间块：heading 标题、para 段落（已剥
// Markdown 的纯文本，可含多行）。
type speechBlock struct {
	heading bool
	text    string
}

var (
	speechImageRe  = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	speechLinkRe   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	speechURLRe    = regexp.MustCompile(`https?://\S+`)
	speechHTMLRe   = regexp.MustCompile(`<[^>]+>`)
	speechHashRe   = regexp.MustCompile(`\b[0-9a-fA-F]{7,64}\b`)
	speechPathRe   = regexp.MustCompile(`(?:[A-Za-z]:)?(?:[~.\w-]+[\\/])+[~.\w-]+`)
	speechBoldRe   = regexp.MustCompile(`\*\*(.+?)\*\*`)
	speechStrikeRe = regexp.MustCompile(`~~(.+?)~~`)
	// 斜体只处理 *…*：_…_ 会误伤 snake_case 标识符，不剥。
	speechItalicRe = regexp.MustCompile(`\*([^*]+?)\*`)
)

// reportSpeechText 把 Markdown 报告转成分句队列。summaryOnly 时只取
// 首段结论（跳过标题，截断约 200 字在句界）；全文模式逐块分句
// （按。！？；与换行切，单句上限约 120 字再切）。
func reportSpeechText(md string, summaryOnly bool) []string {
	blocks := speechBlocks(md)
	if summaryOnly {
		for _, b := range blocks {
			if b.heading {
				continue
			}
			text := strings.Join(strings.Fields(b.text), " ")
			if text == "" {
				continue
			}
			return splitSpeechSentences(truncateSpeechSummary(text))
		}
		return nil
	}
	var out []string
	for _, b := range blocks {
		out = append(out, splitSpeechSentences(b.text)...)
	}
	return out
}

// truncateSpeechSummary 把首段结论截到约 200 字：优先在上限内的
// 最后一个句界（。！？；）处截断，没有句界才硬截并补句号。
func truncateSpeechSummary(text string) string {
	runes := []rune(text)
	if len(runes) <= speechSummaryMaxRunes {
		return text
	}
	cut := -1
	for i := 0; i < speechSummaryMaxRunes && i < len(runes); i++ {
		if strings.ContainsRune("。！？；", runes[i]) {
			cut = i
		}
	}
	if cut >= 80 {
		return string(runes[:cut+1])
	}
	return strings.TrimSpace(string(runes[:speechSummaryMaxRunes])) + "。"
}

// speechBlocks 按行扫描 Markdown，产出标题/段落块；代码块与表格
// 在这里就替换成一句占位说明。
func speechBlocks(md string) []speechBlock {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var blocks []speechBlock
	var para []string
	flush := func() {
		if len(para) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(para, "\n"))
		para = nil
		if text != "" {
			blocks = append(blocks, speechBlock{text: text})
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		// 代码围栏：数行数，只读占位。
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
			blocks = append(blocks, speechBlock{text: fmt.Sprintf("代码块，%d 行。", n)})
			continue
		}
		// 表格：表头行 + 分隔行（|---|）+ 数据行。
		if isSpeechTableRow(trimmed) && i+1 < len(lines) && isSpeechTableSep(lines[i+1]) {
			flush()
			header := speechTableCells(trimmed)
			rows := 0
			for i += 2; i < len(lines) && isSpeechTableRow(strings.TrimSpace(lines[i])); i++ {
				rows++
			}
			i-- // 外层循环还会 i++
			text := fmt.Sprintf("表格，%d 行 %d 列", rows, len(header))
			if len(header) > 0 {
				text += "，表头是" + strings.Join(header, "、")
			}
			blocks = append(blocks, speechBlock{text: text + "。"})
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		// 水平线跳过。
		if isSpeechRule(trimmed) {
			flush()
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			flush()
			title := cleanSpeechInline(strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			if title != "" {
				blocks = append(blocks, speechBlock{heading: true, text: title})
			}
			continue
		}
		text := cleanSpeechInline(stripSpeechLinePrefix(trimmed))
		if text != "" {
			para = append(para, text)
		}
	}
	flush()
	return blocks
}

func isSpeechRule(s string) bool {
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

func isSpeechTableRow(s string) bool {
	return strings.Contains(s, "|")
}

func isSpeechTableSep(s string) bool {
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

func speechTableCells(row string) []string {
	row = strings.Trim(strings.TrimSpace(row), "|")
	var cells []string
	for _, cell := range strings.Split(row, "|") {
		if text := cleanSpeechInline(strings.TrimSpace(cell)); text != "" {
			cells = append(cells, text)
		}
	}
	return cells
}

// stripSpeechLinePrefix 去掉引用/列表符号（可嵌套，如 "> - item"）。
func stripSpeechLinePrefix(s string) string {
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
			// 有序列表 "1. " / "2) "。
			if idx := speechOrderedPrefixLen(t); idx > 0 {
				s = t[idx:]
				continue
			}
			return t
		}
	}
}

func speechOrderedPrefixLen(s string) int {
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

// cleanSpeechInline 剥行内 Markdown 并做朗读化替换：图片跳过、
// 链接只读文本、行内代码保留文字、加粗/斜体/删除线去标记、
// URL 跳过、路径只读文件名、哈希按长短处理。
func cleanSpeechInline(s string) string {
	s = speechImageRe.ReplaceAllString(s, "")
	s = speechLinkRe.ReplaceAllString(s, "$1")
	// 行内代码保留文字：先摘掉反引号，内容继续走路径/哈希替换。
	s = strings.ReplaceAll(s, "`", "")
	s = speechURLRe.ReplaceAllString(s, "")
	s = speechHTMLRe.ReplaceAllString(s, "")
	s = speechBoldRe.ReplaceAllString(s, "$1")
	s = speechStrikeRe.ReplaceAllString(s, "$1")
	s = speechItalicRe.ReplaceAllString(s, "$1")
	s = speechPathRe.ReplaceAllStringFunc(s, func(p string) string {
		// 只把像路径的替换成文件名：末段带扩展名，或整段含
		// 字母目录；日期 2026/12/24、比例 0.8/1.0 不动。
		base := p[strings.LastIndexAny(p, `/\`)+1:]
		if strings.Contains(base, ".") || hasSpeechLetter(p) && !isSpeechNumericPath(p) {
			return base
		}
		return p
	})
	s = speechHashRe.ReplaceAllStringFunc(s, func(h string) string {
		// 纯数字或纯字母词（如 deadbeef）不是提交号，不动。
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
			return "" // 长哈希跳过
		}
		return "提交 " + strings.Join(strings.Split(h, ""), " ")
	})
	s = strings.ReplaceAll(s, "提交 提交 ", "提交 ")
	return strings.Join(strings.Fields(s), " ")
}

func hasSpeechLetter(s string) bool {
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func isSpeechNumericPath(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' || r == '/' || r == '\\' || r == '.' {
			continue
		}
		return false
	}
	return true
}

// splitSpeechSentences 按。！？；与换行切句，单句超上限时在
// ，、：处再切（找不到就硬切）。纯标点/空句丢弃。
func splitSpeechSentences(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		var cur strings.Builder
		flush := func() {
			s := strings.TrimSpace(cur.String())
			cur.Reset()
			if s != "" && hasSpeechContent(s) {
				out = append(out, capSpeechSentence(s)...)
			}
		}
		for _, r := range line {
			cur.WriteRune(r)
			if strings.ContainsRune("。！？；", r) {
				flush()
			}
		}
		flush()
	}
	return out
}

func hasSpeechContent(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("。！？；，、：·…—-—()（）[]\"'“”‘’ ", r) {
			return true
		}
	}
	return false
}

// capSpeechSentence 把超长句切到上限内：优先在上限内最后一个
// ，、：处切，其次硬切；切口不留孤立标点开头。
func capSpeechSentence(s string) []string {
	if utf8.RuneCountInString(s) <= speechSentenceMaxRunes {
		return []string{s}
	}
	runes := []rune(s)
	var out []string
	for len(runes) > speechSentenceMaxRunes {
		cut := -1
		for i := 0; i < speechSentenceMaxRunes; i++ {
			if strings.ContainsRune("，、：", runes[i]) {
				cut = i
			}
		}
		if cut < 40 {
			cut = speechSentenceMaxRunes - 1
			out = append(out, strings.TrimSpace(string(runes[:cut+1])))
			runes = runes[cut+1:]
		} else {
			out = append(out, strings.TrimSpace(string(runes[:cut+1])))
			runes = runes[cut+1:]
		}
		runes = []rune(strings.TrimLeft(string(runes), "，、： "))
	}
	if tail := strings.TrimSpace(string(runes)); tail != "" && hasSpeechContent(tail) {
		out = append(out, tail)
	}
	return out
}
