package check

// UI 视觉/无障碍守卫(UI v2 批4):插件界面与主页面同一套纪律——
// 圆角上限 6、零阴影、字号下限 12、可点行必须有 role。命名档位
// (rounded-lg 等)引擎已钳到 6,不在此拦;任意值 rounded-[12px]
// 与任意 shadow 类/style 绕过钳制,在 check 期拦截。
//
// 豁免机制:注释里写 `ada-ui-exempt: <理由>`。出现在文件头注释块
// 豁免全文件(如 pet 圆润外观),出现在违规行或其上一行
// 只豁免该行。豁免只覆盖圆角/阴影,字号与 role 纪律不豁免;
// 无理由的标记不生效。豁免是显式留痕,评审时可见,不是后门。
//
// 误报控制:只扫字符串字面量里的类名 token 与掩码后源码里的
// style 键/JSX 标签,注释与文案里提一句不算;动态拼接只查字面
// 片段;自定义组件(未知大写标签)的 onClick 不判(可能内含
// 真按钮),只判已知容器/文本元素。宁漏不误,与 Diagnose 同口径。

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	uiExemptPattern  = regexp.MustCompile(`ada-ui-exempt:\s*\S`)
	uiRoundedPattern = regexp.MustCompile(`rounded-\[(\d+(?:\.\d+)?)px\]`)
	uiTextPattern    = regexp.MustCompile(`text-\[(\d+(?:\.\d+)?)px\]`)
	uiShadowKeyPat   = regexp.MustCompile(`\bshadow\s*:`)
	uiRadiusKeyPat   = regexp.MustCompile(`\bborderRadius\s*:\s*(\d+(?:\.\d+)?)`)
	uiRoleAttrPat    = regexp.MustCompile(`\brole\s*=`)
	uiFocusablePat   = regexp.MustCompile(`\bfocusable\b`)
	uiLabelAttrPat   = regexp.MustCompile(`\blabel\s*=`)
	uiOnClickPat     = regexp.MustCompile(`\bonClick\b`)
)

// uiNonInteractive 是已知非交互元素:onClick 落在它们身上必须
// 自带 role/focusable/label,否则键盘与读屏不可达。Button/
// PrimaryButton/Link/Switch/Select 等真控件与自定义组件不在表内。
var uiNonInteractive = map[string]bool{
	"Column": true, "Row": true, "Box": true, "Canvas": true,
	"ZStack": true, "ScrollView": true, "Spacer": true,
	"Divider": true, "Text": true, "Badge": true, "Spinner": true,
	"ProgressBar": true, "Meter": true, "Avatar": true,
	"Icon": true, "Image": true, "Markdown": true,
}

// guardUISource 对一份 UI 源码跑视觉/无障碍守卫,返回问题与提示。
// 问题以 "UI " 开头(ada pack 按此过滤,与作者面问题同口径)。
func guardUISource(rel, src string) (problems, warnings []string) {
	fileExempt, exemptLines := uiExemptions(src)
	exempt := func(line int) bool { return fileExempt || exemptLines[line] }

	for _, lit := range uiStringLiterals(src) {
		for _, m := range uiRoundedPattern.FindAllStringSubmatch(lit.text, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 6 && !exempt(lit.line) {
				problems = append(problems, fmt.Sprintf(
					"UI 源码 %s:%d 圆角 rounded-[%spx] 超宿主上限 6:改 rounded-md(=6),确需豁免在文件头或该行注释写 ada-ui-exempt: <理由>",
					rel, lit.line, m[1]))
			}
		}
		for _, token := range strings.Fields(lit.text) {
			base := token
			if i := strings.LastIndex(base, ":"); i >= 0 {
				base = base[i+1:]
			}
			if (base == "shadow" || strings.HasPrefix(base, "shadow-")) && base != "shadow-none" && !exempt(lit.line) {
				problems = append(problems, fmt.Sprintf(
					"UI 源码 %s:%d 阴影类 %q 违反零阴影:靠发丝边+底色档位分层,确需豁免在文件头或该行注释写 ada-ui-exempt: <理由>",
					rel, lit.line, token))
			}
		}
		for _, m := range uiTextPattern.FindAllStringSubmatch(lit.text, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 12 {
				warnings = append(warnings, fmt.Sprintf(
					"UI 源码 %s:%d 字号 text-[%spx] 低于下限 12:改 text-[12px](提示,不拦截)",
					rel, lit.line, m[1]))
			}
		}
	}

	masked := uiMaskSource(src)
	for _, loc := range uiShadowKeyPat.FindAllStringIndex(masked, -1) {
		line := uiLineOf(masked, loc[0])
		if !exempt(line) {
			problems = append(problems, fmt.Sprintf(
				"UI 源码 %s:%d style shadow 违反零阴影:靠发丝边+底色档位分层,确需豁免在文件头或该行注释写 ada-ui-exempt: <理由>",
				rel, line))
		}
	}
	for _, m := range uiRadiusKeyPat.FindAllStringSubmatchIndex(masked, -1) {
		line := uiLineOf(masked, m[0])
		if v, err := strconv.ParseFloat(masked[m[2]:m[3]], 64); err == nil && v > 6 && !exempt(line) {
			problems = append(problems, fmt.Sprintf(
				"UI 源码 %s:%d style borderRadius %s 超宿主上限 6:改 6,确需豁免在文件头或该行注释写 ada-ui-exempt: <理由>",
				rel, line, masked[m[2]:m[3]]))
		}
	}

	for _, tag := range uiJSXTags(masked) {
		// 输入框必须带 label(UED 批4):placeholder 填入后
		// 消失、读屏无名;运行时以 placeholder 兜底无障碍
		// 名,但作者仍应写显式 label+可见小标签。只提示。
		if (tag.name == "TextInput" || tag.name == "SearchField") &&
			!strings.Contains(tag.attrs, "{...") &&
			!uiLabelAttrPat.MatchString(tag.attrs) {
			warnings = append(warnings, fmt.Sprintf(
				"UI 源码 %s:%d <%s> 缺 label:补 label=\"字段名\"(无障碍名)+可见小标签,不要只靠 placeholder(提示,不拦截)",
				rel, tag.line, tag.name))
			continue
		}
		if !uiNonInteractive[tag.name] || !uiOnClickPat.MatchString(tag.attrs) {
			continue
		}
		if strings.Contains(tag.attrs, "{...") {
			continue // 展开 props 可能带 role,宁漏不误
		}
		if !uiRoleAttrPat.MatchString(tag.attrs) {
			problems = append(problems, fmt.Sprintf(
				"UI 源码 %s:%d <%s> 有 onClick 无 role:补 role=\"button\"(或 tab/menuitem/radio/checkbox/option)+focusable+label,否则键盘与读屏不可达",
				rel, tag.line, tag.name))
			continue
		}
		if !uiFocusablePat.MatchString(tag.attrs) || !uiLabelAttrPat.MatchString(tag.attrs) {
			warnings = append(warnings, fmt.Sprintf(
				"UI 源码 %s:%d <%s> 可点行缺 focusable 或 label:补齐使键盘可达、读屏可念(提示,不拦截)",
				rel, tag.line, tag.name))
		}
	}
	return problems, warnings
}

// uiExemptions 收集豁免:首行代码之前的标记(文件头注释块)
// 豁免全文件;其余标记豁免所在行与下一行。标记必须带理由。
func uiExemptions(src string) (file bool, lines map[int]bool) {
	lines = map[int]bool{}
	inHeader := true
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "//") && !strings.HasPrefix(trimmed, "/*") && !strings.HasPrefix(trimmed, "*") {
			inHeader = false
		}
		if !uiExemptPattern.MatchString(line) {
			continue
		}
		if inHeader {
			file = true
		}
		lines[i+1] = true
		lines[i+2] = true
	}
	return file, lines
}

type uiLiteral struct {
	text string
	line int
}

// uiStringLiterals 提取源码中的字符串字面量(单/双/反引号),
// 跳过注释;行号为字面量起始行。类名只可能住在字面量里,
// 文案与注释里的同形词不会被误扫(文案里写 rounded-[12px]
// 的极端情形仍会报,改措辞或加豁免注释即可)。
func uiStringLiterals(src string) []uiLiteral {
	var out []uiLiteral
	line := 1
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i += 2
		case c == '\'' || c == '"' || c == '`':
			start, startLine := i+1, line
			i++
			for i < len(src) && src[i] != c {
				if src[i] == '\\' {
					i++
				} else if src[i] == '\n' {
					line++
				}
				i++
			}
			out = append(out, uiLiteral{text: src[start:i], line: startLine})
			i++
		default:
			i++
		}
	}
	return out
}

// uiMaskSource 把注释与字符串内容抹成空格(保留换行与长度),
// 使 style 键与 JSX 标签扫描不受文案/注释干扰,位置与原文对齐。
func uiMaskSource(src string) string {
	b := []byte(src)
	blank := func(from, to int) {
		for j := from; j < to && j < len(b); j++ {
			if b[j] != '\n' {
				b[j] = ' '
			}
		}
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			j := i
			for j < len(src) && src[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			j := i + 2
			for j+1 < len(src) && !(src[j] == '*' && src[j+1] == '/') {
				j++
			}
			j += 2
			if j > len(src) {
				j = len(src)
			}
			blank(i, j)
			i = j
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < len(src) && src[j] != c {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		default:
			i++
		}
	}
	return string(b)
}

type uiTag struct {
	name  string
	attrs string
	line  int
}

// uiJSXTags 在掩码源码上扫大写 JSX 开标签,属性区按花括号深度
// 切分(class={() => ...} 的嵌套不截断)。字符串已掩码,
// 属性值里的 > 不会误切。
func uiJSXTags(masked string) []uiTag {
	var out []uiTag
	for i := 0; i < len(masked); i++ {
		if masked[i] != '<' || i+1 >= len(masked) || masked[i+1] < 'A' || masked[i+1] > 'Z' {
			continue
		}
		j := i + 1
		for j < len(masked) && (masked[j] >= 'A' && masked[j] <= 'Z' || masked[j] >= 'a' && masked[j] <= 'z' || masked[j] >= '0' && masked[j] <= '9') {
			j++
		}
		name := masked[i+1 : j]
		depth := 0
		k := j
		for k < len(masked) {
			switch masked[k] {
			case '{':
				depth++
			case '}':
				depth--
			case '>':
				if depth == 0 {
					goto done
				}
			}
			k++
		}
	done:
		out = append(out, uiTag{name: name, attrs: masked[j:k], line: uiLineOf(masked, i)})
		i = k
	}
	return out
}

func uiLineOf(src string, pos int) int {
	return strings.Count(src[:pos], "\n") + 1
}
