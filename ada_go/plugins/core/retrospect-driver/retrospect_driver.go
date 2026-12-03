// Package retrospectdriver 是 `core/retrospect-driver`:一轮对话结束后,
// 把回顾交给 `retrospect` 服务(core/retrospect,TS),自己不做判定、不写记忆。
//
// 为什么需要这个 Go 插件:内核给单个事件监听器的上限是 200ms
// (platform/kernel/event.go 的 maxListenerTimeout),而一次回顾要调模型。
// 所以监听器只做一次拷贝就返回,真正的回顾跑在它开的 goroutine 里。
// 推论:回顾期间进程退出或插件卸载,这次回顾就丢了——它属于增强能力,
// 不是事实来源,丢失不影响会话本身。
package retrospectdriver

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

const (
	// PluginName 是插件 id。
	PluginName = "retrospect-driver"
	// serviceName 是回顾服务名,由 core/retrospect(TS)提供。
	serviceName = "retrospect"
	// defaultTimeout 是一次回顾的总预算:模型调用、解析与写文件都在里面。
	defaultTimeout = 120 * time.Second
)

// config 是 preset 里对本插件的 patch。
type config struct {
	// TimeoutMs 是一次回顾的总预算;<=0 时用 defaultTimeout。
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// caller 是调用方对「可调用服务」的最小期望。
//
// 用结构接口而不是 import jsrt:TS 侧提供的是 jsrt.Service,
// 它的 Call 恰好满足这个方法集;core 插件因此不认识执行层类型。
type caller interface {
	Call(ctx context.Context, method string, args ...any) (any, error)
}

type driver struct {
	bus     *kernel.Context
	timeout time.Duration
	log     *slog.Logger
	// mu 让回顾串行:记忆文件的读改写不是原子的,并发回顾会丢更新。
	mu sync.Mutex
}

// Plugin 返回 retrospect-driver:监听 agent/turn-end,异步调用 retrospect 服务。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		var c config
		if err := cfg.Decode(&c); err != nil {
			return nil, kernel.Fail(kernel.CodeConfig, "retrospect-driver: 解析配置失败: %v", err)
		}
		timeout := defaultTimeout
		if c.TimeoutMs > 0 {
			timeout = time.Duration(c.TimeoutMs) * time.Millisecond
		}
		d := &driver{bus: ctx, timeout: timeout, log: ctx.Log().With("plugin", PluginName)}
		return ctx.On(seamagent.EventTurnEnd, d.onTurnEnd), nil
	}).WithInject(serviceName)
}

// onTurnEnd 只做一次浅拷贝并立刻返回:事件监听器有 200ms 上限,
// 模型调用必须留给 goroutine。
func (d *driver) onTurnEnd(lctx context.Context, _ *kernel.Context, args []any) (any, error) {
	ev, ok := turnEndOf(args)
	if !ok {
		return nil, nil
	}
	// 中止的一轮没有可回顾的结论;跳过它,避免把错误当教训记下来。
	if ev.State != string(session.TurnDone) {
		return nil, nil
	}
	go d.review(lctx, ev)
	return nil, nil
}

func turnEndOf(args []any) (seamagent.TurnEndEvent, bool) {
	if len(args) == 0 {
		return seamagent.TurnEndEvent{}, false
	}
	switch v := args[0].(type) {
	case seamagent.TurnEndEvent:
		return v, true
	case *seamagent.TurnEndEvent:
		if v != nil {
			return *v, true
		}
	}
	return seamagent.TurnEndEvent{}, false
}

// review 在 goroutine 里跑一次回顾。ctx 用 WithoutCancel:这一轮结束后
// 事件上下文可能已被取消,但回顾仍需要会话里的值(工作区、会话 id)。
func (d *driver) review(lctx context.Context, ev seamagent.TurnEndEvent) {
	svc, ok := d.bus.TryService(serviceName)
	if !ok {
		// 装配期 inject 已经要求它存在;运行期丢掉只可能是卸载中。
		d.log.Debug("回顾服务不在,跳过", "session", ev.SessionID, "turn", ev.TurnID)
		return
	}
	c, ok := svc.(caller)
	if !ok {
		d.log.Warn("回顾服务没有 Call 方法,跳过", "session", ev.SessionID)
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	base := context.WithoutCancel(lctx)
	ctx, cancel := context.WithTimeout(base, d.timeout)
	defer cancel()

	start := time.Now()
	out, err := c.Call(ctx, "review", ev)
	elapsed := time.Since(start)
	if err != nil {
		d.log.Warn("回顾失败", "session", ev.SessionID, "turn", ev.TurnID, "elapsed", elapsed, "err", err)
		return
	}
	d.log.Info("回顾完成", "session", ev.SessionID, "turn", ev.TurnID, "elapsed", elapsed, "result", out)
}
