// exec.go 是子进程出口的通用机制实现:直接执行一个程序,
// 返回结构化结果 JSON。它是 node:child_process 的宿主出口,
// 与网络出口同级——只做机制,不做策略:程序白名单由宿主在
// 调用点先查(见运行时的 Child 权限检查),要不要接这个出口
// 本身也是宿主的显式决定(不接 = child_process 不可用)。
//
// 结果形状与 ada_go shell 贡献者的 execJSON 同形
// {stdout,stderr,exitCode,truncated,durationMs,enforced,backend?,mode?},
// 脚本侧因此不用区分宿主。这里没有沙箱后端,enforced 恒为
// false、backend/mode 省略——如实上报,不假装有隔离。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// MaxExecOutputBytes 是单次执行跨 JSON 边界的输出上限(stdout+stderr),
// 与 shell 贡献者的上限一致;两条流各占一半。
const MaxExecOutputBytes = 256 << 10

// execResult 是 Exec 的结构化返回值(字段名与 shell 贡献者同形)。
type execResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	Truncated  bool   `json:"truncated"`
	DurationMs int64  `json:"durationMs"`
	Enforced   bool   `json:"enforced"`
	Backend    string `json:"backend,omitempty"`
	Mode       string `json:"mode,omitempty"`
}

// cappedBuffer 是带上限的输出收集器:超限部分丢弃但继续吞,
// 免得子进程写满管道阻塞;truncated 记录是否丢过。
type cappedBuffer struct {
	buf       []byte
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - len(c.buf); room > 0 {
		if len(p) > room {
			c.buf = append(c.buf, p[:room]...)
			c.truncated = true
		} else {
			c.buf = append(c.buf, p...)
		}
	} else if len(p) > 0 {
		c.truncated = true
	}
	return len(p), nil
}

// Exec 直接执行 program(不经 shell 解析),返回结构化结果 JSON。
//
//   - options 是 JSON 文本,支持 timeoutMs(零值/缺省表示不限,
//     只跟随 ctx);非法 JSON 直接报错。
//   - dir 为空用当前目录;非空必须是宿主真实路径——虚拟路径
//     (如 /workspace)由宿主适配层先翻译,这里不猜映射。
//   - 非零退出码不算 error:结构化返回,exitCode 如实带回;
//     程序不存在、无法启动、超时、ctx 取消才返回 error(中文)。
//   - 环境变量继承宿主进程;stdin 不接(子进程读到 EOF)。
func Exec(ctx context.Context, program string, args []string, dir string, options string) (string, error) {
	if strings.TrimSpace(program) == "" {
		return "", fmt.Errorf("exec: 程序不能为空")
	}
	var opts struct {
		TimeoutMs int64 `json:"timeoutMs"`
	}
	if trimmed := strings.TrimSpace(options); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal([]byte(trimmed), &opts); err != nil {
			return "", fmt.Errorf("exec 的 options 非法: %w", err)
		}
	}

	runCtx := ctx
	cancel := func() {}
	if opts.TimeoutMs > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(opts.TimeoutMs)*time.Millisecond)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, program, args...)
	cmd.Dir = dir
	// 子进程被杀后若孙进程还占着输出管道,Wait 不该无限等:
	// 给管道排空一个上限,到点强制收尾。
	cmd.WaitDelay = 2 * time.Second
	half := MaxExecOutputBytes / 2
	stdout := &cappedBuffer{limit: half}
	stderr := &cappedBuffer{limit: half}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)
	if err != nil {
		if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
			// 程序本身已退出,只是输出管道被孙进程占着没排空:
			// 按程序的退出码结构化返回,不把排空超时算成启动失败。
			return marshalExecResult(stdout, stderr, cmd.ProcessState.ExitCode(), duration)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && runCtx.Err() == nil {
			// 程序跑完了、只是退出码非零:结构化返回,不算 error。
			return marshalExecResult(stdout, stderr, exitErr.ExitCode(), duration)
		}
		if runCtx.Err() != nil {
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				return "", fmt.Errorf("exec: 执行 %q 超时(%dms),已终止", program, opts.TimeoutMs)
			}
			return "", fmt.Errorf("exec: 执行 %q 被取消: %w", program, runCtx.Err())
		}
		// 程序不存在 / 无执行权限 / dir 不存在等启动期失败。
		return "", fmt.Errorf("exec: 无法执行 %q: %w", program, err)
	}
	return marshalExecResult(stdout, stderr, 0, duration)
}

// marshalExecResult 把收集到的输出收成结果 JSON。
func marshalExecResult(stdout, stderr *cappedBuffer, exitCode int, duration time.Duration) (string, error) {
	payload, err := json.Marshal(execResult{
		Stdout:     string(stdout.buf),
		Stderr:     string(stderr.buf),
		ExitCode:   exitCode,
		Truncated:  stdout.truncated || stderr.truncated,
		DurationMs: duration.Milliseconds(),
		Enforced:   false,
	})
	if err != nil {
		return "", err
	}
	return string(payload), nil
}
