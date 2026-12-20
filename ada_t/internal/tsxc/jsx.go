package tsxc

import (
	"fmt"
	"strings"

	"github.com/issueye/ada_t/internal/expr"
	"github.com/issueye/ada_t/internal/templatec"
)

// jsxParser 把 template 的 JSX 子树静态降级为 templatec.InputToken。
// 它只认识 JSX 的元素/文本/属性/表达式容器语法；标签与属性语义全部由
// templatec 再校验，避免两套白名单漂移。
type jsxParser struct {
	src    string
	lines  lineIndex
	pos    int
	tokens []templatec.InputToken
}

func newJSXParser(src string, lines lineIndex, start int) *jsxParser {
	return &jsxParser{src: src, lines: lines, pos: start}
}

func (p *jsxParser) errAt(off int, code templatec.Code, format string, args ...any) *templatec.Error {
	line, col := p.lines.at(off)
	return &templatec.Error{Code: code, Line: line, Col: col, Message: fmt.Sprintf(format, args...)}
}

func (p *jsxParser) skipTagWS() int {
	i := p.pos
	for i < len(p.src) {
		switch p.src[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			p.pos = i
			return i
		}
	}
	p.pos = i
	return i
}

// parseRoot 解析 template 的单个根 JSX 元素。
func (p *jsxParser) parseRoot() error {
	if p.pos >= len(p.src) || p.src[p.pos] != '<' {
		return p.errAt(p.pos, templatec.CodeTemplate, "template 需要 JSX 元素")
	}
	if p.pos+1 < len(p.src) && p.src[p.pos+1] == '>' {
		return p.errAt(p.pos, templatec.CodeStruct, "template 必须是单个根元素，不支持 <>…</> 片段；请包一层 Column 或写一个根控件")
	}
	if err := p.parseElement(); err != nil {
		return err
	}
	return nil
}

// parseElement 递归解析一个元素，并按源码顺序追加 start / text / end token。
func (p *jsxParser) parseElement() error {
	start := p.pos
	startLine, startCol := p.lines.at(start)
	p.pos++ // <
	if p.pos >= len(p.src) {
		return p.errAt(start, templatec.CodeTemplate, "JSX 标签没有闭合")
	}
	if p.src[p.pos] == '!' || p.src[p.pos] == '/' {
		return p.errAt(start, templatec.CodeTemplate, "JSX 不支持注释/声明标签（注释写在 {…} 里）")
	}
	nameStart := p.pos
	for p.pos < len(p.src) && !isTagDelim(p.src[p.pos]) {
		p.pos++
	}
	name := p.src[nameStart:p.pos]
	if name == "" {
		return p.errAt(start, templatec.CodeTemplate, "JSX 标签缺少名称")
	}
	if strings.ContainsAny(name, ".:") {
		return p.errAt(nameStart, templatec.CodeTemplate, "标签 <%s> 不支持命名空间/成员访问；可用控件或包内组件名", name)
	}
	var attrs []templatec.InputAttr
	selfClose := false
	for {
		p.skipTagWS()
		if p.pos >= len(p.src) {
			return p.errAt(start, templatec.CodeTemplate, "标签 <%s> 没有闭合", name)
		}
		if p.src[p.pos] == '/' {
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '>' {
				p.pos += 2
				selfClose = true
				break
			}
			return p.errAt(p.pos, templatec.CodeTemplate, "自闭合标签缺少 '>'")
		}
		if p.src[p.pos] == '>' {
			p.pos++
			break
		}
		if p.src[p.pos] == '{' {
			return p.errAt(p.pos, templatec.CodeTemplate, "JSX 展开属性 {…} 不支持；请显式写属性或 a-bind/a-prop")
		}
		attrStart := p.pos
		for p.pos < len(p.src) && !isAttrDelim(p.src[p.pos]) {
			p.pos++
		}
		key := p.src[attrStart:p.pos]
		if key == "" {
			return p.errAt(attrStart, templatec.CodeTemplate, "标签 <%s> 的属性名非法", name)
		}
		attrLine, attrCol := p.lines.at(attrStart)
		p.skipTagWS()
		val := ""
		kind := "bool"
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
			p.skipTagWS()
			if p.pos >= len(p.src) {
				return p.errAt(p.pos, templatec.CodeTemplate, "属性 %s 缺少值", key)
			}
			switch p.src[p.pos] {
			case '"', '\'':
				quote := p.src[p.pos]
				p.pos++
				vStart := p.pos
				for p.pos < len(p.src) && p.src[p.pos] != quote {
					p.pos++
				}
				if p.pos >= len(p.src) {
					return p.errAt(attrStart, templatec.CodeTemplate, "属性 %s 的字符串值没有闭合", key)
				}
				val = p.src[vStart:p.pos]
				p.pos++
				kind = "string"
			case '{':
				open := p.pos
				close, ok := matchBrace(p.src, open)
				if !ok {
					return p.errAt(open, templatec.CodeTemplate, "属性 %s 的 JSX 表达式没有闭合", key)
				}
				raw := strings.TrimSpace(p.src[open+1 : close])
				if raw == "" {
					return p.errAt(open, templatec.CodeTemplate, "属性 %s 的表达式为空", key)
				}
				val = raw
				p.pos = close + 1
				kind = "expr"
			default:
				return p.errAt(p.pos, templatec.CodeTemplate, "属性 %s 的值只能是字符串或 {表达式}", key)
			}
		}
		lowerKey := key
		if kind == "expr" && !strings.HasPrefix(key, "a-") {
			// 普通 JSX 动态属性：控件 → a-bind:name，组件 → a-prop:name。
			// on* 保留原名，让 templatec 继续以 EUISECURITY 拒绝。
			if !(strings.HasPrefix(key, "on") && len(key) > 2) {
				if templatec.IsComponentTag(name) {
					lowerKey = "a-prop:" + key
				} else {
					lowerKey = "a-bind:" + key
				}
			}
		}
		attrs = append(attrs, templatec.InputAttr{Key: lowerKey, Val: val, Line: attrLine, Col: attrCol})
	}
	p.tokens = append(p.tokens, templatec.InputToken{
		Kind: "start", Name: name, SelfClose: selfClose, Attrs: attrs, Line: startLine, Col: startCol,
	})
	if selfClose {
		return nil
	}

	var pending []templatec.TextPart
	var pendingOpen int
	flush := func() {
		if len(pending) == 0 {
			return
		}
		line, col := p.lines.at(pendingOpen)
		p.tokens = append(p.tokens, templatec.InputToken{Kind: "text", Parts: pending, Line: line, Col: col})
		pending = nil
	}
	addPart := func(open int, part templatec.TextPart) {
		if len(pending) == 0 {
			pendingOpen = open
		}
		pending = append(pending, part)
	}

	for {
		if p.pos >= len(p.src) {
			return p.errAt(start, templatec.CodeTemplate, "标签 <%s> 没有闭合", name)
		}
		if strings.HasPrefix(p.src[p.pos:], "</") {
			flush()
			closeStart := p.pos
			p.pos += 2
			p.skipTagWS()
			cStart := p.pos
			for p.pos < len(p.src) && !isTagDelim(p.src[p.pos]) {
				p.pos++
			}
			cName := p.src[cStart:p.pos]
			p.skipTagWS()
			if p.pos >= len(p.src) || p.src[p.pos] != '>' {
				return p.errAt(closeStart, templatec.CodeTemplate, "关闭标签 </%s> 缺少 '>'", cName)
			}
			p.pos++
			if cName != name {
				return p.errAt(closeStart, templatec.CodeTemplate, "关闭标签 </%s> 与打开标签 <%s> 不匹配", cName, name)
			}
			cl, cc := p.lines.at(closeStart)
			p.tokens = append(p.tokens, templatec.InputToken{Kind: "end", Name: cName, Line: cl, Col: cc})
			return nil
		}
		switch p.src[p.pos] {
		case '<':
			flush()
			if err := p.parseElement(); err != nil {
				return err
			}
		case '{':
			open := p.pos
			close, ok := matchBrace(p.src, open)
			if !ok {
				return p.errAt(open, templatec.CodeTemplate, "JSX 表达式没有闭合")
			}
			raw := p.src[open+1 : close]
			p.pos = close + 1
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				return p.errAt(open, templatec.CodeTemplate, "空的 JSX 表达式 {}")
			}
			if skipTrivia(raw, 0) == len(raw) {
				continue // JSX 注释 {/* … */}
			}
			if strings.HasPrefix(trimmed, "...") {
				return p.errAt(open, templatec.CodeTemplate, "JSX 展开子节点 {…} 不支持")
			}
			ast, err := expr.Parse(trimmed)
			if err != nil {
				lead := len(raw) - len(strings.TrimLeft(raw, " \t\r\n"))
				msg := err.Error()
				if ee, ok := err.(*expr.Error); ok {
					msg = ee.Message
				}
				return p.errAt(open+1+lead, templatec.CodeExpr, "插值表达式错误: %s", msg)
			}
			addPart(open, templatec.TextPart{E: ast})
		default:
			tStart := p.pos
			for p.pos < len(p.src) && p.src[p.pos] != '<' && p.src[p.pos] != '{' {
				p.pos++
			}
			cleaned := cleanJSXText(p.src[tStart:p.pos])
			if cleaned != "" {
				addPart(tStart, templatec.TextPart{V: templatec.DecodeStaticText(cleaned)})
			}
		}
	}
}

func isTagDelim(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '/' || c == '>' || c == '<' || c == '{'
}

func isAttrDelim(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '=' || c == '/' || c == '>' || c == '<' || c == '{'
}

// cleanJSXText 按 JSX 文本规则去掉缩进/空行，并把跨行文本用单个空格连接；
// 首行前导与末行尾随空白保留（它们通常是词间空格）。
func cleanJSXText(raw string) string {
	lines := strings.Split(raw, "\n")
	lastNonEmpty := -1
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			lastNonEmpty = i
		}
	}
	if lastNonEmpty < 0 {
		return ""
	}
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			line = strings.TrimLeft(line, " \t\r")
		}
		if i < len(lines)-1 {
			line = strings.TrimRight(line, " \t\r")
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.WriteString(line)
		if i != lastNonEmpty {
			b.WriteByte(' ')
		}
	}
	return b.String()
}
