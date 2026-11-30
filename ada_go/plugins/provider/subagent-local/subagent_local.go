// Package subagentlocal 是 `provider/subagent-local`:在进程内把子代理
// 跑成一个独立 session 的 agent-loop 第二轮。
//
// 它不创建进程、不越过 caps/workspace/approval:子会话继承父工作区,
// 工具范围由 agent.RunScoped 放进 ctx 后由 tools.Registry 强制。
package subagentlocal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是后端名(也是插件 id)。
const PluginName = "subagent-local"

const (
	defaultMaxDepth      = 1
	defaultMaxConcurrent = 2
	defaultTimeout       = 10 * time.Minute
	maxTimeout           = 30 * time.Minute
	titleLimit           = 48
)

type config struct {
	MaxDepth             int `json:"maxDepth,omitempty"`
	MaxConcurrent        int `json:"maxConcurrent,omitempty"`
	DefaultTimeoutSecond int `json:"defaultTimeoutSeconds,omitempty"`
	MaxTimeoutSecond     int `json:"maxTimeoutSeconds,omitempty"`
}

type backend struct {
	runner   seamagent.ScopedRunner
	sessions *session.Registry
	sem      chan struct{}
	conf     config
}

// Plugin 返回 subagent-local:inject subagent/session/agent.runner,
// 并在 subagent 注册表里注册自己。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*subagent.Registry](ctx, "subagent")
		if err != nil {
			return nil, err
		}
		sessions, err := kernel.Service[*session.Registry](ctx, "session")
		if err != nil {
			return nil, err
		}
		runner, err := kernel.Service[seamagent.ScopedRunner](ctx, "agent.runner")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "subagent-local: 解析配置失败: %v", err)
		}
		normalize(&conf)
		b := &backend{
			runner:   runner,
			sessions: sessions,
			sem:      make(chan struct{}, conf.MaxConcurrent),
			conf:     conf,
		}
		return reg.Register(b)
	}).WithInject("subagent", "session", "agent.runner")
}

func normalize(c *config) {
	if c.MaxDepth < 0 {
		c.MaxDepth = 0
	}
	if c.MaxDepth == 0 {
		c.MaxDepth = defaultMaxDepth
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConcurrent
	}
	if c.DefaultTimeoutSecond <= 0 {
		c.DefaultTimeoutSecond = int(defaultTimeout / time.Second)
	}
	if c.MaxTimeoutSecond <= 0 || c.MaxTimeoutSecond > int(maxTimeout/time.Second) {
		c.MaxTimeoutSecond = int(maxTimeout / time.Second)
	}
}

// Name 实现 subagent.Backend。
func (b *backend) Name() string { return PluginName }

// Run 实现 subagent.Backend:开子 session,按请求的超时/范围跑一轮。
func (b *backend) Run(ctx context.Context, req subagent.Request) (subagent.Result, error) {
	if req.ParentSessionID == "" || strings.TrimSpace(req.Prompt) == "" {
		return subagent.Result{}, seamerr.New(seamerr.ErrInvalid, PluginName, "缺少父会话或 prompt", false)
	}
	if req.Depth > b.conf.MaxDepth {
		return subagent.Result{Status: tools.StatusDenied, Error: "子代理深度超过上限"},
			seamerr.New(seamerr.ErrDenied, PluginName,
				fmt.Sprintf("子代理深度 %d 超过上限 %d", req.Depth, b.conf.MaxDepth), false)
	}
	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
	case <-ctx.Done():
		return subagent.Result{Status: tools.StatusTimeout, Error: "等待子代理并发槽位时取消"}, ctx.Err()
	}

	started := time.Now().UTC()
	child, err := b.openChild(ctx, req)
	if err != nil {
		return subagent.Result{Status: tools.StatusError, Error: err.Error(), Started: started, Ended: time.Now().UTC()}, err
	}

	timeout := b.timeout(req.Timeout)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out, runErr := b.runner.RunScoped(runCtx, child, req.Prompt, seamagent.RunOptions{
		Model: req.Model, PromptSuffix: req.PromptSuffix, Tools: req.Tools, MaxSteps: req.MaxSteps,
	})
	res := subagent.Result{
		ChildSessionID: child.ID(),
		Status:         tools.StatusOK,
		Summary:        out.Text,
		Model:          out.Model,
		Steps:          out.Steps,
		ToolCalls:      out.ToolCalls,
		Usage:          out.Usage,
		Started:        started,
		Ended:          time.Now().UTC(),
	}
	if runErr != nil {
		res.Error = runErr.Error()
		switch {
		case errors.Is(runErr, context.DeadlineExceeded), seamerr.Is(runErr, seamerr.ErrTimeout):
			res.Status = tools.StatusTimeout
		case seamerr.Is(runErr, seamerr.ErrDenied):
			res.Status = tools.StatusDenied
		default:
			res.Status = tools.StatusError
		}
	}
	return res, nil
}

func (b *backend) openChild(ctx context.Context, req subagent.Request) (session.Session, error) {
	title := "子代理 · " + req.Agent
	if d := clipRunes(strings.TrimSpace(req.Description), titleLimit); d != "" {
		title += " · " + d
	}
	return b.sessions.Open(ctx, "", session.Meta{
		Title:     title,
		Parent:    req.ParentSessionID,
		Workspace: req.Workspace,
		Model:     req.Model,
		Agent:     req.Agent,
		Depth:     req.Depth,
	})
}

func (b *backend) timeout(req time.Duration) time.Duration {
	t := req
	if t <= 0 {
		t = time.Duration(b.conf.DefaultTimeoutSecond) * time.Second
	}
	max := time.Duration(b.conf.MaxTimeoutSecond) * time.Second
	if t > max {
		t = max
	}
	return t
}

func clipRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
