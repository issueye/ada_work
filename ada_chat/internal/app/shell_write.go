package app

// shell 写入识别(赵云评审 10,复核残余批4):改动统计此前只认
// 写入类工具,shell 里 sed -i / 重定向 / cp 等真改了文件,汇报
// 仍报「未改文件」。这里按命令结构识别 shell 写入:目标文件能
// 确定的进改动段逐个列,确定不了的(脚本写文件、原地编辑通配
// 等)记 unknown,定性明示「经 shell 改动（未逐文件统计）」,
// 不冒充只读。识别宁可漏不可误报:只读命令(cat/grep/ls/echo
// 无重定向、验证命令、dry-run/check 类)不算写入,引号里的
// 重定向符是字面量不算,flag 的值不算文件。包裹层
// (sudo/env/timeout/xargs/bash -c/powershell -Command/cmd /c)
// 剥开看内层;失败的 shell 已发生的写入(重定向先截断、复合
// 命令前段已执行)同样计入,不因后段失败消失。

import (
	"regexp"
	"strings"
)

// shellWriteInfo 是一次 shell 调用的写入识别结果。
type shellWriteInfo struct {
	Files   []string
	Unknown bool // 确认写了文件但目标识别不全
}

// isShellTool 报告工具是不是 shell(与验证识别同口径:认 shell
// 身份 tag,下沉批B;未声明 tag 的旧记录按内置名兜底,声明了
// 其它 tag 的工具以声明为准不按 shell 猜)。
func isShellTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	if toolHasTag(c, toolTagShell) {
		return true
	}
	if len(c.Tags) > 0 {
		return false
	}
	switch strings.ToLower(c.Name) {
	case "run_shell", "shell", "exec":
		return true
	}
	return false
}

// shellWritesOf 识别一次已结束 shell 调用的文件写入。失败也
// 算:重定向在命令运行前就截断/创建目标,复合命令前段的写入
// 不因后段失败而没发生过。
func shellWritesOf(c *ToolCall) shellWriteInfo {
	var info shellWriteInfo
	if !isShellTool(c) || (c.State != ToolDone && c.State != ToolFailed) {
		return info
	}
	cmd := shellCommandText(c)
	if strings.TrimSpace(cmd) == "" {
		return info
	}
	col := &shellWriteCollector{seen: map[string]bool{}}
	col.scan(cmd, 0)
	return col.info
}

type shellWriteCollector struct {
	info shellWriteInfo
	seen map[string]bool
}

func (col *shellWriteCollector) addFile(f string) {
	f = strings.Trim(strings.TrimSpace(f), `"'`)
	if f == "" || f == "-" || f == "/dev/null" || strings.HasPrefix(f, "/dev/") {
		return
	}
	if strings.ContainsAny(f, "*?") || strings.Contains(f, "$") {
		// 通配/变量展开的目标识别不全:确认写了,不逐文件冒充。
		col.info.Unknown = true
		return
	}
	if !col.seen[f] {
		col.seen[f] = true
		col.info.Files = append(col.info.Files, f)
	}
}

// scan 识别一段 shell 文本的写入:引号外重定向 + 每段命令的
// 程序语义;包裹层内层文本递归 scan(depth 封顶防嵌套失控)。
func (col *shellWriteCollector) scan(cmd string, depth int) {
	if depth > 3 {
		return
	}
	files, unknown := redirectFiles(cmd)
	for _, f := range files {
		col.addFile(f)
	}
	if unknown {
		col.info.Unknown = true
	}
	segments, _ := splitShellSegments(cmd)
	for _, seg := range segments {
		col.dispatchSegment(seg, depth)
	}
	// heredoc 内联脚本的写模式在分段 token 里可能被拆散,
	// 对全文再查一次明确写模式(python3 - <<'PY' ...)。
	if scriptWritesFile(cmd) && mentionsInterpreter(cmd) {
		col.info.Unknown = true
	}
}

// dispatchSegment 剥包裹层后按程序语义判定一段命令的写入。
func (col *shellWriteCollector) dispatchSegment(tokens []string, depth int) {
	prog, args, viaXargs, inner := unwrapShellSegment(tokens)
	if inner != "" {
		col.scan(inner, depth+1)
		return
	}
	if prog == "" {
		return
	}
	col.dispatch(prog, args, viaXargs, depth)
}

// unwrapShellSegment 剥 sudo/env/timeout/xargs 等包裹层,返回
// 真程序与参数;bash -c / powershell -Command / cmd /c 这类
// 内层是整段命令文本的经 inner 返回,由调用方递归 scan。
func unwrapShellSegment(tokens []string) (prog string, args []string, viaXargs bool, inner string) {
	for len(tokens) > 0 {
		for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
			tokens = tokens[1:]
		}
		if len(tokens) == 0 {
			return "", nil, viaXargs, ""
		}
		p := shellProgramName(strings.TrimLeft(tokens[0], "({!"))
		rest := tokens[1:]
		switch p {
		case "do", "then", "else", "elif", "!":
			// 循环/条件体包裹:内层命令才是真程序
			// (for f in ...; do sed -i ... $f; done)。
			tokens = rest
		case "sudo", "doas":
			tokens = skipWrapperFlags(rest, "ughpCTD",
				[]string{"--user", "--group", "--host", "--prompt",
					"--close-from", "--command-timeout", "--chdir"})
		case "env":
			if v, ok := shellFlagValue(rest, "S", []string{"--split-string"}); ok {
				return "", nil, viaXargs, v
			}
			rest = skipWrapperFlags(rest, "uC",
				[]string{"--unset", "--chdir"})
			for len(rest) > 0 && isEnvAssignment(rest[0]) {
				rest = rest[1:]
			}
			tokens = rest
		case "command", "builtin":
			if hasAnyFlag(rest, "vV", []string{"--version"}) {
				return "", nil, viaXargs, "" // command -v 是查询
			}
			tokens = skipWrapperFlags(rest, "", nil)
		case "exec", "nohup", "setsid", "time":
			tokens = skipWrapperFlags(rest, "", nil)
		case "nice":
			tokens = skipWrapperFlags(rest, "n", []string{"--adjustment"})
		case "ionice":
			tokens = skipWrapperFlags(rest, "cnp", []string{"--class", "--level", "--pid"})
		case "stdbuf":
			tokens = skipWrapperFlags(rest, "ioe", []string{"--input", "--output", "--error"})
		case "timeout":
			rest = skipWrapperFlags(rest, "ks",
				[]string{"--kill-after", "--signal"})
			if len(rest) > 0 {
				rest = rest[1:] // 时长参数
			}
			tokens = rest
		case "watch":
			rest = skipWrapperFlags(rest, "n", []string{"--interval"})
			if len(rest) == 1 && strings.Contains(rest[0], " ") {
				return "", nil, viaXargs, rest[0]
			}
			tokens = rest
		case "xargs":
			viaXargs = true
			tokens = skipWrapperFlags(rest, "InPdELs",
				[]string{"--replace", "--max-args", "--max-procs",
					"--delimiter", "--eof", "--max-lines", "--max-chars",
					"--arg-file"})
			if len(tokens) == 0 {
				return "", nil, viaXargs, "" // xargs 默认 echo,只读
			}
		case "busybox":
			tokens = rest
		case "flock":
			if v, ok := shellFlagValue(rest, "c", []string{"--command"}); ok {
				return "", nil, viaXargs, v
			}
			rest = skipWrapperFlags(rest, "wE", []string{"--timeout", "--conflict-exit-code"})
			if len(rest) > 0 {
				rest = rest[1:] // 锁文件
			}
			tokens = rest
		case "bash", "sh", "zsh", "dash", "ksh", "ash", "fish":
			if v, ok := shellFlagValue(rest, "c", nil); ok {
				return "", nil, viaXargs, v
			}
			// 脚本文件(bash x.sh)内容不可见:泛脚本不猜写不写,
			// 宁可漏不可误报;heredoc 喂脚本时正文段会被逐段扫。
			return "", nil, viaXargs, ""
		case "powershell", "pwsh":
			for _, name := range []string{"-Command", "-command", "-c"} {
				if v, ok := shellFlagValue(rest, "", []string{name}); ok {
					return "", nil, viaXargs, v
				}
			}
			return "", nil, viaXargs, ""
		case "cmd":
			for i, a := range rest {
				if (strings.EqualFold(a, "/c") || strings.EqualFold(a, "/k")) &&
					i+1 < len(rest) {
					return "", nil, viaXargs, strings.Join(rest[i+1:], " ")
				}
			}
			return "", nil, viaXargs, ""
		default:
			return p, rest, viaXargs, ""
		}
	}
	return "", nil, viaXargs, ""
}

// skipWrapperFlags 跳过包裹层 flag(含带值 flag 的值),返回
// 其后真正的命令 token;首个非 flag 即停。
func skipWrapperFlags(args []string, valueShort string, valueLong []string) []string {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			return args[i+1:]
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			break
		}
		if strings.HasPrefix(a, "--") {
			name, _, hasEq := strings.Cut(a, "=")
			i++
			if !hasEq && containsString(valueLong, name) && i < len(args) {
				i++
			}
			continue
		}
		// 短 flag 簇:带值字母在簇尾时值是下一 token,
		// 其后还有字符时值黏在簇里。
		cluster := a[1:]
		consumedNext := false
		for j := 0; j < len(cluster); j++ {
			if strings.ContainsRune(valueShort, rune(cluster[j])) {
				consumedNext = j == len(cluster)-1
				break
			}
		}
		i++
		if consumedNext && i < len(args) {
			i++
		}
	}
	return args[i:]
}

// positionalArgs 取位置参数:跳过 flag 与带值 flag 的值
// (mkdir -m 755 的 755 不是文件)、重定向符与其目标
// (cp a b > log 的 log 不是 cp 目标)、输入重定向目标。
func shellPositionalArgs(args []string, valueShort string, valueLong []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i+1:]...)
			break
		}
		if _, isRedirect := redirectTarget(a); isRedirect {
			if t, _ := redirectTarget(a); t == "" && i+1 < len(args) {
				i++ // 目标在下一 token
			}
			continue
		}
		if a == "<" || a == "<<" || a == "<<<" {
			i++ // 输入重定向/heredoc 定界符不是参数
			continue
		}
		if strings.HasPrefix(a, "<") && len(a) > 1 {
			continue
		}
		if strings.HasPrefix(a, "--") && len(a) > 2 {
			name, _, hasEq := strings.Cut(a, "=")
			if !hasEq && containsString(valueLong, name) {
				i++
			}
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			cluster := a[1:]
			for j := 0; j < len(cluster); j++ {
				if strings.ContainsRune(valueShort, rune(cluster[j])) {
					if j == len(cluster)-1 {
						i++ // 值在下一 token
					}
					break
				}
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// flagValue 取带值 flag 的值:-o file / -ofile / -so file /
// --output file / --output=file 都认。
func shellFlagValue(args []string, short string, long []string) (string, bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") || (len(long) > 0 && strings.HasPrefix(a, "-")) {
			name, val, hasEq := strings.Cut(a, "=")
			if containsString(long, name) {
				if hasEq {
					return val, true
				}
				if i+1 < len(args) {
					return args[i+1], true
				}
				return "", false
			}
		}
		if short != "" && strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			cluster := a[1:]
			for j := 0; j < len(cluster); j++ {
				if string(cluster[j]) == short {
					if j+1 < len(cluster) {
						return strings.TrimPrefix(cluster[j+1:], "="), true
					}
					if i+1 < len(args) {
						return args[i+1], true
					}
					return "", false
				}
			}
		}
	}
	return "", false
}

// hasAnyFlag 报告 args 里有没有给定 flag(短簇或长名)。
func hasAnyFlag(args []string, short string, long []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		name, _, _ := strings.Cut(a, "=")
		if containsString(long, name) {
			return true
		}
		if short != "" && strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			for _, ch := range a[1:] {
				if strings.ContainsRune(short, ch) {
					return true
				}
			}
		}
	}
	return false
}

// targetDirArg 取 -t dir / --target-directory=dir 的目录值。
func targetDirArg(args []string) string {
	if v, ok := shellFlagValue(args, "t", []string{"--target-directory"}); ok {
		return v
	}
	return ""
}

// dispatch 按程序语义判定写入。viaXargs 时操作对象来自 stdin,
// 目标识别不全记 unknown,不把 flag 值/源文件冒充目标。
func (col *shellWriteCollector) dispatch(prog string, args []string, viaXargs bool, depth int) {
	pos := func(valueShort string, valueLong ...string) []string {
		return shellPositionalArgs(args, valueShort, valueLong)
	}
	switch prog {
	case "tee":
		for _, a := range pos("", "--output-error") {
			col.addFile(a)
		}
	case "cp", "mv", "ln", "copy", "move":
		if viaXargs {
			col.info.Unknown = true
			return
		}
		if dest := targetDirArg(args); dest != "" {
			col.addFile(dest)
		} else if p := pos("St", "--suffix", "--target-directory"); len(p) >= 2 {
			col.addFile(p[len(p)-1])
		} else if len(p) == 1 {
			col.info.Unknown = true
		}
	case "install":
		p := pos("mogSt", "--mode", "--owner", "--group", "--suffix",
			"--target-directory")
		if hasAnyFlag(args, "d", []string{"--directory"}) {
			for _, a := range p {
				col.addFile(a)
			}
		} else if dest := targetDirArg(args); dest != "" {
			col.addFile(dest)
		} else if len(p) >= 2 {
			col.addFile(p[len(p)-1])
		}
	case "rm", "rmdir", "del", "erase", "mkdir", "md", "touch",
		"truncate", "shred":
		if viaXargs {
			col.info.Unknown = true
			return
		}
		var p []string
		switch prog {
		case "mkdir", "md":
			p = pos("m", "--mode")
		case "touch":
			p = pos("tdr", "--date", "--time", "--reference")
		case "truncate":
			p = pos("sr", "--size", "--reference")
		case "shred":
			p = pos("ns", "--iterations", "--size", "--random-source")
		default:
			p = pos("", "--interactive")
		}
		for _, a := range p {
			col.addFile(a)
		}
	case "ren", "rename":
		if p := pos(""); len(p) >= 2 {
			col.addFile(p[1])
		}
	case "chmod", "chown", "chgrp":
		// 首个位置参数是模式/属主,不是文件(--reference 时除外)。
		p := pos("", "--reference")
		if _, hasRef := shellFlagValue(args, "", []string{"--reference"}); !hasRef &&
			len(p) > 0 {
			p = p[1:]
		}
		for _, a := range p {
			col.addFile(a)
		}
	case "sed", "perl", "ruby":
		if hasInPlaceFlag(args) {
			files := inPlaceFiles(args)
			if len(files) == 0 {
				col.info.Unknown = true
			}
			for _, f := range files {
				col.addFile(f)
			}
		} else if prog != "sed" {
			col.scriptWrites(strings.Join(args, " "))
		}
	case "awk", "gawk":
		if hasAnyFlag(args, "i", nil) {
			col.info.Unknown = true // gawk -i inplace
		}
	case "dd":
		for _, a := range args {
			if strings.HasPrefix(a, "of=") {
				col.addFile(strings.TrimPrefix(a, "of="))
			}
		}
	case "patch":
		if !hasAnyFlag(args, "", []string{"--dry-run"}) {
			col.info.Unknown = true
		}
	case "git":
		col.gitWrites(args)
	case "go":
		col.goWrites(args)
	case "cargo":
		if len(args) > 0 {
			switch args[0] {
			case "update", "add", "remove", "fix":
				col.info.Unknown = true
			case "fmt":
				if !hasAnyFlag(args[1:], "", []string{"--check"}) {
					col.info.Unknown = true
				}
			}
		}
	case "npm", "yarn", "pnpm", "bun":
		if prog == "bun" && hasAnyFlag(args, "e", []string{"--eval"}) {
			col.scriptWrites(strings.Join(args, " "))
		} else if len(args) > 0 {
			switch args[0] {
			case "install", "ci", "add", "remove", "update", "upgrade":
				col.info.Unknown = true
			}
		}
	case "make", "gmake", "ninja":
		// 构建脚本默认产出文件;纯查询目标不算。
		readOnly := len(args) > 0
		for _, a := range pos("") {
			switch a {
			case "help", "version", "list", "show", "print",
				"test", "check", "lint", "vet", "unit", "e2e":
				// 验证目标与 go test/npm test 同口径:
				// 不算写入,否则验证本身被判未覆盖。
			default:
				readOnly = false
			}
		}
		if !readOnly && !hasAnyFlag(args, "n", []string{"--dry-run", "--just-print"}) {
			col.info.Unknown = true
		}
	case "curl":
		col.curlWrites(args)
	case "wget":
		col.wgetWrites(args)
	case "aria2c":
		if v, ok := shellFlagValue(args, "o", []string{"--out"}); ok {
			col.addFile(v)
		} else if _, ok := shellFlagValue(args, "d", []string{"--dir"}); ok {
			col.info.Unknown = true
		} else if p := pos("od", "--out", "--dir"); len(p) > 0 {
			if base := urlBaseName(p[0]); base != "" {
				col.addFile(base)
			} else {
				col.info.Unknown = true
			}
		}
	case "tar":
		col.tarWrites(args)
	case "unzip":
		if !hasAnyFlag(args, "lt", nil) {
			col.info.Unknown = true
		}
	case "zip":
		if hasAnyFlag(args, "T", []string{"--test"}) {
			return
		}
		if p := pos(""); len(p) > 0 {
			col.addFile(p[0])
		}
	case "gzip", "gunzip", "bzip2", "bunzip2", "xz", "zstd":
		if !hasAnyFlag(args, "ctl", []string{"--stdout", "--test", "--list"}) {
			if p := pos("S", "--suffix"); len(p) > 0 {
				for _, a := range p {
					col.addFile(a)
				}
			} else {
				col.info.Unknown = true
			}
		}
	case "rsync", "scp":
		if prog == "rsync" && hasAnyFlag(args, "n", []string{"--dry-run"}) {
			return
		}
		if p := pos("e", "--rsh", "--exclude", "--include", "--files-from"); len(p) >= 2 {
			dest := p[len(p)-1]
			if !isRemotePath(dest) {
				col.addFile(dest)
			}
		}
	case "sort":
		if v, ok := shellFlagValue(args, "o", []string{"--output"}); ok {
			col.addFile(v)
		}
	case "uniq":
		if p := pos("fsw", "--skip-fields", "--skip-chars", "--check-chars"); len(p) >= 2 {
			col.addFile(p[1])
		}
	case "sponge":
		for _, a := range pos("") {
			col.addFile(a)
		}
	case "yq":
		if hasAnyFlag(args, "i", []string{"--inplace"}) {
			if p := pos(""); len(p) > 0 {
				col.addFile(p[len(p)-1])
			} else {
				col.info.Unknown = true
			}
		}
	case "gofmt", "rustfmt", "shfmt":
		if hasAnyFlag(args, "w", nil) {
			if p := pos(""); len(p) > 0 {
				for _, a := range p {
					col.addFile(a)
				}
			} else {
				col.info.Unknown = true
			}
		}
	case "prettier", "eslint", "black", "ruff", "clang-format":
		write := hasAnyFlag(args, "i", []string{"--write", "--fix"}) ||
			(prog == "ruff" && len(args) > 0 && args[0] == "format" &&
				!hasAnyFlag(args, "", []string{"--check", "--diff"})) ||
			(prog == "black" && !hasAnyFlag(args, "",
				[]string{"--check", "--diff"}))
		if write {
			col.info.Unknown = true
		}
	case "gcc", "g++", "clang", "clang++", "cc", "c++", "rustc",
		"pandoc", "esbuild":
		if v, ok := shellFlagValue(args, "o", []string{"--output", "--outfile"}); ok {
			col.addFile(v)
		} else if v, ok := shellFlagValue(args, "", []string{"--outdir"}); ok {
			_ = v
			col.info.Unknown = true
		}
	case "ffmpeg":
		// 输出是末个位置参数(-i 输入在前);输出到 null 设备不算。
		if p := pos("if"); len(p) > 0 {
			col.addFile(p[len(p)-1])
		}
	case "convert", "magick":
		if p := pos(""); len(p) >= 2 && p[0] != "identify" {
			col.addFile(p[len(p)-1])
		}
	case "openssl":
		for _, name := range []string{"-out", "-keyout", "-CAcreateserial"} {
			if v, ok := shellFlagValue(args, "", []string{name}); ok {
				col.addFile(v)
			}
		}
	case "iconv", "base64":
		if v, ok := shellFlagValue(args, "o", []string{"--output"}); ok {
			col.addFile(v)
		}
	case "sqlite3":
		// sqlite3 db "insert/update/delete/create/drop ..."
		joined := strings.ToLower(strings.Join(args, " "))
		for _, kw := range []string{"insert ", "update ", "delete ",
			"create ", "drop ", "alter ", "replace ", "vacuum"} {
			if strings.Contains(joined, kw) {
				if p := pos(""); len(p) > 0 {
					col.addFile(p[0])
				} else {
					col.info.Unknown = true
				}
				break
			}
		}
	case "find":
		col.findWrites(args, depth)
	case "python", "python3", "py", "node", "deno", "tsx":
		// 内联脚本(-c/-e)明确写模式才记,不猜脚本文件内容。
		joined := strings.Join(args, " ")
		if hasAnyFlag(args, "ce", []string{"--eval"}) || prog == "deno" {
			col.scriptWrites(joined)
		}
	case "set-content", "add-content", "out-file", "new-item",
		"remove-item", "clear-content":
		// PowerShell cmdlet:目标在 -Path/-LiteralPath 或首参。
		if v, ok := shellFlagValue(args, "", []string{"-Path", "-LiteralPath",
			"-FilePath"}); ok {
			col.addFile(v)
		} else if p := pos("", "-Value", "-ItemType", "-Encoding"); len(p) > 0 {
			col.addFile(p[0])
		}
	case "copy-item", "move-item", "rename-item":
		if v, ok := shellFlagValue(args, "", []string{"-Destination", "-NewName"}); ok {
			col.addFile(v)
		} else if p := pos("", "-Path", "-LiteralPath"); len(p) >= 2 {
			col.addFile(p[len(p)-1])
		}
	}
}

// findWrites 判定 find 的写入:-delete 删匹配文件记 unknown,
// -exec/-execdir 的内层命令逐段判定(find ... -exec rm {} +)。
func (col *shellWriteCollector) findWrites(args []string, depth int) {
	for i, a := range args {
		switch a {
		case "-delete":
			col.info.Unknown = true
		case "-exec", "-execdir":
			var inner []string
			for _, t := range args[i+1:] {
				if t == ";" || t == "+" {
					break
				}
				inner = append(inner, t)
			}
			if len(inner) > 0 {
				col.dispatchSegment(inner, depth)
			}
		}
	}
}

// gitWrites 判定 git 子命令是否改工作区:dry-run/check/list
// 类只读不算(clean -n、apply --check、stash list)。
func (col *shellWriteCollector) gitWrites(args []string) {
	rest := skipWrapperFlags(args, "Cc", []string{"--git-dir", "--work-tree",
		"--namespace", "--exec-path"})
	if len(rest) == 0 {
		return
	}
	sub, subArgs := rest[0], rest[1:]
	switch strings.ToLower(sub) {
	case "clean":
		if !hasAnyFlag(subArgs, "n", []string{"--dry-run"}) {
			col.info.Unknown = true
		}
	case "apply":
		if !hasAnyFlag(subArgs, "", []string{"--check", "--stat",
			"--numstat", "--summary"}) {
			col.info.Unknown = true
		}
	case "stash":
		if len(subArgs) == 0 {
			col.info.Unknown = true
			return
		}
		switch strings.ToLower(subArgs[0]) {
		case "list", "show":
		default:
			col.info.Unknown = true
		}
	case "checkout", "switch", "restore", "reset", "mv", "rm",
		"rebase", "merge", "cherry-pick", "pull", "clone", "am",
		"revert":
		col.info.Unknown = true
	}
}

// goWrites 判定 go 子命令的落盘:mod tidy/get/generate 改
// go.mod/go.sum 或生成文件(可能无实际变化,记 unknown 不逐
// 文件冒充),build -o 目标明确,fmt 原地改写。
func (col *shellWriteCollector) goWrites(args []string) {
	if len(args) == 0 {
		return
	}
	switch args[0] {
	case "mod":
		if len(args) > 1 {
			switch args[1] {
			case "tidy", "edit":
				col.info.Unknown = true
			}
		}
	case "get", "install", "generate":
		col.info.Unknown = true
	case "work":
		if len(args) > 1 {
			switch args[1] {
			case "sync", "use", "edit", "init":
				col.info.Unknown = true
			}
		}
	case "fmt":
		if !hasAnyFlag(args[1:], "n", nil) {
			col.info.Unknown = true
		}
	case "build":
		if v, ok := shellFlagValue(args[1:], "o", nil); ok {
			col.addFile(v)
		} else if p := shellPositionalArgs(args[1:], "o", nil); len(p) == 1 &&
			!strings.HasSuffix(p[0], "/...") && p[0] != "./..." {
			col.info.Unknown = true // 单包构建产出二进制
		}
	}
}

// curlWrites 判定 curl 落盘:-o/--output 目标、-O 远程名、
// -D/-c 头与 cookie 文件;无输出选项时写 stdout 不算。
func (col *shellWriteCollector) curlWrites(args []string) {
	if v, ok := shellFlagValue(args, "o", []string{"--output"}); ok && v != "-" {
		col.addFile(v)
	}
	if v, ok := shellFlagValue(args, "D", []string{"--dump-header"}); ok {
		col.addFile(v)
	}
	if v, ok := shellFlagValue(args, "c", []string{"--cookie-jar"}); ok {
		col.addFile(v)
	}
	if hasAnyFlag(args, "J", []string{"--remote-header-name"}) {
		col.info.Unknown = true
		return
	}
	if hasAnyFlag(args, "O", []string{"--remote-name", "--remote-name-all"}) {
		urls := shellPositionalArgs(args, "oDcHduXAebT",
			[]string{"--output", "--dump-header", "--cookie-jar",
				"--header", "--data", "--data-raw", "--data-binary",
				"--request", "--user", "--user-agent", "--referer",
				"--cookie", "--upload-file", "--output-dir", "--url"})
		dir, _ := shellFlagValue(args, "", []string{"--output-dir"})
		for _, u := range urls {
			if base := urlBaseName(u); base != "" {
				if dir != "" {
					base = strings.TrimSuffix(dir, "/") + "/" + base
				}
				col.addFile(base)
			} else {
				col.info.Unknown = true
			}
		}
		if len(urls) == 0 {
			col.info.Unknown = true
		}
	}
}

// wgetWrites 判定 wget 落盘:默认按远程名存文件,-O 指定目标
// (-O- 写 stdout 不算),--spider 只探活不算。
func (col *shellWriteCollector) wgetWrites(args []string) {
	if hasAnyFlag(args, "", []string{"--spider"}) {
		return
	}
	if v, ok := shellFlagValue(args, "o", []string{"--output-file"}); ok {
		col.addFile(v)
	}
	if v, ok := shellFlagValue(args, "O", []string{"--output-document"}); ok {
		if v != "-" {
			col.addFile(v)
		}
		return
	}
	urls := shellPositionalArgs(args, "OoP",
		[]string{"--output-file", "--output-document",
			"--directory-prefix", "--header", "--post-data",
			"--post-file", "--user", "--password"})
	if len(urls) == 0 {
		return
	}
	if _, ok := shellFlagValue(args, "P", []string{"--directory-prefix"}); ok {
		col.info.Unknown = true
		return
	}
	for _, u := range urls {
		if base := urlBaseName(u); base != "" {
			col.addFile(base)
		} else {
			col.info.Unknown = true
		}
	}
}

// tarWrites 判定 tar 落盘:-c 建档目标在 -f,-x 解包目标
// 识别不全记 unknown,-t 只列目录不算。
func (col *shellWriteCollector) tarWrites(args []string) {
	mode := ""
	archive := ""
	for i, a := range args {
		cluster := strings.TrimPrefix(a, "-")
		if a == "--create" {
			mode = "c"
		}
		if a == "--extract" || a == "--get" {
			mode = "x"
		}
		if a == "--list" {
			mode = "t"
		}
		if v, ok := shellFlagValue(args, "f", []string{"--file"}); ok {
			archive = v
		}
		// 旧式无横线簇:tar czf a.tgz / tar xzf a.tgz。
		if i == 0 && !strings.HasPrefix(a, "-") &&
			strings.ContainsAny(cluster, "cxt") {
			for _, ch := range cluster {
				if ch == 'c' || ch == 'x' || ch == 't' {
					mode = string(ch)
				}
			}
			if strings.Contains(cluster, "f") && i+1 < len(args) {
				archive = args[i+1]
			}
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			for _, ch := range cluster {
				if ch == 'c' || ch == 'x' || ch == 't' {
					mode = string(ch)
				}
			}
		}
	}
	switch mode {
	case "c":
		if archive != "" && archive != "-" {
			col.addFile(archive)
		} else if archive == "" {
			col.info.Unknown = true
		}
	case "x":
		col.info.Unknown = true
	}
}

// urlBaseName 取 URL 路径基名(curl -O / wget 默认落盘名);
// 无基名(根路径)返回空,调用方记 unknown。
func urlBaseName(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimSuffix(u, "/")
	if i := strings.LastIndex(u, "/"); i >= 0 {
		u = u[i+1:]
	}
	if u == "" || strings.Contains(u, ":") {
		return ""
	}
	return u
}

// isRemotePath 报告 scp/rsync 路径是不是远端(host:path 形态,
// 冒号在首个斜杠之前);远端目标不是本地改动。
func isRemotePath(p string) bool {
	i := strings.Index(p, ":")
	if i <= 0 {
		return false
	}
	if j := strings.Index(p, "/"); j >= 0 && j < i {
		return false
	}
	return !strings.Contains(p[:i], "\\") // Windows 盘符 C:\ 不是远端
}

func hasInPlaceFlag(args []string) bool {
	for _, a := range args {
		if a == "-i" || a == "--in-place" ||
			strings.HasPrefix(a, "-i.") || strings.HasPrefix(a, "-i=") ||
			(strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") &&
				strings.Contains(a, "i") && len(a) <= 4 &&
				!strings.ContainsAny(a, "ef")) {
			return true
		}
	}
	return false
}

// inPlaceFiles 取原地编辑的文件参数:跳过 flag 与第一个脚本
// 参数(-e/-f 带脚本时其后全是文件)、重定向与其目标。
func inPlaceFiles(args []string) []string {
	var files []string
	scriptSeen := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "" {
			continue // sed -i '' (macOS) 的空后缀参数
		}
		if a == "-e" || a == "-f" || a == "--expression" || a == "--file" {
			scriptSeen = true
			i++ // 跳过脚本值
			continue
		}
		if _, isRedirect := redirectTarget(a); isRedirect {
			if t, _ := redirectTarget(a); t == "" {
				i++
			}
			continue
		}
		if a == "<" || a == "<<" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		if !scriptSeen {
			scriptSeen = true // 第一个裸参数是脚本本身
			continue
		}
		files = append(files, a)
	}
	return files
}

// scriptWriteFileRe 认内联脚本写文件的字面量目标:
// open('x','w')/os.remove('x')/Path('x').write_text/
// fs.writeFileSync('x') 等,目标能确定的逐个报。
var scriptWriteFileRe = []*regexp.Regexp{
	regexp.MustCompile(`(?i)open\(\s*['"]([^'"]+)['"]\s*,\s*['"][wa]`),
	regexp.MustCompile(`(?i)(?:os\.(?:remove|unlink|rename|replace|mkdir|makedirs)|shutil\.(?:copy|move|rmtree)|fs\.(?:writeFileSync|writeFile|appendFileSync|appendFile|unlinkSync|renameSync|mkdirSync)|writeFileSync|writeFile)\(\s*['"]([^'"]+)['"]`),
	regexp.MustCompile(`(?i)Path\(\s*['"]([^'"]+)['"]\s*\)\s*\.\s*(?:write_text|write_bytes|unlink|touch|mkdir|rename|replace)\(`),
	regexp.MustCompile(`(?i)(?:File\.write|IO\.write)\(\s*['"]([^'"]+)['"]`),
}

// scriptWrites 判定内联脚本的写文件:字面量目标逐个报,
// 只有写模式认不出目标时记 unknown。
func (col *shellWriteCollector) scriptWrites(text string) {
	found := false
	for _, re := range scriptWriteFileRe {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			col.addFile(m[1])
			found = true
		}
	}
	if !found && scriptWritesFile(text) {
		col.info.Unknown = true
	}
}

// scriptWritesFile 认内联脚本的明确写文件模式。
func scriptWritesFile(text string) bool {
	lower := strings.ToLower(text)
	for _, pat := range []string{
		"write_text(", "write_bytes(", "writefile", "appendfile",
		"fs.write", "os.write(", "os.remove(", "os.unlink(",
		"os.rename(", "os.replace(", "os.makedirs(",
		"shutil.copy", "shutil.move", "shutil.rmtree",
		"createwritestream", "file.write(", "io.write(",
		".unlink(", ".touch(",
	} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	// open(path, 'w'/'a'/'wb'...) 写模式打开:模式串必须
	// 在同一次 open 调用里,别处出现的 'w' 不算。
	if regexp.MustCompile(`open\([^)]*['"][wa][bt+]*['"]`).MatchString(lower) {
		return true
	}
	return false
}

func mentionsInterpreter(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, name := range []string{"python", "node", "deno", "bun", "perl", "ruby"} {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

// redirectFiles 扫命令文本里引号外的输出重定向目标:
// > file / >>file / 2> file / &>file / >&file 都是写文件;
// 引号里的 >(grep '>' main.go)、注释里的、[[ ]] 与 (( ))
// 里的比较符、heredoc 正文里的、fd 复制(>&1)都不是。
// 目标含变量展开时返回 unknown(确认写了但认不出文件)。
func redirectFiles(cmd string) (files []string, unknown bool) {
	runes := []rune(cmd)
	var heredocs []string
	lineStart := true
	i := 0
	for i < len(runes) {
		// heredoc 正文整行跳过,定界符行结束一段。
		if lineStart && len(heredocs) > 0 {
			j := i
			for j < len(runes) && runes[j] != '\n' {
				j++
			}
			if strings.TrimSpace(string(runes[i:j])) == heredocs[0] {
				heredocs = heredocs[1:]
			}
			i = j
			if i < len(runes) {
				i++ // 换行
			}
			lineStart = true
			continue
		}
		r := runes[i]
		lineStart = r == '\n'
		switch {
		case r == '\'' || r == '"':
			// 引号内整段跳过(双引号内反斜杠转义引号)。
			i++
			for i < len(runes) && runes[i] != r {
				if r == '"' && runes[i] == '\\' {
					i++
				}
				i++
			}
			i++
		case r == '\\':
			i += 2 // 转义字符是字面量(\> 不是重定向)
		case r == '#' && (i == 0 || strings.ContainsRune(" \t\n;|&(", runes[i-1])):
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
		case r == '[' && i+1 < len(runes) && runes[i+1] == '[':
			i = skipUntil(runes, i+2, "]]")
		case r == '(' && i+1 < len(runes) && runes[i+1] == '(':
			i = skipUntil(runes, i+2, "))")
		case r == '<' && i+1 < len(runes) && runes[i+1] == '<':
			// heredoc/herestring:记定界符,正文不扫。
			j := i + 2
			if j < len(runes) && runes[j] == '<' {
				i = j + 1 // <<< herestring 无正文
				continue
			}
			if j < len(runes) && runes[j] == '-' {
				j++
			}
			for j < len(runes) && (runes[j] == ' ' || runes[j] == '\t') {
				j++
			}
			delim, next := shellWord(runes, j)
			if delim != "" {
				heredocs = append(heredocs, delim)
			}
			i = next
		case r == '>' || (r == '&' && i+1 < len(runes) && runes[i+1] == '>'):
			target, next, isWrite, isUnknown := parseRedirect(runes, i)
			if isWrite {
				if isUnknown {
					unknown = true
				} else if target != "" {
					files = append(files, target)
				}
			}
			i = next
		default:
			i++
		}
	}
	return files, unknown
}

// skipUntil 跳到定界串之后;找不到跳到结尾。
func skipUntil(runes []rune, from int, delim string) int {
	d := []rune(delim)
	for i := from; i+len(d) <= len(runes); i++ {
		match := true
		for k := range d {
			if runes[i+k] != d[k] {
				match = false
				break
			}
		}
		if match {
			return i + len(d)
		}
	}
	return len(runes)
}

// shellWord 从 pos 读一个 shell 词:引号去掉、转义还原,
// 在空白/运算符处停。返回词与下一位置。
func shellWord(runes []rune, pos int) (string, int) {
	var b strings.Builder
	i := pos
	for i < len(runes) {
		r := runes[i]
		if r == '\'' || r == '"' {
			i++
			for i < len(runes) && runes[i] != r {
				if r == '"' && runes[i] == '\\' && i+1 < len(runes) {
					i++
				}
				if i < len(runes) {
					b.WriteRune(runes[i])
					i++
				}
			}
			i++
			continue
		}
		if r == '\\' && i+1 < len(runes) {
			b.WriteRune(runes[i+1])
			i += 2
			continue
		}
		if strings.ContainsRune(" \t\r\n;|&<>(){}", r) {
			break
		}
		b.WriteRune(r)
		i++
	}
	return b.String(), i
}

// parseRedirect 解析 pos 处的输出重定向(&>、>>、>|、>&、>):
// 返回目标、下一位置、是否写文件、目标是否认不出(变量展开)。
// >&1/>&- 是 fd 复制不写文件;>( 是进程替换不写文件。
func parseRedirect(runes []rune, pos int) (target string, next int, isWrite, unknown bool) {
	i := pos
	if runes[i] == '&' {
		i++ // &> / &>>
	}
	// 此处 runes[i] 应为 '>'。
	i++
	if i < len(runes) && runes[i] == '>' {
		i++ // >>
	} else if i < len(runes) && runes[i] == '|' {
		i++ // >| 强制覆盖
	}
	if i < len(runes) && runes[i] == '(' {
		return "", i, false, false // 进程替换 >(cmd)
	}
	fdDup := false
	if i < len(runes) && runes[i] == '&' {
		fdDup = true // >&file 写文件,>&1 复制 fd
		i++
	}
	for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
		i++
	}
	word, after := shellWord(runes, i)
	if word == "" {
		return "", after, false, false
	}
	if fdDup && (isAllDigits(word) || word == "-") {
		return "", after, false, false
	}
	if strings.ContainsAny(word, "$`") {
		return "", after, true, true
	}
	return word, after, true, false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// redirectTarget 解析一个 token 是不是输出重定向:返回目标
// (可能为空,表示目标在下一个 token)与是否重定向。
// 认 >、>>、1>、2>、&>、>file、>>file、2>file;输入
// 重定向 < 与 fd 复制 >&1 不算写文件。token 化后引号已去掉,
// 引号里的 > 与真重定向同形——写入识别走 redirectFiles
// 原文扫描,本函数只服务参数位置判定与验证识别。
func redirectTarget(tok string) (string, bool) {
	t := tok
	if strings.HasPrefix(t, "&>") {
		return strings.TrimPrefix(t, "&>"), true
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	if i >= len(t) || t[i] != '>' {
		return "", false
	}
	rest := t[i+1:]
	rest = strings.TrimPrefix(rest, ">")
	if strings.HasPrefix(rest, "&") {
		return "", false // >&1 fd 复制
	}
	return rest, true
}
