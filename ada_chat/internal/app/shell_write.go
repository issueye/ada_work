package app

// shell 写入识别(赵云评审 10):改动统计此前只认写入类工具,
// shell 里 sed -i / 重定向 / cp 等真改了文件,汇报仍报
// 「未改文件」。这里按命令结构识别 shell 写入:目标文件能
// 确定的进改动段逐个列,确定不了的(脚本写文件、原地编辑
// 通配等)记 unknown,定性明示「经 shell 改动（未逐文件
// 统计）」,不冒充只读。识别宁可漏不可误报:只读命令
// (cat/grep/ls/echo 无重定向、验证命令)不算写入。

import (
	"strings"
)

// shellWriteInfo 是一次 shell 调用的写入识别结果。
type shellWriteInfo struct {
	Files   []string
	Unknown bool // 确认写了文件但目标识别不全
}

// isShellTool 报告工具是不是内置 shell(与验证识别同口径:
// 声明了 tag 的工具以声明为准,不按 shell 猜)。
func isShellTool(c *ToolCall) bool {
	if c == nil || len(c.Tags) > 0 {
		return false
	}
	switch strings.ToLower(c.Name) {
	case "run_shell", "shell", "exec":
		return true
	}
	return false
}

// shellWritesOf 识别一次已完成 shell 调用的文件写入。
func shellWritesOf(c *ToolCall) shellWriteInfo {
	var info shellWriteInfo
	if !isShellTool(c) || c.State != ToolDone {
		return info
	}
	cmd := shellCommandText(c)
	if strings.TrimSpace(cmd) == "" {
		return info
	}
	seen := map[string]bool{}
	addFile := func(f string) {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		if f == "" || f == "/dev/null" || strings.HasPrefix(f, "/dev/") ||
			strings.ContainsAny(f, "*?") {
			if strings.ContainsAny(f, "*?") {
				info.Unknown = true
			}
			return
		}
		if !seen[f] {
			seen[f] = true
			info.Files = append(info.Files, f)
		}
	}
	segments, _ := splitShellSegments(cmd)
	for _, seg := range segments {
		// 重定向:> file / >>file / 2> file / &>file 都是写
		// 文件;>&1、2>&1 这类 fd 复制不是。token 化后
		// 重定向符可能独立成 token 或黏在目标前。
		for i, tok := range seg {
			target, isRedirect := redirectTarget(tok)
			if !isRedirect {
				continue
			}
			if target == "" && i+1 < len(seg) {
				target = seg[i+1]
			}
			if strings.HasPrefix(target, "&") {
				continue
			}
			addFile(target)
		}
		tokens := seg
		for len(tokens) > 0 && isEnvAssignment(tokens[0]) {
			tokens = tokens[1:]
		}
		if len(tokens) == 0 {
			continue
		}
		prog := shellProgramName(tokens[0])
		args := nonFlagArgs(tokens[1:])
		switch prog {
		case "tee":
			for _, a := range args {
				addFile(a)
			}
		case "cp", "mv", "install", "ln":
			// -t/--target-directory 的值是目标目录;否则目标
			// 是最后一个参数。源不算改动。
			if dest := targetDirArg(tokens[1:]); dest != "" {
				addFile(dest)
			} else if len(args) >= 2 {
				addFile(args[len(args)-1])
			} else if len(args) == 1 {
				info.Unknown = true
			}
		case "rm", "rmdir", "touch", "mkdir", "truncate":
			for _, a := range args {
				addFile(a)
			}
		case "sed", "perl", "ruby":
			// 原地编辑:-i / -i.bak / --in-place;文件参数是
			// 脚本之后的参数,识别不全时记 unknown。
			if hasInPlaceFlag(tokens[1:]) {
				files := inPlaceFiles(tokens[1:])
				if len(files) == 0 {
					info.Unknown = true
				}
				for _, f := range files {
					addFile(f)
				}
			}
		case "dd":
			for _, a := range tokens[1:] {
				if strings.HasPrefix(a, "of=") {
					addFile(strings.TrimPrefix(a, "of="))
				}
			}
		case "patch":
			info.Unknown = true
		case "git":
			if len(args) > 0 {
				switch strings.ToLower(args[0]) {
				case "apply", "checkout", "restore", "reset", "clean",
					"mv", "rm", "stash", "rebase", "merge", "cherry-pick",
					"pull", "clone":
					info.Unknown = true
				}
			}
		case "gofmt", "prettier", "eslint", "black", "ruff", "clang-format":
			for _, a := range tokens[1:] {
				if a == "-w" || a == "--write" || a == "-i" ||
					a == "--fix" || strings.HasPrefix(a, "--write=") {
					info.Unknown = true
				}
			}
		case "python", "python3", "py", "node", "deno", "bun":
			// 内联脚本写文件:open(...,'w')/write_text/
			// writeFileSync 等明确写模式才记,不猜脚本内容。
			joined := strings.Join(tokens, " ")
			if scriptWritesFile(joined) {
				info.Unknown = true
			}
		}
	}
	// heredoc 内联脚本的写模式在分段 token 里可能被拆散,
	// 对全文再查一次明确写模式(python3 - <<'PY' ...)。
	if scriptWritesFile(cmd) && mentionsInterpreter(cmd) {
		info.Unknown = true
	}
	return info
}

// redirectTarget 解析一个 token 是不是输出重定向:返回目标
// (可能为空,表示目标在下一个 token)与是否重定向。
// 认 >、>>、1>、2>、&>、>file、>>file、2>file;输入
// 重定向 < 与 fd 复制 >&1 不算写文件。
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

// nonFlagArgs 取非 flag 参数(跳过 --flag=value 与独立 flag;
// flag 的值可能被误当参数,调用方只取末参/全量时保守)。
func nonFlagArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		if _, isRedirect := redirectTarget(a); isRedirect {
			continue
		}
		out = append(out, a)
	}
	return out
}

// targetDirArg 取 -t dir / --target-directory=dir 的目录值。
func targetDirArg(args []string) string {
	for i, a := range args {
		if (a == "-t" || a == "--target-directory") && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "--target-directory=") {
			return strings.TrimPrefix(a, "--target-directory=")
		}
	}
	return ""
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
// 参数(-e/-f 带脚本时其后全是文件)。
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
		if strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		if _, isRedirect := redirectTarget(a); isRedirect {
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

// scriptWritesFile 认内联脚本的明确写文件模式。
func scriptWritesFile(text string) bool {
	lower := strings.ToLower(text)
	for _, pat := range []string{
		"write_text(", "write_bytes(", "writefile", "writefilesync",
		"fs.write", "os.write(", "shutil.copy", "shutil.move",
		"createwritestream",
	} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	// open(path, 'w'/'a'/'wb'...) 写模式打开。
	if strings.Contains(lower, "open(") &&
		(strings.Contains(lower, "'w'") || strings.Contains(lower, `"w"`) ||
			strings.Contains(lower, "'a'") || strings.Contains(lower, `"a"`) ||
			strings.Contains(lower, "'wb'") || strings.Contains(lower, `"wb"`) ||
			strings.Contains(lower, "'ab'") || strings.Contains(lower, `"ab"`)) {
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
