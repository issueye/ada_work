package app

// 验证命令结构化识别(评审修复):宿主观察验证只认 shell 命令
// 本身的结构——按运算符分段、每段首个程序与子命令匹配白名单,
// 不再对参数全文做子串匹配。echo "go test"、npm run deploy、
// 注释/字符串里出现验证词都不算;|| true、; echo、管道等掩盖
// 退出码的复合命令即使工具报完成也不算通过(trustedPass=false),
// 不清先前失败、不抑制无验证提醒。识别不出宁可漏记(明示无
// 验证)也不误记已验证。
//
// 赵云复核残余批2(验证信任面)在此之上收紧四件事,方向一律
// 漏记而非误记:
//   - 非执行参数(--version/--help/--collect-only/-list/-run '^$'
//     等)不算验证:命令只打印信息或收集用例,没有真跑;
//   - 覆盖按目标包/模块的作用域判定:根目录 go test
//     ./ada_go/... 只覆盖 ada_go,不覆盖 ada_chat 的改动;
//   - 模块归属按段逐层跟踪 cd/pushd/popd/子shell/call 前缀,
//     归属不确定(source/eval/条件 cd/变量目录等)记未知模块,
//     通过不算覆盖、不清失败;
//   - 绝对路径只在工作区锚点内与相对路径等价:/tmp/ada_chat
//     或另一 checkout 跑通不清本仓 ada_chat 的失败(锚点归一
//     见 validation_loop.go anchorModule)。

import (
	"path"
	"path/filepath"
	"strings"
)

// validationScope 是一条验证条目实际覆盖的路径范围:Prefix 是
// 锚点归一后的路径(工作区相对、"." 为根,或工作区外绝对),
// Recursive 表示覆盖 Prefix 下全部文件,否则只覆盖 Prefix
// 目录直属文件(单个 Go 包)或 Prefix 本身(单个文件)。
type validationScope struct {
	Prefix    string
	Recursive bool
}

// validationEntry 是一段验证命令的条目:复合命令里每段验证
// 各一条(不同目录/类别不互相冒充)。Module 是归属模块
// (锚点归一后);KnownDir=false 表示归属不确定,Module 为
// 未知哨兵,通过不算覆盖、不清失败。ScopeUnknown 表示目标
// 范围识别不出(cargo -p 包名、go import 路径无锚点等),
// 通过同样不算覆盖、不清失败。
type validationEntry struct {
	Class        string
	Module       string
	KnownDir     bool
	Scopes       []validationScope
	ScopeUnknown bool
}

// validationUnknownModule 是归属不确定时的模块哨兵:与任何
// 真实模块都不等价,两条未知之间也不互清。
const validationUnknownModule = "\x00unknown-dir"

// validationCall 是一次验证调用的分类:Entries 是逐段条目
// (结局与覆盖按条目判定);Classes/Module 是条目的去重汇总
// (Module 取首条,仅供展示与旧口径);TrustedPass 表示工具
// 完成时退出码能证明验证通过(单命令或纯 && 链);Declared
// 表示插件自报(声明 validation tag),通过永不作宿主证据。
type validationCall struct {
	Classes     []string
	Module      string
	TrustedPass bool
	Declared    bool
	Entries     []validationEntry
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
// 未声明只认内置 shell 的结构化命令识别。无工作区锚点时
// 绝对路径与相对路径不等价(漏记方向)。
func classifyValidation(c *ToolCall) (validationCall, bool) {
	return classifyValidationIn(c, "")
}

// classifyValidationIn 同 classifyValidation,workspace 是本
// 会话工作区根(锚点):绝对模块路径落在锚点内才归一成相对
// 模块与相对写法等价,落在锚点外(/tmp/ada_chat、另一
// checkout)保持绝对形态,永不清本仓相对模块的失败。
func classifyValidationIn(c *ToolCall, workspace string) (validationCall, bool) {
	if c == nil {
		return validationCall{}, false
	}
	if toolHasTag(c, toolTagValidation) {
		module := validationModuleIn(c, workspace)
		return validationCall{
			Classes:  []string{"declared:" + strings.ToLower(c.Name)},
			Module:   module,
			Declared: true,
			Entries: []validationEntry{{
				Class:        "declared:" + strings.ToLower(c.Name),
				Module:       module,
				KnownDir:     module != validationUnknownModule,
				ScopeUnknown: true,
			}},
		}, true
	}
	// 观察验证认 shell 身份 tag(下沉批B);未声明 tag 的旧记录
	// 按内置 shell 名兜底;声明了其它 tag 的工具以声明为准。
	if !toolHasTag(c, toolTagShell) {
		if len(c.Tags) > 0 {
			return validationCall{}, false
		}
		switch strings.ToLower(c.Name) {
		case "run_shell", "shell", "exec":
		default:
			return validationCall{}, false
		}
	}
	cmd := shellCommandText(c)
	if strings.TrimSpace(cmd) == "" {
		return validationCall{}, false
	}
	parsed := parseValidationCommand(c, workspace)
	if len(parsed.entries) == 0 {
		return validationCall{}, false
	}
	var classes []string
	seen := map[string]bool{}
	for _, e := range parsed.entries {
		if !seen[e.Class] {
			seen[e.Class] = true
			classes = append(classes, e.Class)
		}
	}
	return validationCall{
		Classes: classes, Module: parsed.entries[0].Module,
		TrustedPass: parsed.trusted, Entries: parsed.entries,
	}, true
}

// dirState 是段间跟踪的当前目录:module 已锚点归一;known
// 为假表示目录不确定(变量/条件切换/source 等),此后验证
// 归属未知,直到一条确定的 cd 重新锚定。
type dirState struct {
	module string
	known  bool
}

type parsedValidation struct {
	entries []validationEntry
	trusted bool
	// execDir 是第一条非导航段执行时的目录(shell 写入归属
	// 用);没有非导航段时为最终目录。
	execDir dirState
	hasExec bool
}

// parseValidationCommand 按段跟踪目录并收集验证条目:cd/
// pushd/popd/子shell 逐层叠加,call 前缀剥掉再认程序与
// --prefix;source/eval/条件结构等能改目录又看不透的段把
// 目录打成未知。退出码可信当且仅当全是 && 连接(或单命令)
// 且无否定/后台:||/;/|/&/换行都可能让验证失败被后续命令
// 的成功掩盖,完成不证明通过。
func parseValidationCommand(c *ToolCall, workspace string) parsedValidation {
	var out parsedValidation
	state := dirState{module: ".", known: true}
	if args := toolArgsMap(c); args != nil {
		if d := argString(args, "cwd", "workdir", "workingDir", "dir"); d != "" {
			state = dirStateFromArg(".", d, workspace)
		}
	}
	cmd := shellCommandText(c)
	segments, ops := splitShellSegments(cmd)
	out.trusted = true
	for _, op := range ops {
		if op != "&&" {
			out.trusted = false
			break
		}
	}
	if trailingBackground(cmd) {
		out.trusted = false
	}
	var stack []dirState     // pushd 栈
	var subshells []dirState // 子shell 进入前的父目录栈
	prevNav := false         // 上一段是 cd/pushd/popd
	seenEntry := map[string]bool{}
	for i, rawSeg := range segments {
		tokens, opens, closes, negated := stripSegmentSyntax(rawSeg, len(subshells))
		if negated {
			out.trusted = false
		}
		for ; opens > 0; opens-- {
			subshells = append(subshells, state)
		}
		// 本段执行条件不确定(||/|/& 之后):段内的 cd 可能没
		// 执行或在子shell/后台执行,段后目录不可信;段本身是
		// 验证时归属同样不可信(通过本就因掩盖退出码不可信,
		// 这里主要防失败被错记到确定模块、后被异地通过清掉)。
		conditional := i > 0 && i-1 < len(ops) && ops[i-1] != "&&" && ops[i-1] != ";"
		prog, args := segmentProgram(tokens)
		// 验证段在 ||/|/& 之后且紧跟导航段时目录不可信
		// (cd a || go test 跑在原目录、cd a | go test 的 cd
		// 在管道子shell);紧跟普通段时目录不变(go test ||
		// go test 重跑仍是原目录),不打未知。
		entryConditional := conditional && prevNav
		prevNav = prog == "cd" || prog == "chdir" || prog == "set-location" ||
			prog == "sl" || prog == "pushd" || prog == "push-location" ||
			prog == "popd" || prog == "pop-location"
		switch prog {
		case "cd", "chdir", "set-location", "sl":
			state = cdTargetState(state, args, workspace)
			if conditional {
				state.known = false
			}
		case "pushd", "push-location":
			next := cdTargetState(state, args, workspace)
			if conditional || !next.known {
				// pushd 失败/条件执行时栈内容不可信,后续 popd
				// 也归未知:栈打空并置未知。
				stack = nil
				state = dirState{module: validationUnknownModule}
			} else {
				stack = append(stack, state)
				state = next
			}
		case "popd", "pop-location":
			if conditional || len(stack) == 0 {
				stack = nil
				state = dirState{module: validationUnknownModule}
			} else {
				state = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		default:
			if !out.hasExec {
				out.execDir, out.hasExec = state, true
			}
			if dirUncertainProgram(prog) {
				// source/./eval/exec/条件结构:能改当前 shell
				// 目录又看不透,此后归属未知直到确定 cd。
				state = dirState{module: validationUnknownModule}
				stack = nil
				break
			}
			entry, ok := validationSegmentEntry(tokens, state, workspace)
			if ok {
				if entryConditional || negated {
					entry.KnownDir = false
					entry.Module = validationUnknownModule
					entry.Scopes = nil
					entry.ScopeUnknown = true
				}
				key := entry.Class + "\x00" + entry.Module + "\x00" + encodeScopes(entry)
				if !seenEntry[key] {
					seenEntry[key] = true
					out.entries = append(out.entries, entry)
				}
			}
		}
		for ; closes > 0; closes-- {
			if len(subshells) == 0 {
				state = dirState{module: validationUnknownModule}
				break
			}
			state = subshells[len(subshells)-1]
			subshells = subshells[:len(subshells)-1]
			stack = nil // 子shell 内的 pushd 栈不带回父 shell
		}
	}
	if !out.hasExec {
		out.execDir = state
	}
	return out
}

// trailingBackground 认命令以单个 & 结尾(后台执行,工具完成
// 只证明已启动不证明验证通过);&& 结尾是语法错误不算后台,
// >& 是重定向不算。
func trailingBackground(cmd string) bool {
	t := strings.TrimSpace(cmd)
	if !strings.HasSuffix(t, "&") || strings.HasSuffix(t, "&&") {
		return false
	}
	return !strings.HasSuffix(t, ">&")
}

// stripSegmentSyntax 剥段首尾的 shell 结构符号:子shell 括号
// (计数 opens/closes,调用方据此保存/恢复父目录)、花括号
// 组、否定 !、重定向。depth 是进入本段时的子shell深度:
// 只有确实在子shell 内才剥尾部 ),避免误剥 -run 'Test(x)'
// 这类参数尾括号。
func stripSegmentSyntax(tokens []string, depth int) (out []string, opens, closes int, negated bool) {
	tokens = stripRedirects(tokens)
	for len(tokens) > 0 {
		tok := tokens[0]
		if tok == "{" || tok == "}" {
			tokens = tokens[1:]
			continue
		}
		if tok == "!" {
			negated = true
			tokens = tokens[1:]
			continue
		}
		n := 0
		for n < len(tok) && tok[n] == '(' {
			n++
		}
		if n == 0 {
			break
		}
		opens += n
		if rest := tok[n:]; rest == "" {
			tokens = tokens[1:]
		} else {
			tokens = append([]string{rest}, tokens[1:]...)
			break
		}
	}
	for len(tokens) > 0 && depth+opens > closes {
		last := tokens[len(tokens)-1]
		n := 0
		for n < len(last) && last[len(last)-1-n] == ')' {
			n++
		}
		if n == 0 {
			break
		}
		if n > depth+opens-closes {
			n = depth + opens - closes
		}
		closes += n
		if rest := last[:len(last)-n]; rest == "" {
			tokens = tokens[:len(tokens)-1]
		} else {
			tokens[len(tokens)-1] = rest
			break
		}
	}
	return tokens, opens, closes, negated
}

// stripRedirects 去掉重定向 token(> file、>>file、2>file、
// < file、2>&1 等),免得目标文件名被误认成包/路径参数。
func stripRedirects(tokens []string) []string {
	var out []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if isFDupToken(tok) {
			continue
		}
		if target, isRedirect := redirectTarget(tok); isRedirect {
			if target == "" {
				i++ // 跳过独立的目标 token
			}
			continue
		}
		if strings.HasPrefix(tok, "<") && tok != "<" || tok == "<" || tok == "<<" || tok == "<<<" {
			if tok == "<" || tok == "<<" || tok == "<<<" {
				i++
			}
			continue
		}
		out = append(out, tok)
	}
	return out
}

// isFDupToken 认 2>&1、>&2、>&- 这类 fd 复制 token。
func isFDupToken(tok string) bool {
	i := 0
	for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
		i++
	}
	return strings.HasPrefix(tok[i:], ">&")
}

// segmentProgram 取段首程序与参数:跳过环境变量赋值与
// Windows call 前缀(call npm --prefix web … 的 --prefix
// 要能认到,不能归根)。
func segmentProgram(tokens []string) (string, []string) {
	for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
		tokens = tokens[1:]
	}
	for len(tokens) > 1 && shellProgramName(tokens[0]) == "call" {
		tokens = tokens[1:]
		for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
			tokens = tokens[1:]
		}
	}
	if len(tokens) == 0 {
		return "", nil
	}
	return shellProgramName(tokens[0]), tokens[1:]
}

// dirUncertainProgram 认能改当前 shell 目录又看不透的段首
// 程序:source/./eval/exec 与条件/循环结构关键字。普通命令
// (echo/ls/脚本)改不了父 shell 目录,不打未知。
func dirUncertainProgram(prog string) bool {
	switch prog {
	case "source", ".", "eval", "exec", "if", "then", "else",
		"elif", "fi", "for", "while", "until", "do", "done",
		"case", "esac", "function", "select", "command", "builtin":
		return true
	}
	return false
}

// cdTargetState 解析 cd/pushd 的目标目录并叠到当前状态:
//   - 选项 -L/-P/-e/-@ 与 cmd 的 /d 跳过,-- 后是目录本身;
//   - 无目录参数(cd 切 HOME、cd - 切 OLDPWD、pushd 无参
//     交换栈顶)归未知,绝不把 cd "-P" 当成进 -P 目录;
//   - 含变量展开($VAR/%VAR%/~/`…`)或多余参数归未知;
//   - ./-P 这类带 ./ 前缀的负号目录是真目录,照常叠加。
func cdTargetState(state dirState, args []string, workspace string) dirState {
	unknown := dirState{module: validationUnknownModule}
	var target string
	seenDashDash := false
	for _, a := range args {
		if !seenDashDash {
			switch {
			case a == "--":
				seenDashDash = true
				continue
			case strings.EqualFold(a, "/d"):
				continue
			case a == "-L" || a == "-P" || a == "-e" || a == "-@" ||
				a == "-n" || a == "-q" || a == "-v":
				continue // cd/pushd 选项,不是目录
			case strings.HasPrefix(a, "-") && a != "-":
				// 未知选项或 pushd +n/-n 栈旋转:目录不可信。
				return unknown
			case strings.HasPrefix(a, "+"):
				return unknown
			}
		}
		if target != "" {
			return unknown // cd a b:替换式 cd 或语法错误,不猜
		}
		target = a
	}
	if target == "" || target == "-" {
		return unknown
	}
	return dirStateFromArg(state.module, target, workspace)
}

// dirStateFromArg 把一个目录参数叠到基准模块上并锚点归一:
// 含展开字符的目录不可信;基准未知且参数相对时仍未知,
// 参数绝对时可重新锚定。
func dirStateFromArg(base, arg, workspace string) dirState {
	if strings.ContainsAny(arg, "$%`") || strings.HasPrefix(arg, "~") {
		return dirState{module: validationUnknownModule}
	}
	joined := joinValidationModule(base, arg)
	if base == validationUnknownModule && !isAbsModulePath(normalizeValidationModule(arg)) {
		return dirState{module: validationUnknownModule}
	}
	return dirState{module: anchorModule(joined, workspace), known: true}
}

// encodeScopes 把条目作用域编码成去重/结局键的一部分。
func encodeScopes(e validationEntry) string {
	if e.ScopeUnknown {
		return "?"
	}
	var parts []string
	for _, s := range e.Scopes {
		p := s.Prefix
		if s.Recursive {
			p += "/..."
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ",")
}

// validationSegmentEntry 判定一段命令是不是验证并算条目:
// 只认段首程序(跳过环境赋值与 call)与固定子命令/脚本名
// 白名单;非执行参数(--version/--collect-only/-list 等)
// 整段不算验证;作用域按目标包/路径参数判定,识别不出记
// ScopeUnknown(通过不算覆盖)。
func validationSegmentEntry(tokens []string, state dirState, workspace string) (validationEntry, bool) {
	prog, args := segmentProgram(tokens)
	if prog == "" {
		return validationEntry{}, false
	}
	entry := validationEntry{Module: state.module, KnownDir: state.known}
	if !state.known {
		entry.Module = validationUnknownModule
	}
	moduleScope := func() {
		if entry.KnownDir {
			entry.Scopes = []validationScope{{Prefix: entry.Module, Recursive: true}}
		} else {
			entry.ScopeUnknown = true
		}
	}
	// segmentLocalDir 把段内目录参数(--prefix/-C/--manifest-path
	// 等)叠到归属模块上;含展开字符则归属未知。
	segmentLocalDir := func(dir string) {
		if dir == "" {
			return
		}
		next := dirStateFromArg(entry.Module, dir, workspace)
		entry.Module = next.module
		entry.KnownDir = next.known &&
			(entry.KnownDir || isAbsModulePath(normalizeValidationModule(dir)))
		if !entry.KnownDir {
			entry.Module = validationUnknownModule
		}
	}

	switch prog {
	case "go":
		// 全局 -C 目录在子命令之前:go -C ada_chat test ./...
		rest := args
		for len(rest) > 0 {
			if rest[0] == "-C" && len(rest) > 1 {
				segmentLocalDir(rest[1])
				rest = rest[2:]
				continue
			}
			if strings.HasPrefix(rest[0], "-C=") {
				segmentLocalDir(strings.TrimPrefix(rest[0], "-C="))
				rest = rest[1:]
				continue
			}
			break
		}
		if len(rest) == 0 {
			return validationEntry{}, false
		}
		sub := strings.ToLower(rest[0])
		if sub != "test" && sub != "vet" && sub != "build" {
			return validationEntry{}, false
		}
		if nonExecutingGo(sub, rest[1:]) {
			return validationEntry{}, false
		}
		entry.Class = "go-" + sub
		entry.Scopes, entry.ScopeUnknown = goScopes(entry, rest[1:], workspace)
	case "cargo":
		rest := args
		// +toolchain 与全局 --manifest-path/--config 在子命令前。
		for len(rest) > 0 {
			switch {
			case strings.HasPrefix(rest[0], "+"):
				rest = rest[1:]
			case rest[0] == "--manifest-path" && len(rest) > 1:
				segmentLocalDir(manifestDir(rest[1]))
				rest = rest[2:]
			case strings.HasPrefix(rest[0], "--manifest-path="):
				segmentLocalDir(manifestDir(strings.TrimPrefix(rest[0], "--manifest-path=")))
				rest = rest[1:]
			case rest[0] == "--config" && len(rest) > 1:
				rest = rest[2:]
			case strings.HasPrefix(rest[0], "--config="):
				rest = rest[1:]
			default:
				goto cargoSub
			}
		}
	cargoSub:
		if len(rest) == 0 {
			return validationEntry{}, false
		}
		sub := strings.ToLower(rest[0])
		if sub != "test" && sub != "check" && sub != "clippy" {
			return validationEntry{}, false
		}
		rest = rest[1:]
		if mp := flagValue(rest, "--manifest-path"); mp != "" {
			segmentLocalDir(manifestDir(mp))
		}
		if nonExecutingCargo(rest) {
			return validationEntry{}, false
		}
		entry.Class = "cargo-" + sub
		if flagValue(rest, "-p", "--package") != "" || hasFlag(rest, "--exclude") {
			// 包名与目录无可靠对应:--exclude 也可能正好排除
			// 改动包。范围未知,通过不算覆盖。
			entry.ScopeUnknown = true
		} else {
			moduleScope()
		}
	case "ada":
		if len(args) == 0 || strings.ToLower(args[0]) != "check" {
			return validationEntry{}, false
		}
		if nonExecutingGeneric("ada", args[1:]) {
			return validationEntry{}, false
		}
		entry.Class = "ada-check"
		moduleScope()
	case "make", "gmake":
		class, dirs, ok := makeValidation(args)
		if !ok || nonExecutingMake(args) {
			return validationEntry{}, false
		}
		for _, d := range dirs {
			segmentLocalDir(d) // make -C a -C b 逐层进入
		}
		entry.Class = class
		moduleScope()
	case "pytest":
		if nonExecutingPytest(args) {
			return validationEntry{}, false
		}
		entry.Class = "pytest"
		entry.Scopes, entry.ScopeUnknown = pytestScopes(entry, args, workspace)
	case "python", "python3", "py":
		if len(args) < 2 || args[0] != "-m" ||
			strings.ToLower(args[1]) != "pytest" {
			return validationEntry{}, false
		}
		if nonExecutingPytest(args[2:]) {
			return validationEntry{}, false
		}
		entry.Class = "pytest"
		entry.Scopes, entry.ScopeUnknown = pytestScopes(entry, args[2:], workspace)
	case "tsc", "eslint", "vitest", "jest":
		return toolSegmentEntry(prog, args, entry, workspace)
	case "npx", "pnpx":
		// npx tsc/eslint/…:跳过 npx 自身的 flag 取工具名。
		for i, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			switch tool := shellProgramName(a); tool {
			case "tsc", "eslint", "vitest", "jest":
				return toolSegmentEntry(tool, args[i+1:], entry, workspace)
			}
			return validationEntry{}, false
		}
		return validationEntry{}, false
	case "npm", "pnpm", "yarn", "bun":
		class := npmValidationClass(prog, args)
		if class == "" || nonExecutingGeneric(prog, args) {
			return validationEntry{}, false
		}
		if prefix := prefixArgOf(args); prefix != "" {
			segmentLocalDir(prefix)
		}
		entry.Class = class
		moduleScope()
	default:
		return validationEntry{}, false
	}
	if !entry.KnownDir {
		entry.Scopes = nil
		entry.ScopeUnknown = true
	}
	return entry, true
}

// toolSegmentEntry 处理 tsc/eslint/vitest/jest 直跑与 npx
// 形式:非执行参数整段拒绝,作用域按路径参数/项目参数判定。
func toolSegmentEntry(prog string, args []string, entry validationEntry, workspace string) (validationEntry, bool) {
	if nonExecutingTool(prog, args) {
		return validationEntry{}, false
	}
	entry.Class = prog
	switch prog {
	case "tsc":
		if proj := flagValue(args, "-p", "--project"); proj != "" {
			dir := proj
			if strings.HasSuffix(strings.ToLower(proj), ".json") {
				dir = path.Dir(strings.ReplaceAll(proj, "\\", "/"))
			}
			entry.Scopes = []validationScope{{Prefix: joinScopePrefix(entry.Module, dir, workspace), Recursive: true}}
		} else if files := positionalArgs(args, tscValueFlags); len(files) > 0 {
			for _, f := range files {
				// 文件参数作用域是文件本身,目录参数(tsc -b
				// packages/a)作用域是目录下全部。
				recursive := !strings.Contains(path.Base(strings.ReplaceAll(f, "\\", "/")), ".")
				entry.Scopes = append(entry.Scopes, validationScope{
					Prefix: joinScopePrefix(entry.Module, f, workspace), Recursive: recursive,
				})
			}
		} else {
			entry.Scopes = []validationScope{{Prefix: entry.Module, Recursive: true}}
		}
	case "eslint":
		if hasFlag(args, "--ignore-pattern", "--ignore-path") {
			entry.ScopeUnknown = true
		} else if paths := positionalArgs(args, eslintValueFlags); len(paths) > 0 {
			for _, p := range paths {
				entry.Scopes = append(entry.Scopes, validationScope{
					Prefix:    joinScopePrefix(entry.Module, globBase(p), workspace),
					Recursive: true,
				})
			}
		} else {
			entry.Scopes = []validationScope{{Prefix: entry.Module, Recursive: true}}
		}
	default: // jest/vitest:位置参数是名称/路径正则,不是目录
		if hasFlag(args, "--testPathIgnorePatterns", "--exclude") {
			entry.ScopeUnknown = true
		} else {
			entry.Scopes = []validationScope{{Prefix: entry.Module, Recursive: true}}
		}
	}
	if !entry.KnownDir {
		entry.Scopes = nil
		entry.ScopeUnknown = true
	}
	return entry, true
}

// manifestDir 取 --manifest-path 的目录:指向 Cargo.toml 取
// 其目录,指向目录原样。
func manifestDir(p string) string {
	if strings.HasSuffix(strings.ToLower(p), ".toml") {
		return path.Dir(strings.ReplaceAll(p, "\\", "/"))
	}
	return p
}

// makeValidation 解析 make 参数:目标含 test/check 才算验证
// (make -C ada_chat test、make test -C ada_chat 都认),
// 返回类别与 -C 目录链(逐层进入)。
func makeValidation(args []string) (string, []string, bool) {
	var dirs []string
	class := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" || a == "--directory":
			if i+1 < len(args) {
				dirs = append(dirs, args[i+1])
				i++
			}
		case strings.HasPrefix(a, "--directory="):
			dirs = append(dirs, strings.TrimPrefix(a, "--directory="))
		case strings.HasPrefix(a, "-C") && len(a) > 2:
			dirs = append(dirs, a[2:])
		case a == "-f" || a == "--file" || a == "--makefile" ||
			a == "-o" || a == "--old-file" || a == "-W" ||
			a == "--what-if" || a == "-I" || a == "--include-dir" ||
			a == "-j" || a == "--jobs" || a == "-l" ||
			a == "--load-average" || a == "-O" || a == "--output-sync":
			i++ // 跳过 flag 值,免得被误认目标
		case strings.HasPrefix(a, "-"):
			// 其它 flag 不影响目标识别
		case isEnvAssignment(a):
			// make VAR=value test:变量赋值不是目标
		default:
			if (a == "test" || a == "check") && class == "" {
				class = "make-" + a
			}
		}
	}
	return class, dirs, class != ""
}

// goScopes 按 go test/vet/build 的包参数算作用域:
//   - 无包参数:只跑当前目录一个包(直属文件);
//   - ./... 与 ./dir/...:递归;./dir 与 .:直属文件;
//   - 相对/绝对路径同理叠到模块上并锚点归一;
//   - import 路径:有工作区锚点且能读模块 go.mod 时按
//     module 路径映射回目录,否则范围未知(不猜);
//   - all/std/cmd 等元模式范围未知。
func goScopes(entry validationEntry, args []string, workspace string) ([]validationScope, bool) {
	pkgs := goPackageArgs(args)
	if len(pkgs) == 0 {
		return []validationScope{{Prefix: entry.Module}}, false
	}
	var scopes []validationScope
	for _, pkg := range pkgs {
		scope, ok := goPackageScope(entry.Module, pkg, workspace)
		if !ok {
			return nil, true
		}
		scopes = append(scopes, scope)
	}
	return scopes, false
}

// goPackageArgs 取包参数:跳过 flag 与其值,-args 之后是
// 测试二进制参数不再是包;-- 后全是包。
func goPackageArgs(args []string) []string {
	var pkgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-args" {
			break
		}
		if a == "--" {
			pkgs = append(pkgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
			if !strings.Contains(a, "=") && goValueFlags[name] && i+1 < len(args) {
				i++
			}
			continue
		}
		pkgs = append(pkgs, a)
	}
	return pkgs
}

// goValueFlags 是 go test/vet/build 中带独立值的 flag 名
// (无 = 时下一参数是值不是包)。
var goValueFlags = map[string]bool{
	"run": true, "bench": true, "fuzz": true, "skip": true,
	"count": true, "timeout": true, "parallel": true, "cpu": true,
	"shuffle": true, "tags": true, "o": true, "exec": true,
	"coverprofile": true, "coverpkg": true, "covermode": true,
	"ldflags": true, "gcflags": true, "asmflags": true,
	"gccgoflags": true, "mod": true, "modfile": true,
	"vettool": true, "list": true, "test.run": true,
	"test.bench": true, "test.skip": true, "test.count": true,
	"test.timeout": true, "test.parallel": true, "test.cpu": true,
	"test.shuffle": true, "test.coverprofile": true,
	"test.fuzz": true, "test.list": true, "fuzzminimizetime": true,
	"fuzztime": true, "fuzzworker": true, "blockprofile": true,
	"blockprofilerate": true, "cpuprofile": true, "memprofile": true,
	"memprofilerate": true, "mutexprofile": true,
	"mutexprofilefraction": true, "trace": true, "outputdir": true,
	"overlay": true, "p": true, "toolexec": true, "workfile": true,
	"pkgdir": true, "installsuffix": true, "compiler": true,
	"buildmode": true,
}

func goPackageScope(module, pkg, workspace string) (validationScope, bool) {
	p := strings.ReplaceAll(strings.TrimSpace(pkg), "\\", "/")
	if p == "" {
		return validationScope{}, false
	}
	recursive := false
	if strings.HasSuffix(p, "/...") {
		recursive = true
		p = strings.TrimSuffix(p, "/...")
		if p == "" {
			p = "."
		}
	} else if p == "..." {
		return validationScope{}, false
	}
	// 文件列表形式 go test ./x_test.go:作用域是文件本身。
	if strings.HasSuffix(p, ".go") {
		return validationScope{Prefix: joinScopePrefix(module, p, workspace)}, true
	}
	if p == "." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") ||
		p == ".." || isAbsModulePath(normalizeValidationModule(p)) {
		return validationScope{
			Prefix: joinScopePrefix(module, p, workspace), Recursive: recursive,
		}, true
	}
	// import 路径:靠模块 go.mod 的 module 声明映射回目录;
	// 无锚点/读不到/不是本模块包(std、依赖、all)范围未知。
	if modPath := goModulePath(workspace, module); modPath != "" {
		if p == modPath {
			return validationScope{Prefix: module, Recursive: recursive}, true
		}
		if strings.HasPrefix(p, modPath+"/") {
			rel := strings.TrimPrefix(p, modPath+"/")
			return validationScope{
				Prefix: joinScopePrefix(module, rel, workspace), Recursive: recursive,
			}, true
		}
	}
	return validationScope{}, false
}

// goModulePath 读模块目录 go.mod 的 module 声明(限量读,
// 只认首个 module 行)。无工作区锚点且模块相对时读不到
// (不知道相对谁),返回空——import 路径范围随之未知,漏记。
func goModulePath(workspace, module string) string {
	dir := ""
	switch {
	case isAbsModulePath(module):
		dir = module
	case workspace != "" && isAbsModulePath(normalizeValidationModule(workspace)):
		dir = filepath.Join(workspace, filepath.FromSlash(module))
	default:
		return ""
	}
	raw, ok := readMarkerFile(filepath.Join(dir, "go.mod"), 256<<10)
	if !ok {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") || strings.HasPrefix(line, "module\t") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return strings.Trim(fields[1], `"`)
			}
		}
		if strings.HasPrefix(line, "module(") {
			break
		}
	}
	return ""
}

// pytestScopes 按 pytest 路径参数算作用域:无路径参数跑
// 模块全部;有路径(nodeid 取 :: 前)只覆盖那些路径。
func pytestScopes(entry validationEntry, args []string, workspace string) ([]validationScope, bool) {
	if hasFlag(args, "--ignore", "--ignore-glob") {
		// 忽略路径可能正好排除改动文件,作用域未知不猜覆盖。
		return nil, true
	}
	paths := positionalArgs(args, pytestValueFlags)
	if len(paths) == 0 {
		return []validationScope{{Prefix: entry.Module, Recursive: true}}, false
	}
	var scopes []validationScope
	for _, p := range paths {
		if i := strings.Index(p, "::"); i >= 0 {
			p = p[:i]
		}
		if p == "" || p == "-" {
			continue
		}
		scopes = append(scopes, validationScope{
			Prefix: joinScopePrefix(entry.Module, globBase(p), workspace), Recursive: true,
		})
	}
	if len(scopes) == 0 {
		return nil, true
	}
	return scopes, false
}

var pytestValueFlags = map[string]bool{
	"-k": true, "-m": true, "-o": true, "-p": true, "-c": true,
	"-W": true, "-n": true, "--rootdir": true, "--ignore": true,
	"--ignore-glob": true, "--deselect": true, "--tb": true,
	"--maxfail": true, "--durations": true, "--dist": true,
	"--junitxml": true, "--junit-xml": true, "--cov": true,
	"--cov-report": true, "--cov-config": true, "--override-ini": true,
	"--log-file": true, "--basetemp": true, "--confcutdir": true,
	"--import-mode": true, "--assert": true, "--capture": true,
	"--color": true, "--code-highlight": true, "--pastebin": true,
}

var tscValueFlags = map[string]bool{
	"-p": true, "--project": true, "--outDir": true, "--outFile": true,
	"--rootDir": true, "--module": true, "--target": true,
	"--lib": true, "--types": true, "--typeRoots": true,
	"--moduleResolution": true, "--jsx": true, "--declarationDir": true,
	"--tsBuildInfoFile": true, "--baseUrl": true, "--paths": true,
}

var eslintValueFlags = map[string]bool{
	"--config": true, "-c": true, "--ext": true, "--ignore-pattern": true,
	"--ignore-path": true, "--format": true, "-f": true,
	"--output-file": true, "-o": true, "--parser": true,
	"--parser-options": true, "--plugin": true, "--rule": true,
	"--rulesdir": true, "--resolve-plugins-relative-to": true,
	"--cache-location": true, "--cache-strategy": true,
	"--max-warnings": true, "--env": true, "--global": true,
	"--flag": true,
}

// positionalArgs 取位置参数:跳过 flag 与已知带值 flag 的值,
// -- 之后全是位置参数。未知 flag 的值可能被误当位置参数,
// 调用方作用域只会因此多一条窄范围,不放大到模块全量。
func positionalArgs(args []string, valueFlags map[string]bool) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.SplitN(a, "=", 2)[0]
			if !strings.Contains(a, "=") && valueFlags[name] && i+1 < len(args) {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// flagValue 取 flag 的值(--flag value / --flag=value /
// -p value / -p=value),没有返回空。
func flagValue(args []string, names ...string) string {
	for i, a := range args {
		for _, name := range names {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
			if strings.HasPrefix(a, name+"=") {
				return strings.TrimPrefix(a, name+"=")
			}
		}
	}
	return ""
}

func hasFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, name := range names {
			if a == name || strings.HasPrefix(a, name+"=") {
				return true
			}
		}
	}
	return false
}

// globBase 把 glob 路径截到第一个通配段之前:src/**/*.ts
// 的作用域按 src 递归记,不按字面 ** 段匹配文件。
func globBase(p string) string {
	parts := strings.Split(strings.ReplaceAll(p, "\\", "/"), "/")
	var kept []string
	for _, part := range parts {
		if strings.ContainsAny(part, "*?[") {
			break
		}
		kept = append(kept, part)
	}
	if len(kept) == 0 {
		return "."
	}
	return strings.Join(kept, "/")
}

// joinScopePrefix 把目标路径叠到模块上并锚点归一:绝对目标
// 认它本身(锚点内归一相对、锚点外保持绝对不覆盖本仓),
// 相对目标逐层拼并消解 ./ ../(逃出根的 ../ 靠锚点解析成
// 工作区外绝对,无锚点保持 ../ 形态不与本仓相对路径等价)。
func joinScopePrefix(module, target, workspace string) string {
	if module == validationUnknownModule {
		return validationUnknownModule
	}
	return anchorModule(joinValidationModule(module, target), workspace)
}

// scopeCoversFile 判定一条作用域是否覆盖改动文件(两者都已
// 锚点归一):递归覆盖前缀下全部,非递归只覆盖目录直属
// 文件或文件本身;相对与绝对形态互不覆盖(无锚点不猜
// 等价),根递归只覆盖工作区相对文件不覆盖外部绝对文件。
func scopeCoversFile(scope validationScope, file string) bool {
	prefix := normalizeValidationModule(scope.Prefix)
	file = normalizeValidationModule(file)
	if prefix == validationUnknownModule || file == validationUnknownModule {
		return false
	}
	if scope.Recursive {
		if prefix == "." {
			return !isAbsModulePath(file) && file != ".." &&
				!strings.HasPrefix(file, "../")
		}
		return file == prefix || strings.HasPrefix(file, prefix+"/")
	}
	if file == prefix {
		return true
	}
	dir := path.Dir(file)
	if prefix == "." {
		return dir == "."
	}
	return dir == prefix
}

func scopesCoverFile(scopes []validationScope, file string) bool {
	for _, s := range scopes {
		if scopeCoversFile(s, file) {
			return true
		}
	}
	return false
}

// scopeSuperset 判定通过作用域是否罩住失败作用域:失败的
// 每条范围都被通过的某条范围包含,窄范围通过(go test
// ./internal/app)不清宽范围失败(go test ./...)。
func scopeSuperset(pass, fail []validationScope) bool {
	if len(pass) == 0 || len(fail) == 0 {
		return false
	}
	for _, f := range fail {
		covered := false
		for _, p := range pass {
			if scopeContains(p, f) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func scopeContains(outer, inner validationScope) bool {
	o := normalizeValidationModule(outer.Prefix)
	i := normalizeValidationModule(inner.Prefix)
	if o == i {
		return outer.Recursive || !inner.Recursive
	}
	if !outer.Recursive {
		return false
	}
	if o == "." {
		return !isAbsModulePath(i) && i != ".." && !strings.HasPrefix(i, "../")
	}
	return strings.HasPrefix(i, o+"/")
}

// ---- 非执行参数识别 ----
//
// 只打印信息/只收集/只列举的调用没有真跑验证:整段不算
// 验证,通过不清失败、不算覆盖。判定宁可漏记:真验证带了
// --help 之类参数被漏记,好过 tsc --version 冒充已验证。

// nonExecutingGeneric 认各工具通用的非执行 token 与版本
// flag(版本 flag 因工具而异:-v 在 go/cargo/pytest 是
// verbose,在 tsc/eslint/npm/make 是 version)。
func nonExecutingGeneric(prog string, args []string) bool {
	for _, a := range args {
		switch a {
		case "--help", "-h", "-help", "--version", "-version",
			"--dry-run", "--watch", "--watchAll", "--list",
			"--collect-only", "--collectonly", "--co",
			"--listTests", "--showConfig", "--show-config":
			return true
		}
		if strings.HasPrefix(a, "--help=") || strings.HasPrefix(a, "--version=") {
			return true
		}
	}
	switch prog {
	case "tsc", "eslint", "jest", "vitest", "npm", "pnpm",
		"yarn", "bun", "make":
		if hasFlag(args, "-v") {
			return true
		}
	case "pytest", "cargo":
		if hasFlag(args, "-V") {
			return true
		}
	}
	return false
}

func nonExecutingGo(sub string, args []string) bool {
	if nonExecutingGeneric("go", args) {
		return true
	}
	for _, a := range args {
		if a == "-args" {
			break // 其后是测试二进制参数,不再是 go flag
		}
		name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
		if name == "list" || name == "test.list" {
			return true // 只列测试名不执行
		}
		if name == "n" {
			return true // -n 只打印命令不执行
		}
		if name == "exec" {
			v := flagValue(args, "-exec", "--exec")
			switch shellProgramName(v) {
			case "echo", "true", "printf", "cat", "ls", ":":
				return true // -exec echo 假执行测试二进制
			}
		}
	}
	if sub != "test" {
		return false
	}
	// -run '^$' 把测试全过滤掉:没有 bench/fuzz 真跑时整段
	// 没执行任何用例;-skip '.*' 同理跳过全部。
	bench := flagValue(args, "-bench", "--bench", "-test.bench")
	fuzz := flagValue(args, "-fuzz", "--fuzz", "-test.fuzz")
	benchRuns := bench != "" && !emptyMatchPattern(bench)
	fuzzRuns := fuzz != "" && !emptyMatchPattern(fuzz)
	if run, ok := flagPresent(args, "-run", "--run", "-test.run"); ok &&
		emptyMatchPattern(run) && !benchRuns && !fuzzRuns {
		return true
	}
	if skip, ok := flagPresent(args, "-skip", "--skip", "-test.skip"); ok &&
		matchAllPattern(skip) && !benchRuns && !fuzzRuns {
		return true
	}
	return false
}

func nonExecutingCargo(args []string) bool {
	if nonExecutingGeneric("cargo", args) {
		return true
	}
	if hasFlag(args, "--no-run") {
		return true // 只编译不运行测试
	}
	// 组合短 flag -Vq/-hv 里的版本/帮助(cargo -v 是 verbose)。
	for _, a := range args {
		if a == "--" {
			break
		}
		if isCombinedShort(a, "hvVq") && strings.ContainsAny(a, "hV") {
			return true
		}
	}
	return false
}

func nonExecutingPytest(args []string) bool {
	if nonExecutingGeneric("pytest", args) {
		return true
	}
	for _, a := range args {
		switch a {
		case "--setup-only", "--fixtures", "--fixtures-per-test",
			"--markers", "--trace-config":
			return true
		}
		// 组合短 flag -hv/-Vq:含带值 flag(k/m/o/p/c/W)的
		// token 是 -k<值> 形式,不按组合解读。
		if isCombinedShort(a, "hvVqxsrl") && strings.ContainsAny(a, "hV") {
			return true
		}
	}
	return false
}

func nonExecutingMake(args []string) bool {
	if nonExecutingGeneric("make", args) {
		return true
	}
	for _, a := range args {
		switch a {
		case "--just-print", "--recon", "--question", "--touch",
			"--print-data-base":
			return true
		}
		// 组合短 flag -n/-q/-t/-v/-h/-p:只打印/只提问/只
		// touch/只打数据库都不真跑目标。-C/-f/-j 等带值
		// flag 的 token 含集合外字符,不会误判。
		if isCombinedShort(a, "bBeiknqrRstvwhpd") &&
			strings.ContainsAny(a, "nqtvhp") {
			return true
		}
	}
	return false
}

func nonExecutingTool(prog string, args []string) bool {
	if nonExecutingGeneric(prog, args) {
		return true
	}
	switch prog {
	case "tsc":
		if hasFlag(args, "--init", "--showConfig", "--listFilesOnly", "-w") {
			return true
		}
	case "eslint":
		if hasFlag(args, "--print-config", "--init", "--inspect-config") {
			return true
		}
	case "jest", "vitest":
		if len(args) > 0 && (args[0] == "list" || args[0] == "watch") {
			return true
		}
		if name, ok := flagPresent(args, "-t", "--testNamePattern",
			"--testPathPattern", "--testPathPatterns"); ok &&
			emptyMatchPattern(name) {
			return true
		}
	}
	return false
}

// flagPresent 取 flag 值并报告是否出现(值可为空串,如
// -run ”),与 flagValue 的空串即缺席区分。
func flagPresent(args []string, names ...string) (string, bool) {
	for i, a := range args {
		for _, name := range names {
			if a == name {
				if i+1 < len(args) {
					return args[i+1], true
				}
				return "", true
			}
			if strings.HasPrefix(a, name+"=") {
				return strings.TrimPrefix(a, name+"="), true
			}
		}
	}
	return "", false
}

// emptyMatchPattern 认匹配不到任何用例名的正则(^$ 等)。
func emptyMatchPattern(p string) bool {
	switch strings.TrimSpace(p) {
	case "", "^$", "$^", "^(?:)$", "^()$", "^$|^$":
		return true
	}
	return false
}

// matchAllPattern 认匹配全部用例名的正则(-skip 用)。
func matchAllPattern(p string) bool {
	switch strings.TrimSpace(p) {
	case ".", ".*", ".+", "^.*$", "^.+$", "^.*", ".*$":
		return true
	}
	return false
}

// isCombinedShort 认单横线组合短 flag(-hv、-nq):字符全在
// allowed 集合内才算,避免把 -khelp、-Cdir 误读成组合。
func isCombinedShort(tok, allowed string) bool {
	if len(tok) < 2 || tok[0] != '-' || strings.HasPrefix(tok, "--") {
		return false
	}
	for _, r := range tok[1:] {
		if !strings.ContainsRune(allowed, r) {
			return false
		}
	}
	return true
}

// npmValidationClass 认 npm/pnpm/yarn/bun 的验证脚本:脚本名
// 必须命中白名单(test/lint/typecheck/check/build/verify 等,
// 可带 :后缀如 test:unit、build:prod);deploy/start/dev/
// serve/publish/release/watch 等运行/发布类脚本不是验证,
// 跑了不算已验证。--prefix/-C/--cwd 的目录参数跳过(模块
// 另行识别)。
func npmValidationClass(prog string, args []string) string {
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--prefix" || a == "-C" || a == "--dir" || a == "--cwd" {
			i++ // 跳过目录值
			continue
		}
		if strings.HasPrefix(a, "--prefix=") || strings.HasPrefix(a, "--dir=") ||
			strings.HasPrefix(a, "--cwd=") {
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
