//go:build !mygo_tsx_prebuilt

// Package tsx lets MyGo applications be written in TSX/TypeScript and run on
// moejs (pure Go, zero cgo) directly against MyGo's retained native UI engine.
//
// Components run once to mount a retained tree of native ui.Elements—there is
// no virtual DOM and no JSON serialization on the UI path. Signals, memos,
// effects, styles, layout, hit-testing, animations and GPU painting run on
// MyGo's native Go engine.
package tsxbc

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Transpile compiles TSX/JSX source into TypeScript/JavaScript suitable for
// moejs.CompileTS. Line numbers are preserved 1-to-1 so syntax errors and
// runtime stack traces point at the original TSX lines.
//
// Files without JSX (no '<' character) are returned unchanged with zero
// allocations.
func Transpile(source string) (string, error) {
	if strings.IndexByte(source, '<') < 0 {
		return source, nil
	}
	t := &transpiler{
		src:         source,
		exprAllowed: true,
	}
	t.out.Grow(len(source) + len(source)/4)
	if err := t.scanTop(); err != nil {
		return "", err
	}
	return t.out.String(), nil
}

// TranspileError reports a JSX/TSX syntax error with 1-based line and column.
type TranspileError struct {
	Line    int
	Column  int
	Message string
}

func (e *TranspileError) Error() string {
	return fmt.Sprintf("tsx:%d:%d: %s", e.Line, e.Column, e.Message)
}

type transpiler struct {
	src         string
	pos         int
	exprAllowed bool
	out         strings.Builder
}

func (t *transpiler) errorAt(pos int, msg string) error {
	line, col := 1, 1
	for i := 0; i < pos && i < len(t.src); i++ {
		if t.src[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return &TranspileError{Line: line, Column: col, Message: msg}
}

func (t *transpiler) scanTop() error {
	return t.scanUntil(0)
}

// scanUntil scans JS/TS source until EOF (if stop == 0) or until an unmatched
// stop byte (e.g. '}' for JSX/template expressions).
func (t *transpiler) scanUntil(stop byte) error {
	braceDepth := 0
	for t.pos < len(t.src) {
		ch := t.src[t.pos]

		if stop != 0 && ch == stop && braceDepth == 0 {
			return nil
		}

		// Whitespace
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			t.out.WriteByte(ch)
			t.pos++
			continue
		}

		// Comments
		if ch == '/' && t.pos+1 < len(t.src) {
			next := t.src[t.pos+1]
			if next == '/' {
				t.scanLineComment()
				continue
			}
			if next == '*' {
				if err := t.scanBlockComment(); err != nil {
					return err
				}
				continue
			}
			if t.exprAllowed {
				if err := t.scanRegex(); err != nil {
					return err
				}
				t.exprAllowed = false
				continue
			}
		}

		// String literals
		if ch == '\'' || ch == '"' {
			if err := t.scanString(ch); err != nil {
				return err
			}
			t.exprAllowed = false
			continue
		}

		// Template literals (may contain JSX inside ${...})
		if ch == '`' {
			if err := t.scanTemplate(); err != nil {
				return err
			}
			t.exprAllowed = false
			continue
		}

		// Potential JSX opening tag or fragment
		if ch == '<' && t.exprAllowed && t.looksLikeJSX(t.pos) {
			if err := t.parseJSX(false); err != nil {
				return err
			}
			t.exprAllowed = false
			continue
		}

		// Identifiers & keywords
		if isIdentStart(ch) {
			start := t.pos
			t.pos++
			for t.pos < len(t.src) && isIdentPart(t.src[t.pos]) {
				t.pos++
			}
			word := t.src[start:t.pos]
			t.out.WriteString(word)
			t.exprAllowed = keywordAllowsExpr(word)
			continue
		}

		// Numbers
		if ch >= '0' && ch <= '9' {
			start := t.pos
			t.scanNumber()
			t.out.WriteString(t.src[start:t.pos])
			t.exprAllowed = false
			continue
		}

		// Braces
		if ch == '{' {
			braceDepth++
			t.out.WriteByte(ch)
			t.pos++
			t.exprAllowed = true
			continue
		}
		if ch == '}' {
			if braceDepth > 0 {
				braceDepth--
			}
			t.out.WriteByte(ch)
			t.pos++
			t.exprAllowed = true
			continue
		}

		// Multi-char operators that affect exprAllowed
		if ch == '=' && t.pos+1 < len(t.src) && t.src[t.pos+1] == '>' {
			t.out.WriteString("=>")
			t.pos += 2
			t.exprAllowed = true
			continue
		}
		if (ch == '+' || ch == '-') && t.pos+1 < len(t.src) && t.src[t.pos+1] == ch {
			t.out.WriteByte(ch)
			t.out.WriteByte(ch)
			t.pos += 2
			// Preserve exprAllowed: prefix ++/-- keeps true, postfix keeps false.
			continue
		}

		// Single punctuation / operator
		t.out.WriteByte(ch)
		t.pos++
		switch ch {
		case ')', ']':
			t.exprAllowed = false
		case '(', '[', ',', ';', ':', '?', '=', '!', '~', '+', '-', '*', '/', '%', '&', '|', '^', '<', '>':
			t.exprAllowed = true
		case '.':
			// After '.', member name follows (not JSX)
			t.exprAllowed = false
		}
	}
	if stop != 0 {
		return t.errorAt(t.pos, fmt.Sprintf("unterminated expression, expected %q", stop))
	}
	return nil
}

func (t *transpiler) scanLineComment() {
	start := t.pos
	t.pos += 2
	for t.pos < len(t.src) && t.src[t.pos] != '\n' {
		t.pos++
	}
	t.out.WriteString(t.src[start:t.pos])
}

func (t *transpiler) scanBlockComment() error {
	start := t.pos
	t.pos += 2
	for t.pos+1 < len(t.src) {
		if t.src[t.pos] == '*' && t.src[t.pos+1] == '/' {
			t.pos += 2
			t.out.WriteString(t.src[start:t.pos])
			return nil
		}
		t.pos++
	}
	return t.errorAt(start, "unterminated block comment")
}

func (t *transpiler) scanString(quote byte) error {
	start := t.pos
	t.pos++
	for t.pos < len(t.src) {
		ch := t.src[t.pos]
		if ch == '\\' {
			t.pos += 2
			continue
		}
		if ch == quote {
			t.pos++
			t.out.WriteString(t.src[start:t.pos])
			return nil
		}
		if ch == '\n' {
			return t.errorAt(start, "unterminated string literal")
		}
		t.pos++
	}
	return t.errorAt(start, "unterminated string literal")
}

func (t *transpiler) scanRegex() error {
	start := t.pos
	t.pos++ // skip '/'
	inClass := false
	for t.pos < len(t.src) {
		ch := t.src[t.pos]
		if ch == '\\' {
			t.pos += 2
			continue
		}
		if ch == '\n' {
			return t.errorAt(start, "unterminated regular expression")
		}
		if ch == '[' {
			inClass = true
		} else if ch == ']' {
			inClass = false
		} else if ch == '/' && !inClass {
			t.pos++
			for t.pos < len(t.src) && isIdentPart(t.src[t.pos]) {
				t.pos++
			}
			t.out.WriteString(t.src[start:t.pos])
			return nil
		}
		t.pos++
	}
	return t.errorAt(start, "unterminated regular expression")
}

func (t *transpiler) scanTemplate() error {
	start := t.pos
	t.out.WriteByte('`')
	t.pos++
	for t.pos < len(t.src) {
		ch := t.src[t.pos]
		if ch == '\\' {
			t.out.WriteByte(ch)
			t.pos++
			if t.pos < len(t.src) {
				t.out.WriteByte(t.src[t.pos])
				t.pos++
			}
			continue
		}
		if ch == '`' {
			t.out.WriteByte('`')
			t.pos++
			return nil
		}
		if ch == '$' && t.pos+1 < len(t.src) && t.src[t.pos+1] == '{' {
			t.out.WriteString("${")
			t.pos += 2
			saved := t.exprAllowed
			t.exprAllowed = true
			if err := t.scanUntil('}'); err != nil {
				return err
			}
			t.exprAllowed = saved
			if t.pos >= len(t.src) || t.src[t.pos] != '}' {
				return t.errorAt(start, "unterminated template expression")
			}
			t.out.WriteByte('}')
			t.pos++
			continue
		}
		t.out.WriteByte(ch)
		t.pos++
	}
	return t.errorAt(start, "unterminated template literal")
}

func (t *transpiler) scanNumber() {
	if t.src[t.pos] == '0' && t.pos+1 < len(t.src) {
		n := t.src[t.pos+1]
		if n == 'x' || n == 'X' || n == 'b' || n == 'B' || n == 'o' || n == 'O' {
			t.pos += 2
			for t.pos < len(t.src) && (isHexDigit(t.src[t.pos]) || t.src[t.pos] == '_') {
				t.pos++
			}
			if t.pos < len(t.src) && t.src[t.pos] == 'n' {
				t.pos++
			}
			return
		}
	}
	for t.pos < len(t.src) && ((t.src[t.pos] >= '0' && t.src[t.pos] <= '9') || t.src[t.pos] == '_') {
		t.pos++
	}
	if t.pos < len(t.src) && t.src[t.pos] == '.' {
		t.pos++
		for t.pos < len(t.src) && ((t.src[t.pos] >= '0' && t.src[t.pos] <= '9') || t.src[t.pos] == '_') {
			t.pos++
		}
	}
	if t.pos < len(t.src) && (t.src[t.pos] == 'e' || t.src[t.pos] == 'E') {
		t.pos++
		if t.pos < len(t.src) && (t.src[t.pos] == '+' || t.src[t.pos] == '-') {
			t.pos++
		}
		for t.pos < len(t.src) && ((t.src[t.pos] >= '0' && t.src[t.pos] <= '9') || t.src[t.pos] == '_') {
			t.pos++
		}
	}
	if t.pos < len(t.src) && t.src[t.pos] == 'n' {
		t.pos++
	}
}

// looksLikeJSX distinguishes a JSX element/fragment at pos ('<') from
// TypeScript generic arrow functions like `<T,>(x: T) => x` or
// `<T extends Foo>(x: T) => x` or `<T = string>(x: T) => x`.
func (t *transpiler) looksLikeJSX(pos int) bool {
	i := pos + 1
	if i >= len(t.src) {
		return false
	}
	// Fragment: <>
	if t.src[i] == '>' {
		return true
	}
	if !isIdentStart(t.src[i]) {
		return false
	}
	// Read identifier
	i++
	for i < len(t.src) && (isIdentPart(t.src[i]) || t.src[i] == '-') {
		i++
	}
	// Member expression tag: <UI.Button ...> is always JSX
	if i < len(t.src) && t.src[i] == '.' {
		return true
	}
	// Skip whitespace/comments after first ident
	j := skipWSAndComments(t.src, i)
	if j >= len(t.src) {
		return false
	}
	// `<T,>` or `<T = ...>` is a TypeScript generic parameter list, never JSX.
	if t.src[j] == ',' || t.src[j] == '=' {
		return false
	}
	// `<T extends Foo>` (not `<Tag extends="x">` or `<Tag extends={x}>` or `<Tag extends/>` or `<Tag extends>`)
	if strings.HasPrefix(t.src[j:], "extends") && (j+7 >= len(t.src) || !isIdentPart(t.src[j+7])) {
		k := skipWSAndComments(t.src, j+7)
		if k < len(t.src) && t.src[k] != '=' && t.src[k] != '/' && t.src[k] != '>' {
			return false
		}
	}
	return true
}

func skipWSAndComments(s string, i int) int {
	for i < len(s) {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '/' && i+1 < len(s) {
			if s[i+1] == '/' {
				i += 2
				for i < len(s) && s[i] != '\n' {
					i++
				}
				continue
			}
			if s[i+1] == '*' {
				i += 2
				for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
					i++
				}
				if i+1 < len(s) {
					i += 2
				}
				continue
			}
		}
		break
	}
	return i
}

// jsxNode represents a parsed JSX element or fragment.
type jsxNode struct {
	fragment bool
	tag      string // raw tag name, e.g. "Column", "UI.Button", "button"
	attrs    []jsxAttr
	children []jsxChild
	startPos int
	endPos   int
	newlines int // total '\n' inside [startPos, endPos)
}

type jsxAttr struct {
	spread bool
	name   string
	isBool bool   // shorthand `disabled`
	strVal string // quoted string value (already decoded)
	isStr  bool
	expr   string // transpiled JS/TS expression
}

type jsxChildKind uint8

const (
	childText jsxChildKind = iota
	childExpr
	childElem
)

type jsxChild struct {
	kind jsxChildKind
	text string
	expr string
	elem *jsxNode
}

// parseJSX parses a JSX element/fragment at t.pos and writes its compiled JS/TS
// code to t.out while preserving exact line count.
func (t *transpiler) parseJSX(direct bool) error {
	start := t.pos
	node, err := t.readJSXNode()
	if err != nil {
		return err
	}
	node.startPos = start
	node.endPos = t.pos
	node.newlines = strings.Count(t.src[start:t.pos], "\n")

	var buf strings.Builder
	emitJSXNode(&buf, node, direct)
	emitted := buf.String()
	emittedNL := strings.Count(emitted, "\n")

	// Preserve exact line numbers: pad missing newlines inside a trailing
	// comment or before the closing ')' so ASI is never broken.
	if emittedNL < node.newlines {
		pad := strings.Repeat("\n", node.newlines-emittedNL)
		if idx := strings.LastIndexByte(emitted, ')'); idx >= 0 {
			emitted = emitted[:idx] + pad + emitted[idx:]
		} else {
			emitted += "/*" + pad + "*/"
		}
	}
	t.out.WriteString(emitted)
	return nil
}

func (t *transpiler) readJSXNode() (*jsxNode, error) {
	openPos := t.pos
	if t.pos >= len(t.src) || t.src[t.pos] != '<' {
		return nil, t.errorAt(t.pos, "expected '<'")
	}
	t.pos++

	// Fragment <>...</>
	if t.pos < len(t.src) && t.src[t.pos] == '>' {
		t.pos++
		node := &jsxNode{fragment: true}
		if err := t.readJSXChildren(node, ""); err != nil {
			return nil, err
		}
		return node, nil
	}

	// Read tag name (e.g. Column, UI.Button, h1, my-tag)
	tagStart := t.pos
	if t.pos >= len(t.src) || !isIdentStart(t.src[t.pos]) {
		return nil, t.errorAt(t.pos, "expected JSX tag name")
	}
	t.pos++
	for t.pos < len(t.src) && (isIdentPart(t.src[t.pos]) || t.src[t.pos] == '-' || t.src[t.pos] == '.') {
		t.pos++
	}
	tag := t.src[tagStart:t.pos]
	node := &jsxNode{tag: tag}

	// Read attributes
	for {
		t.pos = skipWSAndComments(t.src, t.pos)
		if t.pos >= len(t.src) {
			return nil, t.errorAt(openPos, fmt.Sprintf("unterminated JSX tag <%s>", tag))
		}
		// Self-closing />
		if t.src[t.pos] == '/' {
			if t.pos+1 >= len(t.src) || t.src[t.pos+1] != '>' {
				return nil, t.errorAt(t.pos, "expected '>' after '/' in self-closing JSX tag")
			}
			t.pos += 2
			return node, nil
		}
		// End of opening tag >
		if t.src[t.pos] == '>' {
			t.pos++
			break
		}
		// Spread attribute {...expr}
		if t.src[t.pos] == '{' {
			t.pos++
			expr, err := t.readJSXExpr()
			if err != nil {
				return nil, err
			}
			trimmed := strings.TrimSpace(expr)
			if !strings.HasPrefix(trimmed, "...") {
				return nil, t.errorAt(t.pos, "expected spread attribute {...expr}")
			}
			node.attrs = append(node.attrs, jsxAttr{
				spread: true,
				expr:   strings.TrimSpace(trimmed[3:]),
			})
			continue
		}
		// Named attribute
		if !isIdentStart(t.src[t.pos]) {
			return nil, t.errorAt(t.pos, fmt.Sprintf("unexpected character %q in JSX tag <%s>", t.src[t.pos], tag))
		}
		nameStart := t.pos
		t.pos++
		for t.pos < len(t.src) && (isIdentPart(t.src[t.pos]) || t.src[t.pos] == '-') {
			t.pos++
		}
		attrName := t.src[nameStart:t.pos]
		t.pos = skipWSAndComments(t.src, t.pos)
		if t.pos >= len(t.src) || t.src[t.pos] != '=' {
			// Boolean shorthand attribute
			node.attrs = append(node.attrs, jsxAttr{name: attrName, isBool: true})
			continue
		}
		t.pos++ // skip '='
		t.pos = skipWSAndComments(t.src, t.pos)
		if t.pos >= len(t.src) {
			return nil, t.errorAt(t.pos, "expected JSX attribute value")
		}
		ch := t.src[t.pos]
		if ch == '"' || ch == '\'' {
			val, err := t.readJSXString(ch)
			if err != nil {
				return nil, err
			}
			node.attrs = append(node.attrs, jsxAttr{name: attrName, isStr: true, strVal: decodeJSXEntities(val)})
		} else if ch == '{' {
			t.pos++
			expr, err := t.readJSXExpr()
			if err != nil {
				return nil, err
			}
			node.attrs = append(node.attrs, jsxAttr{name: attrName, expr: strings.TrimSpace(expr)})
		} else if ch == '<' {
			// JSX element directly as attribute value (rare but valid in JSX)
			sub := transpiler{src: t.src, pos: t.pos, exprAllowed: true}
			if err := sub.parseJSX(false); err != nil {
				return nil, err
			}
			t.pos = sub.pos
			node.attrs = append(node.attrs, jsxAttr{name: attrName, expr: sub.out.String()})
		} else {
			return nil, t.errorAt(t.pos, fmt.Sprintf("invalid JSX attribute value starting with %q", ch))
		}
	}

	if err := t.readJSXChildren(node, tag); err != nil {
		return nil, err
	}
	return node, nil
}

func (t *transpiler) readJSXString(quote byte) (string, error) {
	start := t.pos
	t.pos++
	valStart := t.pos
	for t.pos < len(t.src) {
		if t.src[t.pos] == quote {
			val := t.src[valStart:t.pos]
			t.pos++
			return val, nil
		}
		t.pos++
	}
	return "", t.errorAt(start, "unterminated JSX attribute string")
}

// readJSXExpr reads and recursively transpiles a JS/TS expression inside `{...}`
// (with opening `{` already consumed) and consumes the closing `}`.
func (t *transpiler) readJSXExpr() (string, error) {
	sub := transpiler{
		src:         t.src,
		pos:         t.pos,
		exprAllowed: true,
	}
	if err := sub.scanUntil('}'); err != nil {
		return "", err
	}
	if sub.pos >= len(t.src) || t.src[sub.pos] != '}' {
		return "", t.errorAt(t.pos, "unterminated JSX expression '{'")
	}
	t.pos = sub.pos + 1
	return sub.out.String(), nil
}

func (t *transpiler) readJSXChildren(node *jsxNode, expectedTag string) error {
	for t.pos < len(t.src) {
		ch := t.src[t.pos]
		if ch == '<' {
			// Closing tag </Tag> or </>
			if t.pos+1 < len(t.src) && t.src[t.pos+1] == '/' {
				closeStart := t.pos
				t.pos += 2
				t.pos = skipWSAndComments(t.src, t.pos)
				nameStart := t.pos
				for t.pos < len(t.src) && t.src[t.pos] != '>' && t.src[t.pos] != ' ' && t.src[t.pos] != '\t' && t.src[t.pos] != '\r' && t.src[t.pos] != '\n' {
					t.pos++
				}
				closeTag := t.src[nameStart:t.pos]
				t.pos = skipWSAndComments(t.src, t.pos)
				if t.pos >= len(t.src) || t.src[t.pos] != '>' {
					return t.errorAt(closeStart, "expected '>' in JSX closing tag")
				}
				t.pos++
				if closeTag != expectedTag {
					if expectedTag == "" {
						return t.errorAt(closeStart, fmt.Sprintf("expected closing fragment </>, got </%s>", closeTag))
					}
					return t.errorAt(closeStart, fmt.Sprintf("expected closing tag </%s>, got </%s>", expectedTag, closeTag))
				}
				return nil
			}
			// Nested JSX element/fragment
			child, err := t.readJSXNode()
			if err != nil {
				return err
			}
			node.children = append(node.children, jsxChild{kind: childElem, elem: child})
			continue
		}
		if ch == '{' {
			t.pos++
			expr, err := t.readJSXExpr()
			if err != nil {
				return err
			}
			cleaned := stripCommentsAndSpace(expr)
			if cleaned == "" {
				// JSX comment {/* ... */} — skip completely
				continue
			}
			node.children = append(node.children, jsxChild{kind: childExpr, expr: strings.TrimSpace(expr)})
			continue
		}
		// JSX text until '<' or '{'
		textStart := t.pos
		for t.pos < len(t.src) && t.src[t.pos] != '<' && t.src[t.pos] != '{' {
			t.pos++
		}
		raw := t.src[textStart:t.pos]
		text := cleanJSXText(raw)
		if text != "" {
			node.children = append(node.children, jsxChild{kind: childText, text: text})
		}
	}
	if expectedTag == "" {
		return t.errorAt(t.pos, "unterminated JSX fragment <>")
	}
	return t.errorAt(t.pos, fmt.Sprintf("unterminated JSX element <%s>", expectedTag))
}

// cleanJSXText implements standard JSX whitespace collapsing and HTML entity
// decoding (matching Babel / TypeScript / esbuild).
func cleanJSXText(raw string) string {
	if !strings.ContainsAny(raw, "\n\r") {
		if !strings.ContainsRune(raw, '&') {
			return raw
		}
		return decodeJSXEntities(raw)
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var parts []string
	lastNonEmpty := -1
	for i, line := range lines {
		if strings.Trim(line, " \t") != "" {
			lastNonEmpty = i
		}
	}
	if lastNonEmpty < 0 {
		return ""
	}
	for i, line := range lines {
		isFirst := i == 0
		isLast := i == len(lines)-1
		if !isFirst {
			line = strings.TrimLeft(line, " \t")
		}
		if !isLast {
			line = strings.TrimRight(line, " \t")
		}
		if line == "" {
			continue
		}
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		return ""
	}
	return decodeJSXEntities(strings.Join(parts, " "))
}

func decodeJSXEntities(s string) string {
	if strings.IndexByte(s, '&') < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '&' {
			semi := strings.IndexByte(s[i:], ';')
			if semi > 1 && semi < 12 {
				ent := s[i+1 : i+semi]
				if r, ok := decodeEntity(ent); ok {
					b.WriteString(r)
					i += semi + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func decodeEntity(ent string) (string, bool) {
	switch ent {
	case "amp":
		return "&", true
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "quot":
		return "\"", true
	case "apos":
		return "'", true
	case "nbsp":
		return "\u00a0", true
	case "copy":
		return "©", true
	case "mdash":
		return "—", true
	case "ndash":
		return "–", true
	case "hellip":
		return "…", true
	case "times":
		return "×", true
	case "minus":
		return "−", true
	}
	if len(ent) > 1 && ent[0] == '#' {
		var code uint64
		var err error
		if ent[1] == 'x' || ent[1] == 'X' {
			code, err = strconv.ParseUint(ent[2:], 16, 32)
		} else {
			code, err = strconv.ParseUint(ent[1:], 10, 32)
		}
		if err == nil && utf8.ValidRune(rune(code)) {
			return string(rune(code)), true
		}
	}
	return "", false
}

// emitJSXNode emits compiled TypeScript/JavaScript for a parsed JSX node.
//
// When direct == true (inside a parent's children callback), it emits an
// immediate __mount(...) call (zero extra closure). When direct == false
// (value position, e.g. return value, variable, prop), it emits a lazy
// __jsx(() => ...) mountable so elements never mount prematurely.
func emitJSXNode(b *strings.Builder, node *jsxNode, direct bool) {
	if node.fragment {
		if direct {
			emitChildStatements(b, node.children)
			return
		}
		b.WriteString("__jsx(() => { ")
		emitChildStatements(b, node.children)
		b.WriteString(" })")
		return
	}

	if !direct {
		b.WriteString("__jsx(() => ")
	}
	b.WriteString("__mount(")
	emitTagExpr(b, node.tag)
	b.WriteString(", ")
	emitAttrs(b, node.attrs)

	if len(node.children) > 0 {
		b.WriteString(", ")
		emitChildrenArg(b, node.tag, node.children)
	}
	b.WriteByte(')')
	if !direct {
		b.WriteByte(')')
	}
}

func emitTagExpr(b *strings.Builder, tag string) {
	// Lowercase tag without dots (e.g. "column", "text", "button") -> intrinsic string.
	if len(tag) > 0 && tag[0] >= 'a' && tag[0] <= 'z' && !strings.ContainsRune(tag, '.') {
		b.WriteString(strconv.Quote(tag))
		return
	}
	b.WriteString(tag)
}

func emitAttrs(b *strings.Builder, attrs []jsxAttr) {
	if len(attrs) == 0 {
		b.WriteString("null")
		return
	}
	hasSpread := false
	for _, a := range attrs {
		if a.spread {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		emitAttrObject(b, attrs)
		return
	}
	// Preserve reactive getters across spreads with __mergeProps(...)
	b.WriteString("__mergeProps(")
	first := true
	var group []jsxAttr
	flush := func() {
		if len(group) == 0 {
			return
		}
		if !first {
			b.WriteString(", ")
		}
		first = false
		emitAttrObject(b, group)
		group = nil
	}
	for _, a := range attrs {
		if a.spread {
			flush()
			if !first {
				b.WriteString(", ")
			}
			first = false
			b.WriteString(a.expr)
		} else {
			group = append(group, a)
		}
	}
	flush()
	b.WriteByte(')')
}

func emitAttrObject(b *strings.Builder, attrs []jsxAttr) {
	b.WriteString("{ ")
	for i, a := range attrs {
		if i > 0 {
			b.WriteString(", ")
		}
		key := formatPropKey(a.name)
		if a.isBool {
			b.WriteString(key)
			b.WriteString(": true")
			continue
		}
		if a.isStr {
			b.WriteString(key)
			b.WriteString(": ")
			b.WriteString(strconv.Quote(a.strVal))
			continue
		}
		// Special fine-grained handling for style={{ ... }}
		if a.name == "style" {
			if objLit, ok := compileStyleObjectLiteral(a.expr); ok {
				b.WriteString("style: ")
				b.WriteString(objLit)
				continue
			}
		}
		// Event handlers, ref, key, and static expressions stay plain data properties.
		if isEventAttr(a.name) || a.name == "ref" || a.name == "key" || !isDynamicExpr(a.expr) {
			b.WriteString(key)
			b.WriteString(": ")
			b.WriteString(a.expr)
			continue
		}
		// Reactive getter property: works identically for built-in elements
		// (inspected via GetOwnProperty without eager evaluation) AND custom
		// components (propagates reactivity through props.foo).
		b.WriteString("get ")
		b.WriteString(key)
		b.WriteString("() { return ")
		b.WriteString(a.expr)
		b.WriteString(" }")
	}
	b.WriteString(" }")
}

// compileStyleObjectLiteral checks if expr is a plain `{ ... }` object literal
// and turns only its dynamic property values into reactive getters, leaving
// static style properties as plain data parsed once at mount time.
func compileStyleObjectLiteral(expr string) (string, bool) {
	s := strings.TrimSpace(expr)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return "", false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return "{}", true
	}
	parts, ok := splitTopLevelObjectProps(inner)
	if !ok {
		return "", false
	}
	var out strings.Builder
	out.WriteString("{ ")
	for i, p := range parts {
		if i > 0 {
			out.WriteString(", ")
		}
		if p.spread {
			// Spread inside style object — cannot safely split per-property if
			// dynamic; bail out and let outer attr handler decide.
			return "", false
		}
		if p.shorthand {
			if isDynamicExpr(p.key) {
				out.WriteString("get ")
				out.WriteString(p.key)
				out.WriteString("() { return ")
				out.WriteString(p.key)
				out.WriteString(" }")
			} else {
				out.WriteString(p.key)
			}
			continue
		}
		if isPseudoStyleKey(p.rawKey) {
			if nested, ok := compileStyleObjectLiteral(p.val); ok {
				out.WriteString(p.key)
				out.WriteString(": ")
				out.WriteString(nested)
				continue
			}
		}
		if isDynamicExpr(p.val) {
			out.WriteString("get ")
			out.WriteString(p.key)
			out.WriteString("() { return ")
			out.WriteString(p.val)
			out.WriteString(" }")
		} else {
			out.WriteString(p.key)
			out.WriteString(": ")
			out.WriteString(p.val)
		}
	}
	out.WriteString(" }")
	return out.String(), true
}

func isPseudoStyleKey(k string) bool {
	switch k {
	case "hover", "pressed", "active", "focused", "focusVisible", "focusWithin",
		"disabled", "checked", "invalid", "groupHover", "groupPressed",
		"groupFocusWithin", "enter", "exit":
		return true
	}
	return false
}

type objProp struct {
	spread    bool
	shorthand bool
	key       string
	rawKey    string
	val       string
}

func splitTopLevelObjectProps(inner string) ([]objProp, bool) {
	var props []objProp
	i := 0
	for i < len(inner) {
		i = skipWSAndComments(inner, i)
		if i >= len(inner) {
			break
		}
		if strings.HasPrefix(inner[i:], "...") {
			return nil, false
		}
		// Find top-level ',' ending this property
		start := i
		colon := -1
		depth := 0
		for i < len(inner) {
			ch := inner[i]
			if ch == '\'' || ch == '"' || ch == '`' {
				i = skipStringLike(inner, i)
				continue
			}
			if ch == '/' && i+1 < len(inner) && (inner[i+1] == '/' || inner[i+1] == '*') {
				i = skipWSAndComments(inner, i)
				continue
			}
			switch ch {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			case ':':
				if depth == 0 && colon < 0 {
					colon = i
				}
			case ',':
				if depth == 0 {
					goto doneProp
				}
			}
			i++
		}
	doneProp:
		valEnd := i
		seg := strings.TrimSpace(inner[start:valEnd])
		if i < len(inner) && inner[i] == ',' {
			i++
		}
		if seg == "" {
			continue
		}
		if colon < 0 {
			// Shorthand or getter/method — bail if getter/method
			if strings.ContainsAny(seg, " (") {
				return nil, false
			}
			props = append(props, objProp{shorthand: true, key: seg, rawKey: seg})
			continue
		}
		keyStr := strings.TrimSpace(inner[start:colon])
		valStr := strings.TrimSpace(inner[colon+1 : valEnd])
		// Computed keys [k]: v -> bail out cleanly
		if strings.HasPrefix(keyStr, "[") {
			return nil, false
		}
		rawKey := strings.Trim(keyStr, `"'`)
		props = append(props, objProp{key: keyStr, rawKey: rawKey, val: valStr})
	}
	return props, true
}

func isTextBearingTag(tag string) bool {
	switch tag {
	case "Text", "text", "Button", "button", "PrimaryButton", "primaryButton",
		"Badge", "badge", "Link", "link":
		return true
	}
	return false
}

func emitChildrenArg(b *strings.Builder, tag string, children []jsxChild) {
	// Two-child elements (Split panes, Popover anchor/panel) need each
	// child as its own mount thunk, not one combined block.
	if tag == "Split" || tag == "Popover" || tag == "split" || tag == "popover" {
		b.WriteString("[")
		for i, c := range children {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("__jsx(() => { ")
			emitChildStatements(b, []jsxChild{c})
			b.WriteString(" })")
		}
		b.WriteString("]")
		return
	}
	// Fast path 1: single static text child -> plain string literal (zero closure!).
	if len(children) == 1 && children[0].kind == childText {
		b.WriteString(strconv.Quote(children[0].text))
		return
	}

	// Fast path 2: single function-literal child (e.g. <For>{(item, i) => ...}</For>
	// or <List>{(item, row) => ...}</List>) -> pass render function directly!
	if len(children) == 1 && children[0].kind == childExpr && isFunctionLiteral(children[0].expr) {
		b.WriteString(children[0].expr)
		return
	}

	// Fast path 3: text-bearing element whose children are all text/expressions
	// (no direct JSX element children).
	allTextOrExpr := true
	anyDynamic := false
	for _, c := range children {
		if c.kind == childElem {
			allTextOrExpr = false
			break
		}
		if c.kind == childExpr && isDynamicExpr(c.expr) {
			anyDynamic = true
		}
	}
	if allTextOrExpr && isTextBearingTag(tag) {
		if len(children) == 1 && children[0].kind == childExpr {
			if anyDynamic {
				b.WriteString("() => ")
				b.WriteString(children[0].expr)
			} else {
				b.WriteString(children[0].expr)
			}
			return
		}
		if anyDynamic {
			b.WriteString("() => __concat(")
		} else {
			b.WriteString("__concat(")
		}
		for i, c := range children {
			if i > 0 {
				b.WriteString(", ")
			}
			if c.kind == childText {
				b.WriteString(strconv.Quote(c.text))
			} else {
				b.WriteString(c.expr)
			}
		}
		b.WriteByte(')')
		return
	}

	// General container children: emit a single lazy __jsx mount block so every
	// direct JSX child mounts straight onto Go's ui parent stack with ZERO VDOM,
	// and widgets like Button or custom components can tell mount blocks from
	// reactive text thunks in O(1).
	b.WriteString("__jsx(() => { ")
	emitChildStatements(b, children)
	b.WriteString(" })")
}

func emitChildStatements(b *strings.Builder, children []jsxChild) {
	for i, c := range children {
		if i > 0 {
			b.WriteString("; ")
		}
		switch c.kind {
		case childElem:
			emitJSXNode(b, c.elem, true)
		case childText:
			b.WriteString("__textNode(")
			b.WriteString(strconv.Quote(c.text))
			b.WriteByte(')')
		case childExpr:
			if isDynamicExpr(c.expr) {
				b.WriteString("__dyn(() => ")
				b.WriteString(c.expr)
				b.WriteByte(')')
			} else {
				b.WriteString("__child(")
				b.WriteString(c.expr)
				b.WriteByte(')')
			}
		}
	}
}

func isEventAttr(name string) bool {
	return len(name) >= 3 && name[0] == 'o' && name[1] == 'n' && name[2] >= 'A' && name[2] <= 'Z'
}

func formatPropKey(name string) string {
	if strings.ContainsRune(name, '-') {
		return strconv.Quote(name)
	}
	return name
}

// isDynamicExpr reports whether expr might read a reactive signal or reactive
// prop (contains a top-level call or member access, and is not itself a
// function literal or lazy __jsx(...) mountable).
func isDynamicExpr(expr string) bool {
	s := strings.TrimSpace(expr)
	if s == "" {
		return false
	}
	if isFunctionLiteral(s) {
		return false
	}
	if strings.HasPrefix(s, "__jsx(") && matchingClose(s, 5) == len(s)-1 {
		return false
	}

	// Scan top-level tokens without descending into nested function bodies.
	var prevTok byte // 'i' = ident/value, 'o' = other
	for i := 0; i < len(s); {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			// Template literals can contain ${expr} with dynamic calls!
			if ch == '`' && templateHasDynamic(s[i:]) {
				return true
			}
			i = skipStringLike(s, i)
			prevTok = 'i'
			continue
		}
		if ch == '/' && i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '*') {
			i = skipWSAndComments(s, i)
			continue
		}
		// Skip nested __jsx(...) without scanning inside its lazy mount body.
		if strings.HasPrefix(s[i:], "__jsx(") {
			if end := matchingClose(s, i+5); end > i {
				i = end + 1
				prevTok = 'i'
				continue
			}
		}
		// Skip nested function(...) { ... } expressions
		if strings.HasPrefix(s[i:], "function") && (i+8 >= len(s) || !isIdentPart(s[i+8])) {
			i = skipFunctionExpr(s, i)
			prevTok = 'i'
			continue
		}
		// Skip nested arrow functions: (...) => ...
		if ch == '(' && prevTok != 'i' {
			if end := matchingClose(s, i); end > i {
				after := skipWSAndComments(s, end+1)
				if after+1 < len(s) && s[after] == '=' && s[after+1] == '>' {
					i = skipArrowBody(s, after+2)
					prevTok = 'i'
					continue
				}
			}
		}
		// Call expression: value followed by '('
		if ch == '(' && prevTok == 'i' {
			return true
		}
		// Member access: value followed by '.' or '?.' or '['
		if ch == '.' && prevTok == 'i' {
			return true
		}
		if ch == '?' && i+1 < len(s) && s[i+1] == '.' && prevTok == 'i' {
			return true
		}
		if ch == '[' && prevTok == 'i' {
			return true
		}
		if isIdentStart(ch) {
			start := i
			i++
			for i < len(s) && isIdentPart(s[i]) {
				i++
			}
			word := s[start:i]
			// Single-param arrow function `x => ...`
			after := skipWSAndComments(s, i)
			if after+1 < len(s) && s[after] == '=' && s[after+1] == '>' {
				i = skipArrowBody(s, after+2)
				prevTok = 'i'
				continue
			}
			if word == "async" {
				// async (...) => ... or async x => ... or async function ...
				if after < len(s) && (s[after] == '(' || isIdentStart(s[after])) {
					i = after
					prevTok = 'o'
					continue
				}
			}
			if keywordAllowsExpr(word) {
				prevTok = 'o'
			} else {
				prevTok = 'i'
			}
			continue
		}
		if ch >= '0' && ch <= '9' {
			i++
			for i < len(s) && (isIdentPart(s[i]) || s[i] == '.') {
				i++
			}
			prevTok = 'i'
			continue
		}
		if ch == ')' || ch == ']' || ch == '}' {
			prevTok = 'i'
			i++
			continue
		}
		prevTok = 'o'
		i++
	}
	return false
}

func templateHasDynamic(s string) bool {
	if len(s) == 0 || s[0] != '`' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '`' {
			return false
		}
		if s[i] == '$' && i+1 < len(s) && s[i+1] == '{' {
			end := matchingClose(s, i+1)
			if end < 0 {
				return true
			}
			if isDynamicExpr(s[i+2 : end]) {
				return true
			}
			i = end
		}
	}
	return false
}

// isFunctionLiteral checks if s is an arrow function or function expression
// (with optional leading `async` or outer parentheses).
func isFunctionLiteral(s string) bool {
	s = strings.TrimSpace(s)
	for len(s) >= 2 && s[0] == '(' && matchingClose(s, 0) == len(s)-1 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if strings.HasPrefix(s, "async") && len(s) > 5 && !isIdentPart(s[5]) {
		s = strings.TrimSpace(s[5:])
	}
	if strings.HasPrefix(s, "function") && (len(s) == 8 || !isIdentPart(s[8])) {
		return true
	}
	// Arrow: (...) => ... (with optional TS return type annotation)
	if strings.HasPrefix(s, "(") {
		closeIdx := matchingClose(s, 0)
		if closeIdx < 0 {
			return false
		}
		rest := skipWSAndComments(s, closeIdx+1)
		// Optional TS return type `: Type =>`
		if rest < len(s) && s[rest] == ':' {
			rest = skipToArrow(s, rest+1)
		}
		return rest+1 < len(s) && s[rest] == '=' && s[rest+1] == '>'
	}
	// Generic arrow: <T>(...) => ...
	if strings.HasPrefix(s, "<") {
		if end := skipTypeParams(s, 0); end > 0 {
			rest := skipWSAndComments(s, end)
			if rest < len(s) && s[rest] == '(' {
				return isFunctionLiteral(s[rest:])
			}
		}
	}
	// Single-identifier arrow: x => ...
	if len(s) > 0 && isIdentStart(s[0]) {
		i := 1
		for i < len(s) && isIdentPart(s[i]) {
			i++
		}
		rest := skipWSAndComments(s, i)
		return rest+1 < len(s) && s[rest] == '=' && s[rest+1] == '>'
	}
	return false
}

func skipToArrow(s string, i int) int {
	depth := 0
	for i < len(s) {
		ch := s[i]
		if ch == '\'' || ch == '"' || ch == '`' {
			i = skipStringLike(s, i)
			continue
		}
		switch ch {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			if depth > 0 {
				depth--
			}
		case '=':
			if depth == 0 && i+1 < len(s) && s[i+1] == '>' {
				return i
			}
		}
		i++
	}
	return len(s)
}

func skipTypeParams(s string, i int) int {
	if i >= len(s) || s[i] != '<' {
		return -1
	}
	depth := 1
	i++
	for i < len(s) && depth > 0 {
		switch s[i] {
		case '<':
			depth++
		case '>':
			depth--
		}
		i++
	}
	if depth != 0 {
		return -1
	}
	return i
}

func skipFunctionExpr(s string, i int) int {
	// Skip past `function name?(...) { ... }`
	for i < len(s) && s[i] != '{' {
		if s[i] == '(' {
			if end := matchingClose(s, i); end > i {
				i = end + 1
				continue
			}
		}
		i++
	}
	if i < len(s) && s[i] == '{' {
		if end := matchingClose(s, i); end > i {
			return end + 1
		}
	}
	return len(s)
}

func skipArrowBody(s string, i int) int {
	i = skipWSAndComments(s, i)
	if i >= len(s) {
		return len(s)
	}
	if s[i] == '{' {
		if end := matchingClose(s, i); end > i {
			return end + 1
		}
		return len(s)
	}
	// Expression body: scan until top-level delimiter
	depth := 0
	for i < len(s) {
		ch := s[i]
		if ch == '\'' || ch == '"' || ch == '`' {
			i = skipStringLike(s, i)
			continue
		}
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return i
			}
			depth--
		case ',', ';':
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return i
}

func matchingClose(s string, openIdx int) int {
	if openIdx >= len(s) {
		return -1
	}
	open := s[openIdx]
	var closeCh byte
	switch open {
	case '(':
		closeCh = ')'
	case '[':
		closeCh = ']'
	case '{':
		closeCh = '}'
	default:
		return -1
	}
	depth := 0
	for i := openIdx; i < len(s); {
		ch := s[i]
		if ch == '\'' || ch == '"' || ch == '`' {
			i = skipStringLike(s, i)
			continue
		}
		if ch == '/' && i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '*') {
			i = skipWSAndComments(s, i)
			continue
		}
		if ch == open {
			depth++
		} else if ch == closeCh {
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

func skipStringLike(s string, i int) int {
	quote := s[i]
	i++
	if quote == '`' {
		for i < len(s) {
			if s[i] == '\\' {
				i += 2
				continue
			}
			if s[i] == '`' {
				return i + 1
			}
			if s[i] == '$' && i+1 < len(s) && s[i+1] == '{' {
				if end := matchingClose(s, i+1); end > i {
					i = end + 1
					continue
				}
			}
			i++
		}
		return len(s)
	}
	for i < len(s) {
		if s[i] == '\\' {
			i += 2
			continue
		}
		if s[i] == quote {
			return i + 1
		}
		i++
	}
	return len(s)
}

func stripCommentsAndSpace(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		i = skipWSAndComments(s, i)
		if i >= len(s) {
			break
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$' || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func keywordAllowsExpr(w string) bool {
	switch w {
	case "return", "yield", "await", "throw", "case", "default",
		"typeof", "void", "delete", "in", "instanceof", "new",
		"else", "do", "of", "export", "as", "satisfies":
		return true
	}
	return false
}
