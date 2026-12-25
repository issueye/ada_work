// Package lazy 是宿主侧的懒激活接线:把 assemble.Deferred 接到生产宿主的
// 消费点与空闲回收上。
//
// 分工:assemble 只懂「计划里哪些插件延迟、怎么挂载与回收」;本包懂宿主
// 节奏——进程启动只挂 startup,第一次真正消费(会话轮次开始)前 EnsureAll,
// 之后按保守的空闲策略回收,下一次消费再激活。它不认识任何具体插件或
// 工具名:谁是 on-demand 由清单 activation 声明,何时消费由宿主入口决定。
package lazy

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/assemble"
)

// 保守默认:空闲满 1 小时才回收,每 5 分钟检查一轮。
//
// 为什么这么保守:回收即卸载(内存状态重置),误拆正在用的插件比多占
// 一小时内存贵得多。活动信号(控制请求、工具结果)会刷新全部已挂载懒
// 插件的活动时间,所以长轮次只要还在调工具就不会被回收;真正被回收的
// 是「进程活着但没人用」的闲置机器人。回收后下一次消费自动重新激活。
const (
	DefaultIdleTTL       = time.Hour
	DefaultCheckInterval = 5 * time.Minute
)

// Options 是 Manager 的可调项;零值取保守默认。测试用短 TTL/间隔注入。
type Options struct {
	IdleTTL       time.Duration
	CheckInterval time.Duration
	// Logf 接收回收与激活的诊断行;nil 表示静默。日志必须走 stderr 类
	// 通道,不能污染 RPC 的 stdout 协议流,由调用方保证。
	Logf func(format string, args ...any)
}

// Manager 持有一次装配的 Deferred,供宿主入口在消费前 Ensure、
// 在活动时 Touch、并在后台周期回收空闲插件。
type Manager struct {
	deferred      *assemble.Deferred
	idleTTL       time.Duration
	checkInterval time.Duration
	logf          func(format string, args ...any)

	// mu 串行化 Ensure 与回收:回收不能与激活交叉,否则刚挂上的插件
	// 可能被同一轮回收按旧活动时间拆掉。
	mu sync.Mutex
}

// New 用保守默认构造 Manager。deferred 为 nil 时返回 nil,
// 调用方可以无条件持有并调用方法(nil 接收者全部安全空转)。
func New(deferred *assemble.Deferred, logf func(format string, args ...any)) *Manager {
	return NewWithOptions(deferred, Options{Logf: logf})
}

// NewWithOptions 同 New,但允许覆盖回收节奏(测试与特殊宿主)。
func NewWithOptions(deferred *assemble.Deferred, opts Options) *Manager {
	if deferred == nil {
		return nil
	}
	m := &Manager{deferred: deferred, idleTTL: opts.IdleTTL, checkInterval: opts.CheckInterval, logf: opts.Logf}
	if m.idleTTL <= 0 {
		m.idleTTL = DefaultIdleTTL
	}
	if m.checkInterval <= 0 {
		m.checkInterval = DefaultCheckInterval
	}
	return m
}

// IDs 返回可延迟激活的插件 id(计划顺序);nil Manager 返回空。
func (m *Manager) IDs() []string {
	if m == nil {
		return nil
	}
	return m.deferred.IDs()
}

// Statuses 返回全部 on-demand 插件的挂载状态,供 inspect 类诊断输出。
func (m *Manager) Statuses() []assemble.DeferredStatus {
	if m == nil {
		return nil
	}
	return m.deferred.Statuses()
}

// Ensure 在消费前挂载全部 on-demand 插件(已挂载的幂等跳过并刷新活动)。
//
// 为什么是全部而不是按工具逐个:清单没有工具声明字段(ada_plugin 并集
// 契约,未知字段报错),宿主无从在插件挂载前知道它注册哪些工具,逐工具
// 存根只能靠手抄工具名/摘要/超时进配置,必然漂移。轮次开始前整批激活
// 保证工具索引、llm/request 注入类 waterfall 与暴露 schema 都与全量
// 挂载时一致;代价是首轮承担全部懒插件的挂载成本,闲置进程则零成本。
func (m *Manager) Ensure(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mounted, err := m.deferred.EnsureAll(ctx)
	if err != nil {
		return fmt.Errorf("懒激活失败(已挂载 %d/%d): %w", len(mounted), len(m.deferred.IDs()), err)
	}
	return nil
}

// Touch 记录一次宿主活动(控制请求、工具结果等),刷新已挂载懒插件的
// 活动时间,使空闲回收从最后一次真实活动起算。
func (m *Manager) Touch() {
	if m == nil {
		return
	}
	m.deferred.TouchMounted()
}

// ReclaimOnce 执行一轮空闲回收并返回报告;Start 的后台循环与测试共用。
func (m *Manager) ReclaimOnce(ctx context.Context, now time.Time) (assemble.ReclaimReport, error) {
	if m == nil {
		return assemble.ReclaimReport{}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	report, err := m.deferred.ReclaimIdle(ctx, m.idleTTL, now)
	if len(report.Reclaimed) > 0 && m.logf != nil {
		m.logf("懒激活:回收空闲插件 %v(空闲超过 %s,下次消费自动重新激活)", report.Reclaimed, m.idleTTL)
	}
	return report, err
}

// Start 启动后台回收循环,ctx 取消时退出。返回的 stop 可提前停止并等待
// 循环结束;重复调用 stop 安全。没有 on-demand 插件时不起协程。
func (m *Manager) Start(ctx context.Context) (stop func()) {
	if m == nil || len(m.deferred.IDs()) == 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(m.checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if _, err := m.ReclaimOnce(ctx, now); err != nil && m.logf != nil {
					m.logf("懒激活:空闲回收出错: %v", err)
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}
