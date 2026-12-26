package shellguard

// 批 R investigate 档案只读 shell:子代理档案是 preset 数据,工具
// 范围只能决定「能不能调 run_shell」,决定不了「命令能不能写」。
// 约束落在本 policy 的 tools Guard:按 CallInfo.Origin
// (subagent:<档案名>,tool_exec 内层同口径继承)识别只读档案,
// 对 run_shell/background_run 的 command 做只读白名单判定——
// 每段管道/分隔命令的程序必须在白名单,重定向/命令替换/写参数
// 一律拒绝。拒绝回可操作提示(换只读形态),不是终止。
//
// 为什么不把依赖源码纳入 search_code 索引:module cache 是机器级
// 共享目录,纳入索引等于把全部依赖源码塞进每个项目索引(体积、
// 失效、跨项目串扰),且索引只覆盖会话工作区是既有边界;只读
// shell 能直接 go env GOMODCACHE + grep/cat 查框架源码,更准。
// 白名单是策略不是沙箱:它挡误写与顺手写,不防蓄意绕过(白名单
// 程序自身的插件/配置加载面仍在),与 sandbox-none 的既有边界
// 一致,明示不冒充 OS 级隔离。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// defaultReadonlyAgents 是默认只读档案:preset 未配 readonlyAgents
// 时生效;显式空数组关闭。investigate 档案在发布 preset 里带
// run_shell,约束必须默认在,不能靠 preset 记得配。
var defaultReadonlyAgents = []string{"investigate"}

// readonlyPrograms 是只读命令白名单(程序名小写,去 .exe 后缀)。
// 只收「读文件/列目录/搜文本/看版本与环境」的程序;go/git 这类
// 读写双面的程序另按子命令白名单收窄(readonlySubcommands)。
var readonlyPrograms = map[string]bool{
	// POSIX 读/列/搜。
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true,
	"grep": true, "rg": true, "find": true, "file": true, "stat": true,
	"du": true, "tree": true, "pwd": true, "echo": true, "which": true,
	"printenv": true, "sort": true, "uniq": true, "cut": true,
	// Windows cmd 只读命令。
	"dir": true, "type": true, "findstr": true, "where": true,
	// PowerShell 只读 cmdlet(模型在 Windows 按 PowerShell 写命令)。
	"get-content": true, "get-childitem": true, "select-string": true,
	"get-item": true, "test-path": true, "resolve-path": true,
	"get-location": true, "get-command": true, "measure-object": true,
	"select-object": true, "format-table": true, "format-list": true,
	"out-string": true, "write-output": true, "gc": true, "gci": true,
	// 切目录本身不写文件;后续段仍逐段判定,放行方便进 module cache 查。
	"cd": true, "set-location": true, "pushd": true, "popd": true,
}

// readonlySubcommands 是双面程序的子命令白名单:只放读子命令。
// go env/list/doc 能定位 module cache 并读包文档;git 只读历史。
var readonlySubcommands = map[string]map[string]bool{
	"go":  {"env": true, "list": true, "doc": true, "version": true},
	"git": {"log": true, "show": true, "diff": true, "status": true, "blame": true, "ls-files": true, "rev-parse": true, "describe": true},
}

// readonlyDenyTokens 是白名单程序也不能带的写参数/危险开关:
// find -delete/-exec、rg --pre(执行外部程序)、输出重定向类参数。
var readonlyDenyTokens = []string{
	"-delete", "-exec", "-execdir", "--pre", "--output", "-o",
	"--write", "-w", "--in-place", "-i",
}

// readonlyGuard 构造 tools Guard:只读档案的 shell 调用过白名单。
func readonlyGuard(agents []string) tools.Guard {
	readonly := make(map[string]bool, len(agents))
	for _, a := range agents {
		if a = strings.TrimSpace(a); a != "" {
			readonly["subagent:"+a] = true
		}
	}
	return func(_ context.Context, call tools.CallInfo) error {
		if !readonly[call.Origin] {
			return nil
		}
		if call.Name != "run_shell" && call.Name != "background_run" {
			return nil
		}
		var args struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(call.Args, &args) != nil || strings.TrimSpace(args.Command) == "" {
			return fmt.Errorf("【只读 shell】%s 档案的 shell 只许只读命令,但这次没解析出 command;请用只读形态重发(如 go env GOMODCACHE、grep -rn 模式 路径、Get-Content 文件)。", strings.TrimPrefix(call.Origin, "subagent:"))
		}
		if reason := checkReadonlyCommand(args.Command); reason != "" {
			return fmt.Errorf("【只读 shell】%s 档案只许只读命令,这次被拒绝:%s。换只读形态:ls/cat/head/grep/rg/find、go env/list/doc、git log/show/diff、Get-Content/Select-String/Get-ChildItem;不要重定向写文件、不要构建/安装/改文件,需要改动回报父代理做。", strings.TrimPrefix(call.Origin, "subagent:"), reason)
		}
		return nil
	}
}

// checkReadonlyCommand 判定一条 shell 命令是否只读;返回拒绝原因,
// 空表示放行。按管道/分隔符切段,每段程序都要在白名单。
func checkReadonlyCommand(command string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "命令为空"
	}
	// 命令替换与子 shell 能把任意程序藏进白名单段里,一律拒绝。
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "`") {
		return "含命令替换 $(...)/反引号"
	}
	// 重定向写文件拒绝;2>&1(合并 stderr)与 >/dev/null、> $null
	// 是丢弃输出,不写文件,放行。先剥掉放行形态再查残留 >。
	scrubbed := cmd
	for _, ok := range []string{"2>&1", "1>&2", ">/dev/null", "> /dev/null", "2>/dev/null", "2> /dev/null", ">$null", "> $null", "2>$null", "2> $null"} {
		scrubbed = strings.ReplaceAll(scrubbed, ok, " ")
	}
	if strings.Contains(scrubbed, ">") {
		return "含重定向 > 写文件"
	}
	if strings.Contains(scrubbed, "<(") {
		return "含进程替换 <(...)"
	}
	for _, segment := range splitShellSegments(cmd) {
		if reason := checkReadonlySegment(segment); reason != "" {
			return reason
		}
	}
	return ""
}

// splitShellSegments 按管道与分隔符切段,引号内的分隔符不切。
func splitShellSegments(cmd string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			cur.WriteRune(r)
		case '|', ';', '\n':
			// || 与 | 同样是段分隔;单个 & 后台执行同样切段判定。
			out = append(out, cur.String())
			cur.Reset()
		case '&':
			// 2>&1 的 & 是重定向合并不是分隔符,不切段。
			if strings.HasSuffix(strings.TrimSpace(cur.String()), ">") {
				cur.WriteRune(r)
				continue
			}
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	out = append(out, cur.String())
	return out
}

// checkReadonlySegment 判定一段命令:首个词是程序名(可带路径),
// 必须在白名单;双面程序查子命令;写参数拒绝。
func checkReadonlySegment(segment string) string {
	fields := shellFields(segment)
	if len(fields) == 0 {
		return ""
	}
	// 环境变量赋值前缀(FOO=bar cmd)能改程序行为,拒绝。
	if strings.Contains(fields[0], "=") && !strings.ContainsAny(fields[0], "/\\") {
		return "含环境变量赋值前缀 " + fields[0]
	}
	program := strings.ToLower(fields[0])
	program = strings.TrimSuffix(program, ".exe")
	if i := strings.LastIndexAny(program, "/\\"); i >= 0 {
		program = program[i+1:]
	}
	if subs, dual := readonlySubcommands[program]; dual {
		sub := ""
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "-") {
				sub = strings.ToLower(f)
				break
			}
		}
		if !subs[sub] {
			return fmt.Sprintf("%s 子命令 %q 不在只读白名单", program, sub)
		}
	} else if !readonlyPrograms[program] {
		return fmt.Sprintf("程序 %q 不在只读白名单", fields[0])
	}
	for _, f := range fields[1:] {
		lf := strings.ToLower(f)
		for _, deny := range readonlyDenyTokens {
			if lf == deny || strings.HasPrefix(lf, deny+"=") {
				// -i/-o/-w 对 grep/rg 是忽略大小写/只输出匹配/整词,
				// 都是读;-w 真正危险的是 go env -w 写配置。按程序收窄。
				if (deny == "-i" || deny == "-o" || deny == "-w") &&
					(program == "grep" || program == "rg" || program == "findstr") {
					continue
				}
				return fmt.Sprintf("参数 %q 是写/执行开关", f)
			}
		}
	}
	return ""
}

// shellFields 按空白切词,引号内空白不切,引号本身剥掉。
func shellFields(segment string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range segment {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}
