// 本文件是 shell-local 的「命令准备」:校验 Program/Timeout、解析目录、构造受管环境、
// 展开 shell 模式。Run/Stream/Open 三个形态共用这一条路径 —— 准备规则只写一份,
// 否则「Run 能跑、Open 拒绝」这类差异会解释不清(ADR 0024 的门禁一致性要求)。
package shelllocal

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// invocation 是一条已校验、可直接 Start 的命令。
//
// idle 对 Run/Stream 是总时长上限,对 Session 是空闲上限 —— 同一个字段两处语义,
// 写在这里是为了让「超时校验」只写一次。
type invocation struct {
	program string
	args    []string
	dir     string
	env     []string
	idle    time.Duration
}

// prepare 把 Command 翻译成 invocation。
func (s *Shell) prepare(ctx context.Context, cmd seamshell.Command) (invocation, error) {
	if err := ctx.Err(); err != nil {
		return invocation{}, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "执行前已取消", err)
	}
	if err := validateProgram(cmd.Program); err != nil {
		return invocation{}, err
	}
	// 超时强制:不给走宿主默认上限,给过大钳制到上限(实际
	// 值进 Result.Timeout 明示),不无限等待也不因过大报错
	// 让模型猜。负数仍非法(Open 的 NoIdleTimeout 在会话层
	// 先行处理,不进这里)。
	timeout := cmd.Timeout
	if timeout == 0 {
		timeout = seamshell.DefaultTimeout
	}
	if timeout < 0 {
		return invocation{}, seamshell.Invalid(fmt.Sprintf("shell-local: Timeout 非法(%s)", timeout))
	}
	if timeout > seamshell.MaxTimeout {
		timeout = seamshell.MaxTimeout
	}
	dir, err := s.resolveDir(ctx, cmd.Dir)
	if err != nil {
		return invocation{}, err
	}
	env, err := s.buildEnv(cmd.Env)
	if err != nil {
		return invocation{}, err
	}

	program := canonicalProgram(cmd.Program)
	args := append([]string(nil), cmd.Args...)
	if cmd.Shell {
		if !s.allowShell {
			return invocation{}, seamshell.Denied("sandbox", "shell 模式未启用(默认拒绝)")
		}
		if s.shellProgram == "" {
			return invocation{}, seamshell.Invalid("shell-local: ShellProgram 未配置")
		}
		line := strings.Join(append([]string{cmd.Program}, cmd.Args...), " ")
		// 虚拟路径翻译+cd 预检(批4):/workspace 在 shell 里
		// 不存在,cd 失败后续命令会在错目录继续跑。
		line = s.translateVirtualPaths(ctx, line)
		if err := checkCdTargets(line, dir); err != nil {
			return invocation{}, err
		}
		program = canonicalProgram(s.shellProgram)
		args = append(append([]string(nil), cmd.ShellArgs...), line)
	} else {
		program, args = wrapBatch(program, args)
	}
	args = withPowerShellUTF8(program, args)
	return invocation{program: program, args: args, dir: dir, env: env, idle: timeout}, nil
}

// powerShellUTF8Prelude 让 Windows PowerShell 在运行用户脚本前把「读取原生命令
// 输出」与「写管道输出」都固定为 UTF-8。中文 Windows 上 GUI 启动的 PowerShell
// 没有控制台，[Console]::OutputEncoding 默认是 ANSI(936)；git 等现代工具输出
// 的 UTF-8 会被当成 GBK 解码成另一串合法 UTF-8 的 mojibake，
// shell-local 的非法 UTF-8 兜底转码看不出它已坏。这里在命令前显式设定编码，
// 且 catch 掉个别宿主无法设置控制台编码的情况，不阻断用户命令。
const powerShellUTF8Prelude = "try { [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false) } catch {}; $OutputEncoding = [System.Text.UTF8Encoding]::new($false); "

func isPowerShellProgram(program string) bool {
	switch strings.ToLower(filepath.Base(program)) {
	case "powershell", "powershell.exe", "pwsh", "pwsh.exe":
		return true
	}
	return false
}

// withPowerShellUTF8 只在 Windows 的 PowerShell `-Command` 脚本前注入 UTF-8
// 引导：其它 shell（sh/cmd）不受影响，也不碰 `-File/-EncodedCommand` 形态。
func withPowerShellUTF8(program string, args []string) []string {
	if runtime.GOOS != "windows" || !isPowerShellProgram(program) {
		return args
	}
	for i := 0; i+1 < len(args); i++ {
		if strings.EqualFold(args[i], "-Command") || strings.EqualFold(args[i], "-c") {
			if strings.HasPrefix(args[i+1], powerShellUTF8Prelude) {
				return args
			}
			out := append([]string(nil), args...)
			out[i+1] = powerShellUTF8Prelude + out[i+1]
			return out
		}
	}
	return args
}
