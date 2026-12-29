// Package validation 是 shell 验证命令与写文件形态的共享分类器
// (基础设施,纯函数无状态):policy/completion-audit 的完成核对与
// 宿主汇报共用同一口径的落点(ADR 0034 共享分类器方向的第一步,
// 宿主 validation_classify 的工作区锚点语义尚未迁入)。
//
// 口径故意从严(宁可漏记不误报):退出码不可掩盖、非执行参数不算
// 验证、覆盖按作用域判定;shell 写文件只认形态明确的写入。

package validation

// 严格验证命令分类：口径对齐宿主 ada_chat 的 validation_classify
// （插件层不能 import 宿主，故规则在此对齐复刻、只保留本插件原有
// 白名单程序，不扩围）：
//   - 退出码不可掩盖：只认单命令或纯 && 链；||/|/;/&/换行/重定向/
//     命令替换一律不算（& 后台与换行后 echo 都能让失败被成功掩盖）；
//   - 非执行参数不算验证：--help/--version/--collect-only/-list/
//     -run '^$'/-exec echo/--no-run/make -n 等只打印/只收集/假执行；
//   - 覆盖按作用域判定：每段验证算出覆盖的目录范围（cd/dir 参数/
//     包路径逐层叠加），写 A 跑 B 不覆盖 A。插件没有工作区锚点，
//     相对与绝对路径互不覆盖、import 路径/包名等识别不出的作用域
//     整条不算——一律漏记方向，宁可报未验证不误报已验证。

import (
	"encoding/json"
	"path"
	"strings"
)

// Scope 是一段验证实际覆盖的路径范围：prefix 为归一路径
// （"." 为工作区根相对、或绝对路径），Recursive 表示覆盖 Prefix 下
// 全部文件，否则只覆盖 Prefix 目录直属文件或 Prefix 本身。
type Scope struct {
	Prefix    string
	Recursive bool
}

const unknownDir = "\x00unknown-dir"

// NormalizePath 归一路径：反斜杠转斜杠、消解 ./、虚拟根 /workspace
// 折成相对根 "."、Windows 盘符小写。
func NormalizePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || p == "/workspace" {
		return "."
	}
	p = strings.TrimPrefix(p, "/workspace/")
	if len(p) >= 2 && p[1] == ':' {
		p = strings.ToLower(p[:1]) + p[1:]
	}
	return path.Clean(p)
}

func isAbsPath(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) >= 3 && p[1] == ':' && p[2] == '/'
}

// joinPath 把 target 叠到 base：target 绝对认它本身；含展开字符
// （$/%/`/~）的目录不可信，记未知永不覆盖。
func joinPath(base, target string) string {
	if strings.ContainsAny(target, "$%`") || strings.HasPrefix(target, "~") {
		return unknownDir
	}
	if target = NormalizePath(target); isAbsPath(target) {
		return target
	}
	if base == unknownDir {
		return unknownDir
	}
	if base == "." {
		return target
	}
	return NormalizePath(base + "/" + target)
}

func ScopeCoversFile(s Scope, file string) bool {
	if s.Prefix == unknownDir || file == unknownDir {
		return false
	}
	if s.Recursive {
		if s.Prefix == "." {
			return !isAbsPath(file) && file != ".." && !strings.HasPrefix(file, "../")
		}
		return file == s.Prefix || strings.HasPrefix(file, s.Prefix+"/")
	}
	return file == s.Prefix || path.Dir(file) == s.Prefix
}

// parseSegments 一遍切分：引号外 && 分段、空格分 token（引号去掉、
// 引号内运算符是字面量，如 -run '^$'）；其它运算符（||/|/;/&/重定向/
// 换行/命令替换）整条拒绝。
func parseSegments(cmd string) ([][]string, bool) {
	var segs [][]string
	var fields []string
	var cur strings.Builder
	var quote rune
	started := false
	flushToken := func() {
		if started {
			fields = append(fields, cur.String())
			cur.Reset()
			started = false
		}
	}
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			if r == '\\' && quote == '"' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
				i++
			}
			cur.WriteRune(runes[i])
			continue
		}
		switch {
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t':
			flushToken()
		case r == '&' && i+1 < len(runes) && runes[i+1] == '&':
			flushToken()
			segs, fields = append(segs, fields), nil
			i++
		case strings.ContainsRune("\n\r;|><`&", r):
			return nil, false
		case r == '$' && i+1 < len(runes) && runes[i+1] == '(':
			return nil, false
		case r == '\\' && i+1 < len(runes) && strings.ContainsRune(" \t'\"&|;", runes[i+1]):
			i++
			cur.WriteRune(runes[i])
			started = true
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	flushToken()
	return append(segs, fields), true
}

func progName(tok string) string {
	name := strings.ToLower(path.Base(strings.ReplaceAll(tok, "\\", "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".com"} {
		name = strings.TrimSuffix(name, ext)
	}
	return name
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

func flagPresent(args []string, names ...string) (string, bool) {
	for i, a := range args {
		for _, name := range names {
			if a == name && i+1 < len(args) {
				return args[i+1], true
			}
			if a == name {
				return "", true
			}
			if strings.HasPrefix(a, name+"=") {
				return strings.TrimPrefix(a, name+"="), true
			}
		}
	}
	return "", false
}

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

func emptyMatchPattern(p string) bool {
	switch strings.TrimSpace(p) {
	case "", "^$", "$^", "^(?:)$", "^()$", "^$|^$":
		return true
	}
	return false
}

func matchAllPattern(p string) bool {
	switch strings.TrimSpace(p) {
	case ".", ".*", ".+", "^.*$", "^.+$", "^.*", ".*$":
		return true
	}
	return false
}

// nonExecutingGeneric 认通用非执行 token；版本短 flag 因工具而异
// （-v 在 go/cargo/pytest 是 verbose，在 npm/make 是 version）。
func nonExecutingGeneric(prog string, args []string) bool {
	for _, a := range args {
		switch a {
		case "--help", "-h", "-help", "--version", "-version", "--dry-run",
			"--watch", "--watchAll", "--list", "--collect-only",
			"--collectonly", "--co", "--listTests", "--showConfig", "--show-config":
			return true
		}
		if strings.HasPrefix(a, "--help=") || strings.HasPrefix(a, "--version=") {
			return true
		}
	}
	switch prog {
	case "npm", "make":
		return hasFlag(args, "-v")
	case "pytest", "cargo":
		return hasFlag(args, "-V")
	}
	return false
}

func nonExecutingGo(sub string, args []string) bool {
	if nonExecutingGeneric("go", args) {
		return true
	}
	for _, a := range args {
		if a == "-args" {
			break
		}
		switch name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-"); name {
		case "list", "test.list", "n": // 只列测试名 / 只打印命令
			return true
		case "exec":
			v, _ := flagPresent(args, "-exec", "--exec")
			if f := strings.Fields(v); len(f) > 0 {
				switch progName(f[0]) {
				case "echo", "true", "printf", "cat", "ls", ":":
					return true // -exec echo 假执行测试二进制
				}
			}
		}
	}
	if sub != "test" {
		return false
	}
	bench, _ := flagPresent(args, "-bench", "--bench", "-test.bench")
	fuzz, _ := flagPresent(args, "-fuzz", "--fuzz", "-test.fuzz")
	runsOther := bench != "" && !emptyMatchPattern(bench) || fuzz != "" && !emptyMatchPattern(fuzz)
	if run, ok := flagPresent(args, "-run", "--run", "-test.run"); ok && emptyMatchPattern(run) && !runsOther {
		return true
	}
	skip, ok := flagPresent(args, "-skip", "--skip", "-test.skip")
	return ok && matchAllPattern(skip) && !runsOther
}

var goValueFlags = map[string]bool{
	"run": true, "bench": true, "fuzz": true, "skip": true, "count": true,
	"timeout": true, "parallel": true, "cpu": true, "shuffle": true,
	"tags": true, "o": true, "exec": true, "coverprofile": true,
	"coverpkg": true, "covermode": true, "ldflags": true, "gcflags": true,
	"asmflags": true, "mod": true, "modfile": true, "vettool": true,
	"list": true, "test.run": true, "test.bench": true, "test.skip": true,
	"test.count": true, "test.timeout": true, "test.parallel": true,
	"test.cpu": true, "test.shuffle": true, "test.coverprofile": true,
	"test.fuzz": true, "test.list": true, "fuzztime": true, "trace": true,
	"outputdir": true, "overlay": true, "p": true, "toolexec": true,
}

func positionalArgs(args []string, valueFlags map[string]bool) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(out, args[i+1:]...)
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.SplitN(a, "=", 2)[0]
			// valueFlags 键名两种写法都认（go 的 "run" 与 pytest 的 "-k"）。
			if !strings.Contains(a, "=") && (valueFlags[name] || valueFlags[strings.TrimLeft(name, "-")]) && i+1 < len(args) {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func goScopes(dir string, args []string) ([]Scope, bool) {
	pkgs := positionalArgs(args, goValueFlags)
	// -args 后是测试二进制参数，positionalArgs 会误收：截断重算。
	for i, a := range args {
		if a == "-args" {
			pkgs = positionalArgs(args[:i], goValueFlags)
			break
		}
	}
	if len(pkgs) == 0 {
		return []Scope{{Prefix: dir}}, true
	}
	var scopes []Scope
	for _, pkg := range pkgs {
		p := strings.ReplaceAll(strings.TrimSpace(pkg), "\\", "/")
		recursive := strings.HasSuffix(p, "/...")
		if recursive {
			if p = strings.TrimSuffix(p, "/..."); p == "" {
				p = "."
			}
		}
		// 只认路径形态包参数；import 路径/all/std 作用域识别不出，
		// 整条不算（漏记），不猜它覆盖了改动文件。
		if p != "." && p != ".." && !strings.HasPrefix(p, "./") &&
			!strings.HasPrefix(p, "../") && !isAbsPath(NormalizePath(p)) {
			return nil, false
		}
		scopes = append(scopes, Scope{Prefix: joinPath(dir, p), Recursive: recursive})
	}
	return scopes, true
}

var pytestValueFlags = map[string]bool{
	"-k": true, "-m": true, "-o": true, "-p": true, "-c": true,
	"-W": true, "-n": true, "--rootdir": true, "--ignore": true,
	"--ignore-glob": true, "--deselect": true, "--tb": true,
	"--maxfail": true, "--durations": true, "--dist": true,
	"--junitxml": true, "--cov": true, "--cov-report": true,
	"--log-file": true, "--basetemp": true, "--import-mode": true,
}

func pytestScopes(dir string, args []string) ([]Scope, bool) {
	if nonExecutingGeneric("pytest", args) || hasFlag(args, "--ignore", "--ignore-glob") {
		return nil, false
	}
	for _, a := range args {
		switch a {
		case "--setup-only", "--fixtures", "--fixtures-per-test", "--markers", "--trace-config":
			return nil, false
		}
		if isCombinedShort(a, "hvVqxsrl") && strings.ContainsAny(a, "hV") {
			return nil, false
		}
	}
	paths := positionalArgs(args, pytestValueFlags)
	if len(paths) == 0 {
		return []Scope{{Prefix: dir, Recursive: true}}, true
	}
	var scopes []Scope
	for _, p := range paths {
		if i := strings.Index(p, "::"); i >= 0 {
			p = p[:i]
		}
		if p != "" && p != "-" {
			// 文件路径记文件本身（recursive 覆盖自身），目录记其下全部。
			scopes = append(scopes, Scope{Prefix: joinPath(dir, p), Recursive: true})
		}
	}
	return scopes, len(scopes) > 0
}

func manifestDir(p string) string {
	if strings.HasSuffix(strings.ToLower(p), ".toml") {
		return path.Dir(strings.ReplaceAll(p, "\\", "/"))
	}
	return p
}

// segmentScopes 判定一段命令：cd 段只更新目录（isValidation=false）；
// 验证段返回覆盖范围。ok=false 表示整条命令不算严格验证。
func segmentScopes(fields []string, dir string) ([]Scope, string, bool, bool) {
	bad := func() ([]Scope, string, bool, bool) { return nil, dir, false, false }
	val := func(scopes []Scope, ok bool) ([]Scope, string, bool, bool) {
		return scopes, dir, true, ok
	}
	stripEnv := func() {
		for len(fields) > 0 && (isEnvAssign(fields[0]) ||
			strings.HasPrefix(fields[0], "$env:") && strings.Contains(fields[0], "=")) {
			fields = fields[1:]
		}
	}
	stripEnv()
	for len(fields) > 1 && progName(fields[0]) == "call" {
		fields = fields[1:]
		stripEnv()
	}
	if len(fields) == 0 {
		return bad()
	}
	prog, args := progName(fields[0]), fields[1:]
	switch prog {
	case "cd", "chdir", "set-location", "sl":
		target := ""
		for _, a := range args {
			switch {
			case a == "--" || strings.EqualFold(a, "/d") || a == "-L" || a == "-P" || a == "-e" || a == "-@":
			case strings.HasPrefix(a, "-") && a != "-" || strings.HasPrefix(a, "+") || target != "":
				return bad()
			default:
				target = a
			}
		}
		if target == "" || target == "-" {
			return bad()
		}
		return nil, joinPath(dir, target), false, true
	case "go":
		rest := args
		for len(rest) > 0 && (rest[0] == "-C" && len(rest) > 1 || strings.HasPrefix(rest[0], "-C=")) {
			if rest[0] == "-C" {
				dir, rest = joinPath(dir, rest[1]), rest[2:]
			} else {
				dir, rest = joinPath(dir, strings.TrimPrefix(rest[0], "-C=")), rest[1:]
			}
		}
		if len(rest) == 0 {
			return bad()
		}
		sub := strings.ToLower(rest[0])
		if sub != "test" && sub != "vet" && sub != "build" || nonExecutingGo(sub, rest[1:]) {
			return bad()
		}
		return val(goScopes(dir, rest[1:]))
	case "pytest":
		return val(pytestScopes(dir, args))
	case "python", "python3":
		if len(args) < 2 || args[0] != "-m" || strings.ToLower(args[1]) != "pytest" {
			return bad()
		}
		return val(pytestScopes(dir, args[2:]))
	case "cargo":
		rest := args
		for len(rest) > 0 {
			switch {
			case strings.HasPrefix(rest[0], "+"):
				rest = rest[1:]
			case rest[0] == "--manifest-path" && len(rest) > 1:
				dir, rest = joinPath(dir, manifestDir(rest[1])), rest[2:]
			case strings.HasPrefix(rest[0], "--manifest-path="):
				dir = joinPath(dir, manifestDir(strings.TrimPrefix(rest[0], "--manifest-path=")))
				rest = rest[1:]
			default:
				goto cargoSub
			}
		}
	cargoSub:
		if len(rest) == 0 || strings.ToLower(rest[0]) != "test" {
			return bad()
		}
		rest = rest[1:]
		if mp, found := flagPresent(rest, "--manifest-path"); found {
			dir = joinPath(dir, manifestDir(mp))
		}
		if nonExecutingGeneric("cargo", rest) || hasFlag(rest, "--no-run", "-p", "--package", "--exclude") {
			return bad()
		}
		for _, a := range rest {
			if a == "--" {
				break
			}
			if isCombinedShort(a, "hvVq") && strings.ContainsAny(a, "hV") {
				return bad()
			}
		}
		return val([]Scope{{Prefix: dir, Recursive: true}}, true)
	case "make", "gmake":
		if nonExecutingGeneric("make", args) {
			return bad()
		}
		foundTest := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "--just-print" || a == "--recon" || a == "--question" ||
				a == "--touch" || a == "--print-data-base" ||
				isCombinedShort(a, "bBeiknqrRstvwhpd") && strings.ContainsAny(a, "nqtvhp"):
				return bad()
			case a == "-C" || a == "--directory":
				if i+1 < len(args) {
					dir, i = joinPath(dir, args[i+1]), i+1
				}
			case strings.HasPrefix(a, "--directory="):
				dir = joinPath(dir, strings.TrimPrefix(a, "--directory="))
			case strings.HasPrefix(a, "-C") && len(a) > 2:
				dir = joinPath(dir, a[2:])
			case a == "-f" || a == "--file" || a == "--makefile" || a == "-o" ||
				a == "--old-file" || a == "-W" || a == "--what-if" || a == "-I" ||
				a == "--include-dir" || a == "-j" || a == "--jobs" || a == "-l" ||
				a == "--load-average" || a == "-O" || a == "--output-sync":
				i++
			case strings.HasPrefix(a, "-") || isEnvAssign(a):
			default:
				foundTest = foundTest || a == "test"
			}
		}
		if !foundTest {
			return bad()
		}
		return val([]Scope{{Prefix: dir, Recursive: true}}, true)
	case "npm":
		var rest []string
		for i := 0; i < len(args); i++ {
			switch a := args[i]; {
			case a == "--prefix" && i+1 < len(args):
				dir, i = joinPath(dir, args[i+1]), i+1
			case strings.HasPrefix(a, "--prefix="):
				dir = joinPath(dir, strings.TrimPrefix(a, "--prefix="))
			default:
				rest = append(rest, a)
			}
		}
		if nonExecutingGeneric("npm", args) || len(rest) == 0 {
			return bad()
		}
		script := ""
		if strings.ToLower(rest[0]) == "test" {
			script = "test"
		} else if strings.ToLower(rest[0]) == "run" && len(rest) > 1 {
			script = strings.ToLower(rest[1])
		}
		if script != "test" && script != "typecheck" && script != "lint" {
			return bad()
		}
		return val([]Scope{{Prefix: dir, Recursive: true}}, true)
	case "dotnet":
		if len(args) == 0 || strings.ToLower(args[0]) != "test" ||
			nonExecutingGeneric("dotnet", args) || hasFlag(args, "--list-tests") {
			return bad()
		}
		targets := positionalArgs(args[1:], map[string]bool{
			"--filter": true, "--framework": true, "-f": true, "--configuration": true,
			"-c": true, "--logger": true, "--results-directory": true,
			"--collect": true, "--settings": true, "-s": true,
			"--verbosity": true, "-v": true, "--runtime": true, "-r": true,
		})
		if len(targets) == 0 {
			return val([]Scope{{Prefix: dir, Recursive: true}}, true)
		}
		var scopes []Scope
		for _, tgt := range targets {
			d, lower := tgt, strings.ToLower(tgt)
			if strings.HasSuffix(lower, ".csproj") || strings.HasSuffix(lower, ".sln") ||
				strings.HasSuffix(lower, ".fsproj") || strings.HasSuffix(lower, ".vbproj") {
				d = path.Dir(strings.ReplaceAll(tgt, "\\", "/"))
			}
			scopes = append(scopes, Scope{Prefix: joinPath(dir, d), Recursive: true})
		}
		return val(scopes, true)
	}
	return bad()
}

// StrictScopes 返回命令的验证覆盖范围：每段都必须是 cd
// 或已知验证命令且无非执行参数、无退出码掩盖；cwd 是 shell 工具的
// dir/cwd 参数（相对工作区），为空按根目录。
func StrictScopes(cmd, cwd string) ([]Scope, bool) {
	if cmd = strings.TrimSpace(cmd); cmd == "" {
		return nil, false
	}
	dir := "."
	if strings.TrimSpace(cwd) != "" {
		if dir = joinPath(".", cwd); dir == unknownDir {
			return nil, false
		}
	}
	segs, ok := parseSegments(cmd)
	if !ok {
		return nil, false
	}
	var scopes []Scope
	validations := 0
	for _, fields := range segs {
		segScopes, newDir, isValidation, segOK := segmentScopes(fields, dir)
		if !segOK {
			return nil, false
		}
		dir = newDir
		if isValidation {
			validations++
			scopes = append(scopes, segScopes...)
		}
	}
	return scopes, validations > 0
}

// IsStrictCmd 报告命令是否是未被掩盖退出码的已知验证
// 命令组合（不看覆盖范围，范围判定见 StrictScopes）。
func IsStrictCmd(cmd string) bool {
	_, ok := StrictScopes(cmd, "")
	return ok
}

// ShellDirArg 取 shell 工具参数里的工作目录（dir/cwd 等字段）。
func ShellDirArg(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"dir", "cwd", "workdir", "workingDir"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// ShellWriteTargets 提取 shell 写文件目标(相对 dir 叠加;空串=写了
// 但路径未记录)。只认形态明确的写入:重定向到文件、tee/cp/mv/ln/
// install 末参、rm/mkdir/touch 参数、sed/perl -i、gofmt -w、
// dd of=、git checkout/restore/apply/reset/clean 等。识别不出不猜
// (漏记方向);验证命令本身不算写。粗切段/token,引号内不切段。
func ShellWriteTargets(cmd, dir string) []string {
	var out []string
	base := "."
	if strings.TrimSpace(dir) != "" {
		base = joinPath(".", dir)
	}
	add := func(targets ...string) {
		for _, t := range targets {
			if t == "" {
				out = append(out, "")
			} else {
				out = append(out, joinPath(base, t))
			}
		}
	}
	for _, seg := range splitShellSegments(cmd) {
		fields := shellTokens(seg)
		kept := fields[:0]
		for i := 0; i < len(fields); i++ {
			tok := fields[i]
			if tok == ">" || tok == ">>" || tok == "1>" || tok == "2>" {
				if i+1 < len(fields) {
					if t := fields[i+1]; t != "/dev/null" && !strings.HasPrefix(t, "&") {
						add(t)
					}
					i++
				}
			} else if strings.HasPrefix(tok, ">") {
				if t := strings.TrimLeft(tok, ">"); t != "" && t != "/dev/null" && !strings.HasPrefix(t, "&") {
					add(t)
				}
			} else {
				kept = append(kept, tok)
			}
		}
		fields = kept
		for len(fields) > 0 && isEnvAssign(fields[0]) {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		prog, args := progName(fields[0]), fields[1:]
		plain := positionalArgs(args, map[string]bool{})
		switch prog {
		case "cd", "chdir", "set-location":
			if len(plain) > 0 {
				base = joinPath(base, plain[len(plain)-1])
			}
		case "tee", "rm", "mkdir", "rmdir", "touch", "truncate":
			add(plain...)
		case "cp", "mv", "ln", "install":
			if len(plain) > 0 {
				add(plain[len(plain)-1])
			}
		case "sed", "perl":
			if hasFlag(args, "-i") || combinedFlag(args, 'i') {
				if len(plain) > 1 {
					add(plain[1:]...)
				} else {
					add("")
				}
			}
		case "gofmt":
			if hasFlag(args, "-w") {
				add(plain...)
			}
		case "dd":
			for _, a := range args {
				if strings.HasPrefix(a, "of=") {
					add(strings.TrimPrefix(a, "of="))
				}
			}
		case "git":
			if len(args) > 0 {
				switch strings.ToLower(args[0]) {
				case "checkout", "restore", "apply", "reset", "clean", "stash", "pull", "merge", "rebase":
					add("")
				}
			}
		}
	}
	return out
}

func combinedFlag(args []string, letter rune) bool {
	for _, a := range args {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsRune(a[1:], letter) {
			return true
		}
	}
	return false
}

// splitShellSegments 按引号外的 &&/;/|/换行粗切段(写检测用)。
func splitShellSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	var quote rune
	for _, r := range cmd {
		switch {
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case r == ';' || r == '|' || r == '\n' || r == '&':
			segs = append(segs, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(segs, cur.String())
}

// shellTokens 粗切 token(引号去掉、引号内空格不切)。
func shellTokens(seg string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			out = append(out, cur.String())
			cur.Reset()
			started = false
		}
	}
	for _, r := range seg {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	flush()
	return out
}

func isEnvAssign(tok string) bool {
	i := strings.IndexByte(tok, '=')
	if i <= 0 {
		return false
	}
	for _, r := range tok[:i] {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
