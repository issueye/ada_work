// Package hostmod 是 ada:shell 与 ada:jobs 的贡献者:shim 与方法实现
// 随 seam/shell 一起维护,bridge 不再认识 shell/jobs 命名空间。住 seam
// 的子包而不是 seam 本身,是为了守住「seam 包只放类型/错误/事件名」
// (AGENTS §5.1)与行数预算;实现只经 seam 的 Chain 调用,策略装饰器
// (guard/sandbox/approval/workspace/caps)照常生效。
//
// 状态归属:交互式会话表与后台 job 表都按消费 TS 插件实例持有
// (pluginhost.Instance),插件卸载时 Dispose 终止子进程/取消 job;
// pool 多槽位共享同一实例,与迁移前 bridge 每插件一份管理器一致。
// ada:jobs 没有独立 seam:它的执行链就是 shell Chain,因此与
// ada:shell 同包贡献,只是命名空间分开。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() {
	hostmod.MustRegister(ShellModule())
	hostmod.MustRegister(JobsModule())
}

// chain 在调用时取 shell 服务链:注册是静态的,服务装配是动态的。
func chain(info pluginhost.CallInfo) *shell.Chain {
	ch, _ := hostmod.Service[*shell.Chain](info, "shell")
	return ch
}

// ShellModule 返回 ada:shell 的宿主模块贡献。模块始终可导入:
// 没有 shell 服务时调用返回明确错误,与迁移前一致。
func ShellModule() pluginhost.HostModule {
	return hostmod.Stateful("shell", shellShimJS,
		func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return &shellInstance{sessions: newShellSessionManager()}, nil
		})
}

// shellShimJS:run/exec 与 open 的会话操作都返回 Promise
// (经 dispatchAsync,不按住 worker)。等待子进程不是烧 CPU:
// 同步 dispatch 会按住事件循环,CPU 预算探针跑不到,长命令会被
// 误计忙碌而杀掉(批 O1)。platform 是纯读取,保持同步。
const shellShimJS = `const host = globalThis.__adaHost;
export function run(program, args, dir) {
  return host.dispatchAsync("shell", "run", JSON.stringify({
    program: String(program), args: Array.isArray(args) ? args.map(String) : [],
    dir: dir ? String(dir) : "",
  })).then(function (raw) { return JSON.parse(raw).value; });
}
export function exec(program, args, dir, options) {
  return host.dispatchAsync("shell", "exec", JSON.stringify({
    program: String(program), args: Array.isArray(args) ? args.map(String) : [],
    dir: dir ? String(dir) : "", options: options || {},
  })).then(function (raw) { return JSON.parse(raw); });
}
export function platform() { return globalThis.__adaOS; }
export function open(program, args, options) {
  var opts = options || {};
  var env = {};
  if (opts.env && typeof opts.env === "object") {
    for (var k in opts.env) {
      if (Object.prototype.hasOwnProperty.call(opts.env, k)) env[k] = String(opts.env[k]);
    }
  }
  var spec = {
    program: String(program === undefined || program === null ? "" : program),
    args: Array.isArray(args) ? args.map(String) : [],
    dir: opts.dir ? String(opts.dir) : "",
    env: env,
    timeoutMs: Number(opts.timeoutMs) || 0,
    noIdleTimeout: !!opts.noIdleTimeout,
  };
  return host.dispatchAsync("shell", "open", JSON.stringify(spec)).then(function (raw) {
    var id = JSON.parse(raw).id;
    return {
      id: id,
      write: function (data) {
        return host.dispatchAsync("shell", "write", JSON.stringify({ id: id, data: String(data === undefined || data === null ? "" : data) })).then(function (out) {
          return JSON.parse(out).written;
        });
      },
      read: function (options) {
        var ro = options || {};
        return host.dispatchAsync("shell", "read", JSON.stringify({
          id: id, maxBytes: Number(ro.maxBytes) || 0, timeoutMs: Number(ro.timeoutMs) || 0,
        })).then(function (out) {
          var r = JSON.parse(out);
          return { data: Buffer.from(r.data || "", "base64"), eof: !!r.eof };
        });
      },
      stderr: function () {
        return host.dispatchAsync("shell", "stderr", JSON.stringify({ id: id })).then(function (out) {
          return JSON.parse(out).text || "";
        });
      },
      kill: function () { return host.dispatchAsync("shell", "kill", JSON.stringify({ id: id })).then(function () {}); },
      close: function () { return host.dispatchAsync("shell", "close", JSON.stringify({ id: id })).then(function () {}); },
      wait: function (options) {
        var wo = options || {};
        return host.dispatchAsync("shell", "wait", JSON.stringify({ id: id, timeoutMs: Number(wo.timeoutMs) || 0 })).then(function (out) {
          return JSON.parse(out);
        });
      },
    };
  });
}
`

// shellInstance 是一个消费插件的 ada:shell 实例:持有交互会话表。
type shellInstance struct {
	sessions *shellSessionManager
}

func (in *shellInstance) Call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "run":
		var req struct {
			Program string   `json:"program"`
			Args    []string `json:"args"`
			Dir     string   `json:"dir"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("shell.run 的参数不是合法 JSON: %w", err)
		}
		text, err := runText(ctx, chain(info), req.Program, req.Args, req.Dir)
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Value string `json:"value"`
		}{Value: text})
	case "exec":
		var req struct {
			Program string          `json:"program"`
			Args    []string        `json:"args"`
			Dir     string          `json:"dir"`
			Options json.RawMessage `json:"options"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("shell.exec 的参数不是合法 JSON: %w", err)
		}
		out, err := execJSON(ctx, chain(info), req.Program, req.Args, req.Dir, req.Options)
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	case "open", "write", "read", "stderr", "kill", "close", "wait":
		out, err := in.sessions.handle(ctx, chain(info), method, string(payload))
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	default:
		return nil, fmt.Errorf("ada:shell 没有方法 %q", method)
	}
}

// Dispose 终止本消费插件的全部交互子进程(插件卸载时调用)。
func (in *shellInstance) Dispose(context.Context) error {
	in.sessions.closeAll()
	return nil
}

// outputTail 取输出尾段(超时/取消结果给模型看最后发生了什么)。
func outputTail(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = "…" + s[len(s)-max:]
	}
	return s
}

// runText 是 ada:shell.run 的旧契约:stdout+stderr 合并成文本,
// 非零退出抛错。固定 30s 超时上限,超时错误带已运行与输出尾段,
// 不只剩 context canceled。
func runText(ctx context.Context, ch *shell.Chain, program string, args []string, dir string) (string, error) {
	if ch == nil {
		return "", fmt.Errorf("shell 服务不可用")
	}
	sh, err := ch.Get()
	if err != nil {
		return "", err
	}
	res, err := sh.Run(ctx, shell.Command{Program: program, Args: args, Dir: shell.Path(dir), Timeout: 30 * time.Second})
	if err != nil {
		if seamerr.Is(err, shell.CodeTimeout) || seamerr.Is(err, seamerr.ErrCanceled) {
			return "", fmt.Errorf("%s;命令 %s;最后输出尾段: %s",
				err.Error(), program, outputTail(append(res.Stdout, res.Stderr...), 2000))
		}
		return "", err
	}
	text := strings.TrimSpace(string(res.Stdout))
	if stderr := strings.TrimSpace(string(res.Stderr)); stderr != "" {
		if text != "" {
			text += "\n"
		}
		text += stderr
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("命令退出码 %d: %s", res.ExitCode, text)
	}
	return text, nil
}

// maxShellExecBytes 是单次 shell.exec 跨 JSON 边界的输出上限(stdout+stderr)。
const maxShellExecBytes = 256 << 10

// shellExecResult 是 ada:shell.exec 的结构化返回值。
//
// 字段名与 shell-helper 的 Details 保持接近;Mode/Backend 为空时表示
// 当前 shell 实现没有从 sandbox 回填 Facts(已知边界)。
type shellExecResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	Truncated  bool   `json:"truncated"`
	DurationMs int64  `json:"durationMs"`
	// TimeoutMs 是实际生效超时上限(默认/钳制后明示);
	// TimeoutClamped/TimeoutDefaulted 标记宿主替调用方定的值。
	TimeoutMs        int64  `json:"timeoutMs"`
	TimeoutClamped   bool   `json:"timeoutClamped,omitempty"`
	TimeoutDefaulted bool   `json:"timeoutDefaulted,omitempty"`
	TimedOut         bool   `json:"timedOut,omitempty"`
	Canceled         bool   `json:"canceled,omitempty"`
	Error            string `json:"error,omitempty"`
	Enforced         bool   `json:"enforced"`
	Backend          string `json:"backend,omitempty"`
	Mode             string `json:"mode,omitempty"`
}

// execJSON 是 ada:shell.exec:结构化结果 JSON。node:child_process
// 经 bridge 的 Host.Exec 机制回调也落到这里,同一条策略链。
func execJSON(ctx context.Context, ch *shell.Chain, program string, args []string, dir string, options json.RawMessage) (string, error) {
	if ch == nil {
		return "", fmt.Errorf("shell 服务不可用")
	}
	var opts struct {
		TimeoutMs int64 `json:"timeoutMs"`
	}
	if len(options) > 0 && string(options) != "null" {
		if err := json.Unmarshal(options, &opts); err != nil {
			return "", fmt.Errorf("shell.exec 的 options 非法: %w", err)
		}
	}
	sh, err := ch.Get()
	if err != nil {
		return "", err
	}
	// 超时强制:不给走宿主默认上限,给过大钳制到上限,实际
	// 值随结果明示;绝不无限等待。
	timeout := time.Duration(opts.TimeoutMs) * time.Millisecond
	clamped, defaulted := false, false
	if timeout <= 0 {
		timeout, defaulted = shell.DefaultTimeout, true
	}
	if timeout > shell.MaxTimeout {
		timeout, clamped = shell.MaxTimeout, true
	}
	res, err := sh.Run(ctx, shell.Command{
		Program: program, Args: args, Dir: shell.Path(dir),
		Timeout: timeout,
	})
	timedOut := seamerr.Is(err, shell.CodeTimeout)
	canceled := seamerr.Is(err, seamerr.ErrCanceled)
	if err != nil && !timedOut && !canceled {
		return "", err
	}
	// 超时/取消不丢结果:已运行、输出尾段、实际超时上限随
	// 结构化结果返回,模型据此换路而不是只看到 context canceled。
	// 跨 JSON 边界前再收一刀:shell-local 可能返回 4 MiB,
	// 但 AGENTS §5.6 不允许把大对象塞进 JSON。超时/取消时
	// 保留尾段(最后输出),正常完成保留头部。
	stdout, stderr := res.Stdout, res.Stderr
	truncated := res.Truncated
	half := maxShellExecBytes / 2
	if len(stdout) > half {
		if timedOut || canceled {
			stdout = stdout[len(stdout)-half:]
		} else {
			stdout = stdout[:half]
		}
		truncated = true
	}
	if len(stderr) > half {
		if timedOut || canceled {
			stderr = stderr[len(stderr)-half:]
		} else {
			stderr = stderr[:half]
		}
		truncated = true
	}
	actual := res.Timeout
	if actual <= 0 {
		actual = timeout
	}
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	payload, err := json.Marshal(shellExecResult{
		Stdout: string(stdout), Stderr: string(stderr),
		ExitCode: res.ExitCode, Truncated: truncated,
		DurationMs:       res.Duration.Milliseconds(),
		TimeoutMs:        actual.Milliseconds(),
		TimeoutClamped:   clamped,
		TimeoutDefaulted: defaulted,
		TimedOut:         timedOut || res.TimedOut,
		Canceled:         canceled,
		Error:            errText,
		Enforced:         res.Facts.Enforced, Backend: res.Facts.Backend, Mode: string(res.Facts.Mode),
	})
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

// JobsModule 返回 ada:jobs 的宿主模块贡献。shell 服务缺席时模块
// 不进模块表(静态 import 失败),与迁移前一致。
func JobsModule() pluginhost.HostModule {
	return hostmod.Stateful("jobs", `const host = globalThis.__adaHost;
export function run(spec) { return JSON.parse(host.dispatch("jobs", "run", JSON.stringify(spec === undefined ? {} : spec))); }
export function get(id) { return JSON.parse(host.dispatch("jobs", "get", JSON.stringify({ id: String(id) }))); }
export function list(includeDone) { return JSON.parse(host.dispatch("jobs", "list", JSON.stringify({ includeDone: includeDone === true }))); }
export function wait(id, timeoutMs) { return host.dispatchAsync("jobs", "wait", JSON.stringify({ id: String(id), timeoutMs: Number(timeoutMs) || 0 })).then(function (raw) { return JSON.parse(raw); }); }
export function cancel(id) { return JSON.parse(host.dispatch("jobs", "cancel", JSON.stringify({ id: String(id) }))); }
export function takeCompleted() { return JSON.parse(host.dispatch("jobs", "takeCompleted", "{}")); }
`,
		func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return &jobsInstance{jobs: newJobManager()}, nil
		},
		hostmod.RequireService[*shell.Chain]("shell"))
}

// jobsInstance 是一个消费插件的 ada:jobs 实例:持有后台 job 表,
// 按会话隔离;卸载时取消在跑的任务。
type jobsInstance struct {
	jobs *jobManager
}

func (in *jobsInstance) Call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "run":
		out, err := in.jobs.run(ctx, chain(info), string(payload), info.SessionID)
		return []byte(out), err
	case "get", "cancel":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("jobs.%s 的参数不是合法 JSON: %w", method, err)
		}
		var out string
		var err error
		if method == "get" {
			out, err = in.jobs.get(req.ID, info.SessionID)
		} else {
			out, err = in.jobs.cancel(req.ID, info.SessionID)
		}
		return []byte(out), err
	case "list":
		var req struct {
			IncludeDone bool `json:"includeDone"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("jobs.list 的参数不是合法 JSON: %w", err)
		}
		out, err := in.jobs.list(req.IncludeDone, info.SessionID)
		return []byte(out), err
	case "wait":
		var req struct {
			ID        string `json:"id"`
			TimeoutMs int64  `json:"timeoutMs"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("jobs.wait 的参数不是合法 JSON: %w", err)
		}
		out, err := in.jobs.wait(ctx, req.ID, info.SessionID, req.TimeoutMs)
		return []byte(out), err
	case "takeCompleted":
		out, err := in.jobs.takeCompleted(info.SessionID)
		return []byte(out), err
	default:
		return nil, fmt.Errorf("ada:jobs 没有方法 %q", method)
	}
}

// Dispose 取消本消费插件全部在跑的后台任务(插件卸载时调用)。
func (in *jobsInstance) Dispose(context.Context) error {
	in.jobs.close()
	return nil
}
