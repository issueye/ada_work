// Package tsxc 是 ada_t 的受限 TSX 组件前端（路线 A）。
//
// 一个组件文件就是普通 .tsx，但采用固定的静态外观契约：
//
//	export const template = (<Column>…JSX…</Column>)  // 必需：外观模板
//	export const style = `.hero { … }`                // 可选：scoped 令牌
//	export const i18n = { "zh-CN": { … } }            // 可选：文案（JSON 子集）
//	export default { name: 'Counter', setup(props, ctx) { … } }
//
// template 只做受限 JSX 到 RenderPlan 的静态降级：标签/属性仍走
// templatec 的 native 白名单，表达式仍是 expr 的受限 AST，事件仍是动作
// AST。它不是 React，也不在 setup/render 中执行任意 JSX 或 hooks。
// 提取器只解析顶层声明与 template 的 JSX，其余 TypeScript 原样交给 esbuild。
package tsxc

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/issueye/ada_t/internal/templatec"
)

// Source 是一个 TSX 组件的提取结果。
type Source struct {
	Name          string // default export 对象的 name；缺省为空，由编译层回退到文件名
	Template      []templatec.InputToken
	Script        []byte // 去掉 template/style/i18n 声明后的 TSX（保留原始行列）
	Style         string
	StyleLine     int
	HasStyle      bool
	I18n          string
	HasI18n       bool
	TemplateStart int
	TemplateEnd   int
}

// HasCode 报告剥离元数据后是否还剩可执行 TypeScript（注释/空白不算）。
func (s *Source) HasCode() bool {
	i := skipTrivia(string(s.Script), 0)
	return i < len(s.Script)
}

type span struct {
	start, end int
}

type extractor struct {
	src          string
	lines        lineIndex
	spans        []span
	name         string
	tokens       []templatec.InputToken
	style        string
	styleLine    int
	hasStyle     bool
	i18n         string
	hasI18n      bool
	hasTemplate  bool
	templateFrom int
	templateTo   int
}

// Extract 提取 TSX 组件源码。错误是 *templatec.Error，带源文件真实行列。
func Extract(src string) (*Source, error) {
	e := &extractor{src: src, lines: newLineIndex(src)}
	if err := e.scan(); err != nil {
		return nil, err
	}
	if !e.hasTemplate {
		return nil, e.errAt(0, templatec.CodeStruct, "缺少必需的 export const template = (<…>) 外观模板")
	}
	buf := []byte(src)
	for _, s := range e.spans {
		for i := s.start; i < s.end && i < len(buf); i++ {
			if buf[i] != '\n' && buf[i] != '\r' {
				buf[i] = ' '
			}
		}
	}
	return &Source{
		Name:          e.name,
		Template:      e.tokens,
		Script:        buf,
		Style:         e.style,
		StyleLine:     e.styleLine,
		HasStyle:      e.hasStyle,
		I18n:          e.i18n,
		HasI18n:       e.hasI18n,
		TemplateStart: e.templateFrom,
		TemplateEnd:   e.templateTo,
	}, nil
}

// lineIndex 预计算每行首字节偏移，行列均按字节计（与 templatec/expr 一致）。
type lineIndex []int

func newLineIndex(src string) lineIndex {
	starts := lineIndex{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (li lineIndex) at(off int) (line, col int) {
	if off < 0 {
		off = 0
	}
	lo, hi := 0, len(li)
	for lo < hi {
		mid := (lo + hi) / 2
		if li[mid] <= off {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo - 1
	if idx < 0 {
		idx = 0
	}
	return idx + 1, off - li[idx] + 1
}

func (e *extractor) errAt(off int, code templatec.Code, format string, args ...any) *templatec.Error {
	line, col := e.lines.at(off)
	return &templatec.Error{Code: code, Line: line, Col: col, Message: fmt.Sprintf(format, args...)}
}

// —— 顶层扫描：只找 depth=0 的 export 声明 ——

func (e *extractor) scan() error {
	src := e.src
	i := 0
	if strings.HasPrefix(src, "\xef\xbb\xbf") {
		i = 3
	}
	curly, paren, bracket := 0, 0, 0
	canRegex := true
	for i < len(src) {
		i = skipTrivia(src, i)
		if i >= len(src) {
			break
		}
		c := src[i]
		switch {
		case c == '\'' || c == '"':
			i = skipString(src, i)
			canRegex = false
		case c == '`':
			i = skipTemplate(src, i)
			canRegex = false
		case c == '/':
			if canRegex {
				i = skipRegex(src, i)
			} else {
				i++
				canRegex = true
			}
		case isJSIdentStart(c):
			start := i
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			if word == "export" && curly == 0 && paren == 0 && bracket == 0 {
				next, handled, err := e.handleExport(start, i)
				if err != nil {
					return err
				}
				if handled {
					i = next
					canRegex = false
					continue
				}
			}
			canRegex = keywordBeforeRegex(word)
		case c >= '0' && c <= '9':
			for i < len(src) && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			canRegex = false
		default:
			switch c {
			case '{':
				curly++
				canRegex = true
			case '}':
				if curly > 0 {
					curly--
				}
				canRegex = false
			case '(':
				paren++
				canRegex = true
			case ')':
				if paren > 0 {
					paren--
				}
				canRegex = false
			case '[':
				bracket++
				canRegex = true
			case ']':
				if bracket > 0 {
					bracket--
				}
				canRegex = false
			case '+', '-':
				if i+1 < len(src) && src[i+1] == c {
					i++
					canRegex = false // postfix x++ 后 / 是除法
				} else {
					canRegex = true
				}
			default:
				canRegex = true
			}
			i++
		}
	}
	return nil
}

// handleExport 识别 export const template/style/i18n；其它 export 交给普通扫描。
func (e *extractor) handleExport(start, wordEnd int) (int, bool, error) {
	src := e.src
	j := skipTrivia(src, wordEnd)
	next, endWord := readWordAt(src, j)
	if next == "default" {
		k := skipTrivia(src, endWord)
		if k < len(src) && src[k] == '{' {
			if name, ok := e.defaultObjectName(k); ok && e.name == "" {
				e.name = name
			}
		}
		return 0, false, nil
	}
	if next != "const" && next != "let" && next != "var" {
		return 0, false, nil
	}
	j = skipTrivia(src, endWord)
	name, nameEnd := readWordAt(src, j)
	if name != "template" && name != "style" && name != "i18n" {
		return 0, false, nil
	}
	if nameEnd == j {
		return 0, false, nil
	}
	eq := skipTrivia(src, nameEnd)
	if eq >= len(src) || src[eq] != '=' {
		return 0, false, e.errAt(j, templatec.CodeTemplate, "export const %s 需要直接等于其字面量值（不支持类型注解/解构）", name)
	}
	valStart := skipTrivia(src, eq+1)
	var valEnd int
	switch name {
	case "template":
		if e.hasTemplate {
			return 0, false, e.errAt(start, templatec.CodeStruct, "重复的 export const template")
		}
		tokens, jsxStart, jsxEnd, end, err := e.extractTemplate(valStart)
		if err != nil {
			return 0, false, err
		}
		e.hasTemplate = true
		e.tokens = tokens
		e.templateFrom, e.templateTo = jsxStart, jsxEnd
		valEnd = end
	case "style":
		if e.hasStyle {
			return 0, false, e.errAt(start, templatec.CodeStruct, "重复的 export const style")
		}
		val, line, end, err := e.extractStyle(valStart)
		if err != nil {
			return 0, false, err
		}
		e.hasStyle, e.style, e.styleLine = true, val, line
		valEnd = end
	case "i18n":
		if e.hasI18n {
			return 0, false, e.errAt(start, templatec.CodeStruct, "重复的 export const i18n")
		}
		if valStart >= len(src) || src[valStart] != '{' {
			return 0, false, e.errAt(valStart, templatec.CodeTemplate, "export const i18n 必须是 JSON 对象字面量")
		}
		close, ok := matchBrace(src, valStart)
		if !ok {
			return 0, false, e.errAt(valStart, templatec.CodeTemplate, "i18n 对象没有闭合")
		}
		e.hasI18n, e.i18n = true, src[valStart:close+1]
		valEnd = close + 1
	}
	valEnd = skipTrivia(src, valEnd)
	if valEnd < len(src) && src[valEnd] == ';' {
		valEnd++
	}
	e.spans = append(e.spans, span{start: start, end: valEnd})
	return valEnd, true, nil
}

// extractTemplate 读取 `export const template = (JSX)`，允许零到多层括号。
func (e *extractor) extractTemplate(valStart int) ([]templatec.InputToken, int, int, int, error) {
	src := e.src
	j := valStart
	parens := 0
	for j < len(src) && src[j] == '(' {
		parens++
		j = skipTrivia(src, j+1)
	}
	if j >= len(src) || src[j] != '<' {
		return nil, 0, 0, 0, e.errAt(j, templatec.CodeTemplate, "template 必须是静态 JSX，例如 export const template = (<Column>…</Column>)")
	}
	p := newJSXParser(src, e.lines, j)
	if err := p.parseRoot(); err != nil {
		return nil, 0, 0, 0, err
	}
	jsxEnd := p.pos
	k := skipTrivia(src, jsxEnd)
	for parens > 0 {
		if k < len(src) && src[k] == '<' {
			return nil, 0, 0, 0, e.errAt(k, templatec.CodeStruct, "根节点必须是单个元素(出现了多个顶层节点):请包一层 Column 再写")
		}
		if k >= len(src) || src[k] != ')' {
			return nil, 0, 0, 0, e.errAt(k, templatec.CodeTemplate, "template 的 JSX 外层括号没有闭合")
		}
		parens--
		k = skipTrivia(src, k+1)
	}
	return p.tokens, j, jsxEnd, k, nil
}

func (e *extractor) extractStyle(valStart int) (string, int, int, error) {
	src := e.src
	if valStart >= len(src) {
		return "", 0, 0, e.errAt(valStart, templatec.CodeTemplate, "export const style 缺少字符串值")
	}
	line, _ := e.lines.at(valStart)
	switch src[valStart] {
	case '`':
		val, end, ok, errOff := readTemplateValue(src, valStart)
		if !ok {
			if errOff < 0 {
				return "", 0, 0, e.errAt(valStart, templatec.CodeTemplate, "style 模板字符串没有闭合")
			}
			return "", 0, 0, e.errAt(errOff, templatec.CodeTemplate, "style 模板字符串不支持 ${} 插值")
		}
		return val, line, end, nil
	case '\'', '"':
		val, end, ok := readQuotedValue(src, valStart)
		if !ok {
			return "", 0, 0, e.errAt(valStart, templatec.CodeTemplate, "style 字符串没有闭合")
		}
		return val, line, end, nil
	default:
		return "", 0, 0, e.errAt(valStart, templatec.CodeTemplate, "export const style 必须是字符串或模板字符串字面量")
	}
}

// defaultObjectName 读取 `export default { name: 'X', ... }` 的一级 name 属性。
func (e *extractor) defaultObjectName(brace int) (string, bool) {
	src := e.src
	depth := 0
	canRegex := true
	for i := brace + 1; i < len(src); {
		i = skipTrivia(src, i)
		if i >= len(src) {
			return "", false
		}
		c := src[i]
		switch {
		case c == '\'' || c == '"':
			start := i
			i = skipString(src, i)
			if depth == 0 && strings.TrimSpace(src[start+1:i-1]) == "name" {
				k := skipTrivia(src, i)
				if k < len(src) && src[k] == ':' {
					v := skipTrivia(src, k+1)
					if v < len(src) && (src[v] == '\'' || src[v] == '"') {
						if s, _, ok := readQuotedValue(src, v); ok {
							return s, true
						}
					}
				}
			}
			canRegex = false
		case c == '`':
			i = skipTemplate(src, i)
			canRegex = false
		case c == '/':
			if canRegex {
				i = skipRegex(src, i)
			} else {
				i++
			}
			canRegex = !canRegex
		case isJSIdentStart(c):
			start := i
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			if depth == 0 && word == "name" {
				k := skipTrivia(src, i)
				if k < len(src) && src[k] == ':' {
					v := skipTrivia(src, k+1)
					if v < len(src) && (src[v] == '\'' || src[v] == '"') {
						if s, _, ok := readQuotedValue(src, v); ok {
							return s, true
						}
					}
				}
			}
			canRegex = keywordBeforeRegex(word)
		case c == '{':
			depth++
			i++
			canRegex = true
		case c == '}':
			if depth == 0 {
				return "", false
			}
			depth--
			i++
			canRegex = false
		default:
			i++
			canRegex = c != ')' && c != ']' && c != '+'
		}
	}
	return "", false
}

// —— 词法辅助 ——

func isJSIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isJSIdentPart(c byte) bool {
	return isJSIdentStart(c) || (c >= '0' && c <= '9')
}

func readWordAt(src string, i int) (string, int) {
	if i >= len(src) || !isJSIdentStart(src[i]) {
		return "", i
	}
	start := i
	for i < len(src) && isJSIdentPart(src[i]) {
		i++
	}
	return src[start:i], i
}

// keywordBeforeRegex 报告该标识符之后是否允许出现正则字面量（粗略 JS 规则）。
func keywordBeforeRegex(word string) bool {
	switch word {
	case "return", "throw", "case", "delete", "void", "typeof", "instanceof", "in", "of", "new", "yield", "await", "else", "do":
		return true
	}
	return false
}

// skipTrivia 跳过空白与 //、/* */ 注释。
func skipTrivia(src string, i int) int {
	for i < len(src) {
		c := src[i]
		switch c {
		case ' ', '\t', '\r', '\n', '\v', '\f':
			i++
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' && src[i] != '\r' {
					i++
				}
			} else if i+1 < len(src) && src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < len(src) {
					i += 2
				} else {
					i = len(src)
				}
			} else {
				return i
			}
		default:
			return i
		}
	}
	return i
}

// skipString 跳过单/双引号 JS 字符串（i 指向起始引号）。
func skipString(src string, i int) int {
	quote := src[i]
	i++
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
		case quote:
			return i + 1
		default:
			i++
		}
	}
	return len(src)
}

// skipTemplate 跳过完整模板字符串，包括其中的 ${…} 插值。
func skipTemplate(src string, i int) int {
	i++ // `
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
		case '`':
			return i + 1
		case '$':
			if i+1 < len(src) && src[i+1] == '{' {
				close, ok := matchBrace(src, i+1)
				if !ok {
					return len(src)
				}
				i = close + 1
				continue
			}
			i++
		default:
			i++
		}
	}
	return len(src)
}

// matchBrace 返回与 src[open]=='{' 匹配的 '}' 位置；处理字符串、模板与注释。
func matchBrace(src string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(src); {
		switch src[i] {
		case '"', '\'':
			i = skipString(src, i)
		case '`':
			i = skipTemplate(src, i)
		case '/':
			if i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*') {
				i = skipTrivia(src, i)
				continue
			}
			i++
		case '{':
			depth++
			i++
		case '}':
			depth--
			i++
			if depth == 0 {
				return i - 1, true
			}
		default:
			i++
		}
		if i > len(src) {
			return 0, false
		}
	}
	return 0, false
}

// skipRegex 跳过正则字面量与 flags（i 指向起始 /）。
func skipRegex(src string, i int) int {
	i++
	inClass := false
	for i < len(src) {
		c := src[i]
		if c == '\\' {
			i += 2
			continue
		}
		if c == '\n' || c == '\r' {
			return i
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		} else if c == '/' && !inClass {
			i++
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
			return i
		}
		i++
	}
	return i
}

// readQuotedValue 读取单/双引号字符串字面量并解码常见 JS 转义。
func readQuotedValue(src string, i int) (string, int, bool) {
	quote := src[i]
	i++
	var b strings.Builder
	for i < len(src) {
		c := src[i]
		if c == quote {
			return b.String(), i + 1, true
		}
		if c == '\\' {
			i++
			ok := decodeEscape(src, &i, &b)
			if !ok {
				return "", 0, false
			}
			continue
		}
		if c == '\n' || c == '\r' {
			return "", 0, false
		}
		b.WriteByte(c)
		i++
	}
	return "", 0, false
}

// readTemplateValue 读取模板字符串字面量（拒绝 ${} 插值）。
// 返回 errOff=-1 表示没有闭合，>=0 表示插值起始位置。
func readTemplateValue(src string, i int) (string, int, bool, int) {
	i++
	var b strings.Builder
	for i < len(src) {
		c := src[i]
		if c == '`' {
			return b.String(), i + 1, true, -1
		}
		if c == '$' && i+1 < len(src) && src[i+1] == '{' {
			return "", 0, false, i
		}
		if c == '\\' {
			i++
			ok := decodeEscape(src, &i, &b)
			if !ok {
				return "", 0, false, -1
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return "", 0, false, -1
}

// decodeEscape 解析反斜杠后的转义；i 指向反斜杠后第一个字符。
func decodeEscape(src string, ip *int, b *strings.Builder) bool {
	i := *ip
	if i >= len(src) {
		return false
	}
	c := src[i]
	switch c {
	case '\n':
		*ip = i + 1
		return true
	case '\r':
		if i+1 < len(src) && src[i+1] == '\n' {
			*ip = i + 2
		} else {
			*ip = i + 1
		}
		return true
	case 'n':
		b.WriteByte('\n')
		*ip = i + 1
	case 'r':
		b.WriteByte('\r')
		*ip = i + 1
	case 't':
		b.WriteByte('\t')
		*ip = i + 1
	case 'b':
		b.WriteByte('\b')
		*ip = i + 1
	case 'f':
		b.WriteByte('\f')
		*ip = i + 1
	case 'v':
		b.WriteByte('\v')
		*ip = i + 1
	case '0':
		b.WriteByte(0)
		*ip = i + 1
	case 'x':
		if i+2 >= len(src) {
			return false
		}
		v, err := strconv.ParseUint(src[i+1:i+3], 16, 8)
		if err != nil {
			return false
		}
		b.WriteByte(byte(v))
		*ip = i + 3
	case 'u':
		j := i + 1
		if j < len(src) && src[j] == '{' {
			k := strings.IndexByte(src[j+1:], '}')
			if k < 0 {
				return false
			}
			v, err := strconv.ParseUint(src[j+1:j+1+k], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return false
			}
			b.WriteRune(rune(v))
			*ip = j + 1 + k + 1
		} else {
			if j+4 > len(src) {
				return false
			}
			v, err := strconv.ParseUint(src[j:j+4], 16, 32)
			if err != nil {
				return false
			}
			b.WriteRune(rune(v))
			*ip = j + 4
		}
	default:
		b.WriteByte(c)
		*ip = i + 1
	}
	return true
}
