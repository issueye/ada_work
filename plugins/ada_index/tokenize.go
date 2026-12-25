package adaindex

import (
	"strings"
	"unicode"
)

// BM25 代码分词：标识符拆 camelCase / snake_case / 字母数字边界，
// 同时保留整标识符小写形式以便精确命中；CJK 连续段出单字 + 二元组。
// 查询与文档共用同一分词，保证两侧词形一致。

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x20000 && r <= 0x2A6DF) || (r >= 0x2A700 && r <= 0x2B73F) ||
		(r >= 0x2B740 && r <= 0x2B81F) || (r >= 0x2B820 && r <= 0x2CEAF) ||
		(r >= 0xF900 && r <= 0xFAFF) || (r >= 0x2F800 && r <= 0x2FA1F) ||
		(r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF)
}

func isIdentRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// tokenizeCode 把一段文本切成 BM25 词项（小写）。
func tokenizeCode(s string) []string {
	var out []string
	runes := []rune(s)
	i := 0
	for i < len(runes) {
		r := runes[i]
		switch {
		case isCJK(r):
			j := i
			for j < len(runes) && isCJK(runes[j]) {
				j++
			}
			seg := runes[i:j]
			for k, c := range seg {
				out = append(out, string(c))
				if k+1 < len(seg) {
					out = append(out, string(seg[k:k+2]))
				}
			}
			i = j
		case isIdentRune(r):
			j := i
			for j < len(runes) && isIdentRune(runes[j]) && !isCJK(runes[j]) {
				j++
			}
			out = appendIdentTokens(out, runes[i:j])
			i = j
		default:
			i++
		}
	}
	return out
}

// appendIdentTokens 拆一个标识符：整词（去下划线小写）+ 各分段小写。
// 分段规则：下划线、camelCase 边界、缩略词边界（HTTPResponse→HTTP+Response）、
// 字母与数字互转。
func appendIdentTokens(out []string, ident []rune) []string {
	// 先按下划线切段，空段丢弃。
	var segs [][]rune
	start := 0
	for i, r := range ident {
		if r == '_' {
			if i > start {
				segs = append(segs, ident[start:i])
			}
			start = i + 1
		}
	}
	if start < len(ident) {
		segs = append(segs, ident[start:])
	}
	if len(segs) == 0 {
		return out
	}
	var parts []string
	for _, seg := range segs {
		parts = append(parts, splitCamel(seg)...)
	}
	whole := strings.ToLower(strings.Join(parts, ""))
	if len(parts) > 1 && whole != "" {
		out = append(out, whole)
	}
	for _, p := range parts {
		if p != "" {
			out = append(out, strings.ToLower(p))
		}
	}
	return out
}

// splitCamel 按大小写与字母/数字边界切一段（不含下划线）。
func splitCamel(seg []rune) []string {
	var parts []string
	start := 0
	for i := 1; i < len(seg); i++ {
		prev, cur := seg[i-1], seg[i]
		boundary := false
		switch {
		case unicode.IsDigit(prev) != unicode.IsDigit(cur) &&
			(unicode.IsLetter(prev) || unicode.IsLetter(cur)):
			// 字母与数字互转：parse2xx → parse,2,xx
			boundary = true
		case unicode.IsLower(prev) && unicode.IsUpper(cur):
			boundary = true
		case unicode.IsUpper(prev) && unicode.IsUpper(cur) &&
			i+1 < len(seg) && unicode.IsLower(seg[i+1]):
			// 缩略词边界：HTTPResponse 在 R 前切
			boundary = true
		}
		if boundary {
			parts = append(parts, string(seg[start:i]))
			start = i
		}
	}
	parts = append(parts, string(seg[start:]))
	return parts
}

// buildTF 计算块的词频：正文词频 + 符号名加权 + 路径加权。
// 符号与路径是强信号，重复计数实现加权，DocLen 随之增长保持 BM25 归一。
func buildTF(text, symbol, path string) (map[string]int, int) {
	tf := map[string]int{}
	docLen := 0
	add := func(tokens []string, weight int) {
		for _, t := range tokens {
			tf[t] += weight
			docLen += weight
		}
	}
	add(tokenizeCode(text), 1)
	if symbol != "" {
		add(tokenizeCode(symbol), 3)
	}
	add(tokenizeCode(path), 2)
	return tf, docLen
}
