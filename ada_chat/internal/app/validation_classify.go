package app

// 验证命令结构化识别(评审修复):宿主观察验证只认 shell 命令
// 本身的结构——按运算符分段、每段首个程序与子命令匹配白名单,
// 不再对参数全文做子串匹配。echo "go test"、npm run deploy、
// 注释/字符串里出现验证词都不算;|| true、; echo、管道等掩盖
// 退出码的复合命令即使工具报完成也不算通过(trustedPass=false),
// 不清先前失败、不抑制无验证提醒。识别不出宁可漏记(明示无
// 验证)也不误记已验证。

import (
	"path"
	"strings"
)

// validationCall 是一次验证调用的分类:Classes 是验证类别
// (go-test/go-vet/npm-lint…,结局按模块+类别记录,异类通过
// 不清失败);Module 是所属模块;TrustedPass 表示工具完成时
// 退出码能证明验证通过(单命令或纯 && 链);Declared 表示
// 插件自报(声明 validation tag),通过永不作宿主证据。
type validationCall struct {
	Classes     []string
	Module      string
	TrustedPass bool
	Declared    bool
}

// shellCommandText 取 shell 工具的命令文本:参数是 JSON 时只认
// command/cmd/script 字段(其它字段含验证词不算命令);非 JSON
// 旧记录把 Args 原样当命令。Details 永不参与识别。
func shellCommandText(c *ToolCall) string {
	if c == nil {
		return ""
	}
	if args := toolArgsMap(c); args != nil {
		return argString(args, "command", "cmd", "script")
	}
	return strings.TrimSpace(c.Args)
}

// classifyValidation 判定一次工具调用是不是验证、什么类别、
// 完成时能不能证明通过。声明 tag 以声明为准(自报口径);
// 未声明只认内置 shell 的结构化命令识别。
func classifyValidation(c *ToolCall) (validationCall, bool) {
	if c == nil {
		return validationCall{}, false
	}
	if len(c.Tags) > 0 {
		if !toolHasTag(c, toolTagValidation) {
			return validationCall{}, false
		}
		return validationCall{
			Classes:  []string{"declared:" + strings.ToLower(c.Name)},
			Module:   validationModule(c),
			Declared: true,
		}, true
	}
	switch strings.ToLower(c.Name) {
	case "run_shell", "shell", "exec":
	default:
		return validationCall{}, false
	}
	cmd := shellCommandText(c)
	if strings.TrimSpace(cmd) == "" {
		return validationCall{}, false
	}
	segments, ops := splitShellSegments(cmd)
	var classes []string
	seen := map[string]bool{}
	for _, seg := range segments {
		if class := validationSegmentClass(seg); class != "" && !seen[class] {
			seen[class] = true
			classes = append(classes, class)
		}
	}
	if len(classes) == 0 {
		return validationCall{}, false
	}
	// 退出码可信当且仅当全是 && 连接(或单命令):||/;/|/&/换行
	// 都可能让验证失败被后续命令的成功掩盖,完成不证明通过。
	trusted := true
	for _, op := range ops {
		if op != "&&" {
			trusted = false
			break
		}
	}
	return validationCall{
		Classes: classes, Module: validationModule(c), TrustedPass: trusted,
	}, true
}

// splitShellSegments 按引号外的 shell 运算符分段,返回每段
// token 列表与段间运算符。引号内的运算符/空格是字面量
// (echo "go test && x" 只有一段 echo);重定向 2>&1、&> 不是
// 运算符。反斜杠转义只在双引号与无引号时生效(近似 POSIX;
// Windows 路径反斜杠在 token 内保留,见 token 化处理)。
func splitShellSegments(cmd string) ([][]string, []string) {
	var segments [][]string
	var ops []string
	var seg strings.Builder
	flush := func(op string) {
		segments = append(segments, shellTokens(seg.String()))
		seg.Reset()
		if op != "" {
			ops = append(ops, op)
		}
	}
	runes := []rune(cmd)
	var quote rune
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			seg.WriteRune(r)
			if r == '\\' && quote == '"' && i+1 < len(runes) {
				i++
				seg.WriteRune(runes[i])
				continue
			}
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			seg.WriteRune(r)
		case '&', '|':
			// 重定向 >&、&>、2>&1 里的 & 是字面量,不是运算符。
			if r == '&' && ((i > 0 && runes[i-1] == '>') ||
				(i+1 < len(runes) && runes[i+1] == '>')) {
				seg.WriteRune(r)
				continue
			}
			if i+1 < len(runes) && runes[i+1] == r {
				flush(string([]rune{r, r}))
				i++
			} else {
				flush(string(r))
			}
		case ';', '\n':
			flush(";")
		default:
			seg.WriteRune(r)
		}
	}
	flush("")
	// 去掉尾部空段(命令以运算符结尾)与其对应运算符计数对齐:
	// ops 恒为 segments-1 个,多余的截掉。
	for len(segments) > 0 && len(segments[len(segments)-1]) == 0 {
		segments = segments[:len(segments)-1]
	}
	if len(ops) > len(segments)-1 && len(segments) > 0 {
		ops = ops[:len(segments)-1]
	}
	return segments, ops
}

// shellTokens 把一段命令切成 token:引号内空格保留、引号本身
// 去掉;无引号反斜杠只转义空格/引号/运算符(Windows 路径的
// 反斜杠后跟普通字符时保留原样,不吞路径分隔符)。
func shellTokens(seg string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	started := false
	runes := []rune(seg)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			if r == '\\' && quote == '"' && i+1 < len(runes) &&
				(runes[i+1] == '"' || runes[i+1] == '\\') {
				i++
				cur.WriteRune(runes[i])
				continue
			}
			cur.WriteRune(r)
			continue
		}
		switch {
		case r == '\'' || r == '"':
			quote = r
			started = true
		case r == ' ' || r == '\t' || r == '\r':
			if started {
				tokens = append(tokens, cur.String())
				cur.Reset()
				started = false
			}
		case r == '\\' && i+1 < len(runes) &&
			strings.ContainsRune(" \t'\"&|;", runes[i+1]):
			i++
			cur.WriteRune(runes[i])
			started = true
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// validationSegmentClass 判定一段命令是不是验证、什么类别:
// 只认段首程序(跳过环境变量赋值与 Windows call 前缀)与固定
// 子命令/脚本名白名单;cd 等导航段与其它程序返回空。
func validationSegmentClass(tokens []string) string {
	for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return ""
	}
	prog := shellProgramName(tokens[0])
	if prog == "call" && len(tokens) > 1 {
		tokens = tokens[1:]
		prog = shellProgramName(tokens[0])
	}
	args := tokens[1:]
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch prog {
	case "go":
		if sub == "test" || sub == "vet" || sub == "build" {
			return "go-" + sub
		}
	case "cargo":
		if sub == "test" || sub == "check" || sub == "clippy" {
			return "cargo-" + sub
		}
	case "ada":
		if sub == "check" {
			return "ada-check"
		}
	case "make", "gmake":
		if sub == "test" || sub == "check" {
			return "make-" + sub
		}
	case "pytest":
		return "pytest"
	case "python", "python3", "py":
		if len(args) >= 2 && args[0] == "-m" &&
			strings.ToLower(args[1]) == "pytest" {
			return "pytest"
		}
	case "tsc", "eslint", "vitest", "jest":
		return prog
	case "npx", "pnpx":
		// npx tsc/eslint/…:跳过 npx 自身的 flag 取工具名。
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			switch tool := shellProgramName(a); tool {
			case "tsc", "eslint", "vitest", "jest":
				return tool
			}
			return ""
		}
	case "npm", "pnpm", "yarn", "bun":
		return npmValidationClass(prog, args)
	}
	return ""
}

// npmValidationClass 认 npm/pnpm/yarn/bun 的验证脚本:脚本名
// 必须命中白名单(test/lint/typecheck/check/build/verify 等,
// 可带 :后缀如 test:unit、build:prod);deploy/start/dev/
// serve/publish/release/watch 等运行/发布类脚本不是验证,
// 跑了不算已验证。--prefix/-C 的目录参数跳过(模块另行识别)。
func npmValidationClass(prog string, args []string) string {
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--prefix" || a == "-C" || a == "--dir" {
			i++ // 跳过目录值
			continue
		}
		if strings.HasPrefix(a, "--prefix=") || strings.HasPrefix(a, "--dir=") {
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) == 0 {
		return ""
	}
	script := ""
	switch strings.ToLower(rest[0]) {
	case "test", "t":
		script = "test"
	case "run", "run-script":
		if len(rest) < 2 {
			return ""
		}
		script = strings.ToLower(rest[1])
	default:
		// yarn test / pnpm lint 这类省略 run 的写法:首参即脚本名,
		// 但只认白名单,install/add 等包管理命令自然落空。
		if prog == "yarn" || prog == "pnpm" || prog == "bun" {
			script = strings.ToLower(rest[0])
		}
	}
	if script == "" || !isValidationScript(script) {
		return ""
	}
	return prog + "-" + script
}

// isValidationScript 脚本名白名单:冒号分段任一段命中验证词
// 且无一段是运行/发布词(test:unit、lint:check、build:prod
// 算;deploy、start、dev、test:watch 不算)。
func isValidationScript(script string) bool {
	good := map[string]bool{
		"test": true, "lint": true, "typecheck": true, "type-check": true,
		"check": true, "build": true, "verify": true, "validate": true,
		"ci": true, "unit": true, "e2e": true, "vet": true, "coverage": true,
	}
	bad := map[string]bool{
		"deploy": true, "start": true, "dev": true, "serve": true,
		"preview": true, "publish": true, "release": true, "watch": true,
		"fix": true,
	}
	hit := false
	for _, part := range strings.Split(script, ":") {
		if bad[part] {
			return false
		}
		if good[part] {
			hit = true
		}
	}
	return hit
}

// shellProgramName 归一程序名:取路径基名、去 Windows 可执行
// 后缀、小写(./go、/usr/local/go/bin/go、go.exe 都认 go)。
func shellProgramName(tok string) string {
	name := path.Base(strings.ReplaceAll(tok, "\\", "/"))
	name = strings.ToLower(name)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".com"} {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}

// isEnvAssignment 认段首 VAR=value 环境赋值前缀。
func isEnvAssignment(tok string) bool {
	i := strings.Index(tok, "=")
	if i <= 0 {
		return false
	}
	for j, r := range tok[:i] {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(j > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}
