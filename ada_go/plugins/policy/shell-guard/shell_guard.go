// Package shellguard 是 shell 的策略装饰器:先问 sandbox,再做白名单与 shell 门。
//
// 判定拆成三层:沙箱(操作是否允许)→ shell 门(是否显式授权 shell 模式)→
// 只读白名单(读操作允许哪些程序)。这样可以复用 sandbox 后端,而不是各写一套模式。
package shellguard

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"strings"

	"github.com/issueye/ada_go_v2/platform/caps"
	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "shell-guard"

// Priority 是装饰器优先级(高者在外层)。
const Priority = 100

// defaultDenyEnv 是命令级环境变量的默认拒绝表。
//
// 命令级 env 允许调用方按需注入(PATH/TOKEN 等配置要能传下去),但**加载器/
// 解释器/启动钩子**类变量等于第二条执行通道:注入 LD_PRELOAD、GIT_SSH_COMMAND
// 或 BASH_ENV 就能让一个白名单程序执行任意代码。默认拒绝这些名字;
// preset 可用 denyEnv 追加,显式空数组表示关闭这份默认表(需要 ADR/自担风险)。
var defaultDenyEnv = []string{
	"PATH", "PATHEXT", "COMSPEC",
	"LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT",
	"DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH", "DYLD_FRAMEWORK_PATH",
	"NODE_OPTIONS", "NODE_PATH",
	"PYTHONPATH", "PYTHONSTARTUP", "PYTHONHOME",
	"PERL5OPT", "PERL5LIB", "RUBYOPT", "RUBYLIB",
	"BASH_ENV", "ENV", "PROMPT_COMMAND", "PS4", "SHELLOPTS", "IFS",
	"BASH_FUNC_*", "GIT_CONFIG_*", "GIT_SSH_COMMAND", "GIT_ASKPASS",
	"SSH_ASKPASS", "GIT_EXTERNAL_DIFF",
}

// New 构造装饰器。approval 为 nil 表示没有审批服务:shell 门/白名单拒绝一律不放行。
func New(inner seamshell.Shell, registry *seamsandbox.Registry, backend string, allow []string, allowShell bool, approvalRegistry *seamapproval.Registry, approvalBackend string, emit func(context.Context, string, any)) seamshell.Shell {
	return NewWithPolicy(inner, registry, backend, allow, allowShell, approvalRegistry, approvalBackend, emit, nil, nil)
}

// NewWithCaps 额外注入 caps.Broker:非 nil 时每条命令要求 principal + exec 能力。
func NewWithCaps(inner seamshell.Shell, registry *seamsandbox.Registry, backend string, allow []string, allowShell bool, approvalRegistry *seamapproval.Registry, approvalBackend string, emit func(context.Context, string, any), broker *caps.Broker) seamshell.Shell {
	return NewWithPolicy(inner, registry, backend, allow, allowShell, approvalRegistry, approvalBackend, emit, broker, nil)
}

// NewWithPolicy 在 NewWithCaps 之上增加命令级 env 拒绝表。
//
// denyEnv 为 nil 时用 defaultDenyEnv;显式空数组表示不启用默认表。
func NewWithPolicy(inner seamshell.Shell, registry *seamsandbox.Registry, backend string, allow []string, allowShell bool, approvalRegistry *seamapproval.Registry, approvalBackend string, emit func(context.Context, string, any), broker *caps.Broker, denyEnv []string) seamshell.Shell {
	allowed := make(map[string]bool, len(allow))
	for _, p := range allow {
		allowed[p] = true
	}
	deny := denyEnv
	if deny == nil {
		deny = defaultDenyEnv
	}
	return &guard{
		inner: inner, registry: registry, backend: backend,
		allow: allowed, allowShell: allowShell,
		approval: approvalRegistry, approvalBackend: approvalBackend, emit: emit,
		broker: broker, denyEnv: deny,
	}
}

type guard struct {
	inner      seamshell.Shell
	registry   *seamsandbox.Registry
	backend    string
	allow      map[string]bool
	allowShell bool
	broker     *caps.Broker
	denyEnv    []string

	approval        *seamapproval.Registry
	approvalBackend string
	emit            func(context.Context, string, any)
}

func (g *guard) Env() seamshell.Env { return g.inner.Env() }

func (g *guard) Run(ctx context.Context, cmd seamshell.Command) (seamshell.Result, error) {
	if err := g.check(ctx, cmd); err != nil {
		return seamshell.Result{}, err
	}
	return g.inner.Run(ctx, cmd)
}

func (g *guard) Stream(ctx context.Context, cmd seamshell.Command, onChunk func(seamshell.Chunk) error) (seamshell.Result, error) {
	if err := g.check(ctx, cmd); err != nil {
		return seamshell.Result{}, err
	}
	return g.inner.Stream(ctx, cmd, onChunk)
}

// Open 走与 Run/Stream 完全同一个 check(ADR 0024 §2「门禁」一栏)。
//
// 这是这条契约最要紧的一行:交互式会话同样能起任意程序、还能长时间活着;
// 只要它绕过 check,「外部程序」就有第二条不受控路径(AGENTS §4 #6)。
func (g *guard) Open(ctx context.Context, cmd seamshell.Command) (seamshell.Session, error) {
	if err := g.check(ctx, cmd); err != nil {
		return nil, err
	}
	return g.inner.Open(ctx, cmd)
}

func (g *guard) check(ctx context.Context, cmd seamshell.Command) error {
	if err := checkCommandEnv(g.denyEnv, cmd.Env); err != nil {
		return err
	}
	if g.registry == nil {
		return seamshell.Denied("sandbox", "sandbox 服务不可用")
	}
	sb, err := g.registry.Get(g.backend)
	if err != nil {
		return seamshell.Denied("sandbox", "没有可用的沙箱后端: "+err.Error())
	}
	decision, err := sb.Resolve(ctx, seamsandbox.Request{
		Op: seamsandbox.OpShellExec, Program: cmd.Program, Args: cmd.Args,
	})
	if err != nil {
		return err
	}
	if !decision.Allow {
		reason := strings.Join(decision.Reasons, "; ")
		if reason == "" {
			reason = "被沙箱拒绝"
		}
		return seamshell.Denied("sandbox", reason)
	}

	if g.broker != nil {
		id, ok := contract.Principal(ctx)
		if !ok {
			return seamshell.Denied("cap", "缺少调用者身份:请使用 ctx.Context()")
		}
		if err := g.broker.Authorize(ctx, id, "exec", cmd.Program); err != nil {
			return seamshell.Denied("cap", err.Error())
		}
	}

	gateReason := ""
	if cmd.Shell && !g.allowShell {
		gateReason = fmt.Sprintf("shell 模式未授权,拒绝执行 %q", cmd.Program)
	}
	if gateReason == "" && sb.Mode(ctx, "") == seamsandbox.ModeReadOnly && !g.allow[cmd.Program] {
		gateReason = fmt.Sprintf("只读模式只允许白名单命令,拒绝 %q", cmd.Program)
	}
	if gateReason == "" {
		return nil
	}

	// 策略层的拒绝也可升级:有审批人才问,否则 fail-closed。
	if g.approval != nil {
		dec, err := seamapproval.Ask(ctx, g.approval, g.approvalBackend, seamapproval.Request{
			Source: "shell", Op: "shell.exec", Target: cmd.Program, Reason: gateReason,
		})
		if g.emit != nil {
			allow := dec.Allow
			reason := dec.Reason
			if err != nil {
				reason = err.Error()
				allow = false
			}
			// 用调用方 ctx 广播:监听器才能拿到 principal,并在取消时一起停。
			g.emit(ctx, "approval/decided", map[string]any{
				"source": "shell", "target": cmd.Program, "allow": allow, "approver": dec.Approver, "reason": reason,
			})
		}
		if err != nil {
			return seamshell.Denied("approval", "审批失败: "+err.Error())
		}
		if dec.Allow {
			return nil
		}
		return seamshell.Denied("approval", dec.Reason)
	}
	return seamshell.Denied("sandbox", gateReason)
}

// checkCommandEnv 拒绝加载器/解释器/启动钩子类环境变量。
// 名字统一按大写比较:Windows 环境变量不区分大小写,大写化也避免大小写绕过。
func checkCommandEnv(deny []string, env map[string]string) error {
	if len(env) == 0 {
		return nil
	}
	for name, value := range env {
		up := strings.ToUpper(strings.TrimSpace(name))
		if up == "" || strings.ContainsAny(name, "=\x00") || strings.Contains(value, "\x00") {
			return seamshell.Invalid("shell-guard: 命令级 env 含非法变量名或值")
		}
		for _, pattern := range deny {
			p := strings.ToUpper(strings.TrimSpace(pattern))
			if p == "" {
				continue
			}
			if strings.HasSuffix(p, "*") {
				if strings.HasPrefix(up, strings.TrimSuffix(p, "*")) {
					return seamshell.Denied("env", fmt.Sprintf("环境变量 %q 属于加载器/启动钩子类,拒绝注入", name))
				}
				continue
			}
			if up == p {
				return seamshell.Denied("env", fmt.Sprintf("环境变量 %q 属于加载器/启动钩子类,拒绝注入", name))
			}
		}
	}
	return nil
}

// Plugin 返回 shell-guard 插件:inject shell 与 sandbox,注册策略装饰器。
// tools 可选:在场时另注册只读档案 Guard(批 R investigate 只读
// shell);tools 不在场就没有模型 shell 工具,无可约束对象。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		registry, err := contract.Service[*seamsandbox.Registry](ctx, "sandbox")
		if err != nil {
			return nil, err
		}
		if v, ok := ctx.TryService("tools"); ok {
			if reg, ok := v.(*tools.Registry); ok && reg != nil {
				agents := cfg.Strings("readonlyAgents")
				if agents == nil {
					agents = defaultReadonlyAgents
				}
				if len(agents) > 0 {
					if _, err := ctx.Effect("readonly-agents", func() (contract.Dispose, error) {
						return reg.Guard(readonlyGuard(agents))
					}); err != nil {
						return nil, err
					}
				}
			}
		}
		backend := cfg.String("backend")
		var broker *caps.Broker
		if v, ok := ctx.TryService("caps"); ok {
			broker, _ = v.(*caps.Broker)
		}
		var approvalRegistry *seamapproval.Registry
		if v, ok := ctx.TryService("approval"); ok {
			if reg, ok := v.(*seamapproval.Registry); ok {
				approvalRegistry = reg
			}
		}
		return chain.Decorate(func(inner seamshell.Shell) seamshell.Shell {
			return NewWithPolicy(inner, registry, backend, cfg.Strings("allow"), cfg.Bool("allowShell"),
				approvalRegistry, cfg.String("approvalBackend"),
				func(c context.Context, name string, payload any) { ctx.EmitContext(c, name, payload) }, broker,
				cfg.Strings("denyEnv"))
		}, Priority)
	}).WithOptional("caps").WithInject("shell", "sandbox").WithOptional("approval", "tools")
}
