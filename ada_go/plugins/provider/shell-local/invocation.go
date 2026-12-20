// 本文件是 shell-local 的「命令准备」:校验 Program/Timeout、解析目录、构造受管环境、
// 展开 shell 模式。Run/Stream/Open 三个形态共用这一条路径 —— 准备规则只写一份,
// 否则「Run 能跑、Open 拒绝」这类差异会解释不清(ADR 0024 的门禁一致性要求)。
package shelllocal

import (
	"context"
	"fmt"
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
	timeout := cmd.Timeout
	if timeout == 0 {
		timeout = seamshell.DefaultTimeout
	}
	if timeout < 0 || timeout > seamshell.MaxTimeout {
		return invocation{}, seamshell.Invalid(fmt.Sprintf("shell-local: Timeout 非法(%s)", timeout))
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
		program = canonicalProgram(s.shellProgram)
		args = append(append([]string(nil), cmd.ShellArgs...), line)
	} else {
		program, args = wrapBatch(program, args)
	}
	return invocation{program: program, args: args, dir: dir, env: env, idle: timeout}, nil
}
