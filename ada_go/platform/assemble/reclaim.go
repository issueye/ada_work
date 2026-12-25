package assemble

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 本文件是懒激活的空闲回收接线(experimental,见 docs/kernel-contract.md §3):
// 内核的 App.ReclaimIdle 回收任意 fiber,但它不知道哪些 fiber 属于
// on-demand 插件、回收后该怎么重新装配。Deferred 层补上这一段:
// 只回收自己 Ensure 挂载过的 on-demand 插件,回收后清掉挂载记录,
// 下一次 Ensure/EnsureForService/Trigger 会重新装配一个全新实例。
//
// 状态语义:回收即卸载——插件的内存状态、监听器与 effect 全部清掉,
// 重新激活是「重置」不是「恢复」。要跨回收保留的状态必须落在
// ctx.store / 磁盘 / session 事件里,由插件自己负责。

// DeferredStatus 是一个 on-demand 插件在 Deferred 层的明示状态。
type DeferredStatus struct {
	ID         string
	Mounted    bool      // 是否已被 Ensure 挂载且未被回收/卸载
	FiberID    string    // 未挂载时为空
	State      string    // 未挂载时为 "not-mounted",否则为 fiber 状态
	LastActive time.Time // 最近活动(挂载/服务解析);未挂载或实现不支持时为零值
}

// Status 返回单个 on-demand 插件的状态;id 未知或非 on-demand 时 ok=false。
func (d *Deferred) Status(id string) (DeferredStatus, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, ok := d.byID[id]
	if !ok || m == nil || m.Activation != "on-demand" {
		return DeferredStatus{}, false
	}
	return d.statusLocked(id), true
}

// Statuses 返回全部 on-demand 插件的状态(按计划顺序),供宿主诊断/日志明示。
func (d *Deferred) Statuses() []DeferredStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DeferredStatus, 0, len(d.order))
	for _, id := range d.order {
		out = append(out, d.statusLocked(id))
	}
	return out
}

// TouchMounted 把全部已挂载的 on-demand 插件标记为刚活动过。
//
// 工具插件不提供服务,内核的「服务解析自动 Touch」覆盖不到它们:宿主在
// 收到外部请求、工具结果等活动信号时调用本方法,空闲回收的 ttl 才从
// 「最后一次真实活动」起算,而不是从挂载时刻起算。未挂载的不受影响。
func (d *Deferred) TouchMounted() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, f := range d.mounted {
		if f == nil || f.State() == contract.Disposed {
			continue
		}
		if t, ok := f.(interface{ Touch() }); ok {
			t.Touch()
		}
	}
}

func (d *Deferred) statusLocked(id string) DeferredStatus {
	st := DeferredStatus{ID: id, State: "not-mounted"}
	f, ok := d.mounted[id]
	if !ok || f == nil || f.State() == contract.Disposed {
		return st
	}
	st.Mounted = true
	st.FiberID = f.ID()
	st.State = f.State().String()
	// LastActive 是 experimental 面,不在 contract.Fiber 里;用可选接口探测,
	// 不支持时留零值而不是编造一个时间。
	if la, ok := f.(interface{ LastActive() time.Time }); ok {
		st.LastActive = la.LastActive()
	}
	return st
}

// ReclaimSkip 记录一个本轮未被回收的已挂载插件及原因,避免「没回收」无声无息。
type ReclaimSkip struct {
	ID     string
	Reason string // "not-active" / "not-idle" / "has-dependents" / "no-activity-clock"
}

// ReclaimReport 是一轮空闲回收的结果。
type ReclaimReport struct {
	Reclaimed []string      // 已回收的插件 id(排序)
	Skipped   []ReclaimSkip // 已挂载但本轮保留的插件及原因(按 id 排序)
}

// ReclaimIdle 回收空闲超过 ttl 的已挂载 on-demand 插件。
//
// 判定与内核 App.ReclaimIdle 一致:只回收 active、无 dependents、
// 且 now-LastActive ≥ ttl 的 fiber;now 为零值时取当前时间(测试应显式传入)。
// 有 dependents 的提供者本轮跳过并在报告里明示——依赖者先被回收后,
// 下一轮再回收提供者,不会一次拆散依赖链。
//
// 回收后挂载记录被清掉:下一次 Ensure 会重新装配(状态重置,见文件头)。
// startup 插件不在回收范围——它们的生命周期归宿主,不归 Deferred。
func (d *Deferred) ReclaimIdle(ctx context.Context, ttl time.Duration, now time.Time) (ReclaimReport, error) {
	if ttl <= 0 {
		return ReclaimReport{}, fmt.Errorf("assemble: ReclaimIdle 的 ttl 必须为正,得到 %s", ttl)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if now.IsZero() {
		now = time.Now()
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	// dependents 判定复用内核诊断快照:服务提供者 fiber 有依赖者时不可回收。
	depended := map[string]bool{}
	for _, s := range d.app.Inspect().Services {
		if s.Provider != "" && len(s.Dependents) > 0 {
			depended[s.Provider] = true
		}
	}

	ids := make([]string, 0, len(d.mounted))
	for id := range d.mounted {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var report ReclaimReport
	var errs []error
	for _, id := range ids {
		f := d.mounted[id]
		if f == nil || f.State() == contract.Disposed {
			// 外部已卸载的残留记录顺手清掉,状态才不会谎报 mounted。
			delete(d.mounted, id)
			continue
		}
		if f.State() != contract.Active {
			report.Skipped = append(report.Skipped, ReclaimSkip{ID: id, Reason: "not-active"})
			continue
		}
		la, ok := f.(interface{ LastActive() time.Time })
		if !ok || la.LastActive().IsZero() {
			// 拿不到活动时间就不回收:宁可留着,也不能凭猜测拆掉在用的插件。
			report.Skipped = append(report.Skipped, ReclaimSkip{ID: id, Reason: "no-activity-clock"})
			continue
		}
		if now.Sub(la.LastActive()) < ttl {
			report.Skipped = append(report.Skipped, ReclaimSkip{ID: id, Reason: "not-idle"})
			continue
		}
		if depended[f.ID()] {
			report.Skipped = append(report.Skipped, ReclaimSkip{ID: id, Reason: "has-dependents"})
			continue
		}
		err := f.Dispose(ctx)
		// Dispose 后 fiber 必为 disposed;无论回收错误与否都清记录,
		// 否则 Ensure 会把一个已死的 fiber 当挂载结果返回。
		delete(d.mounted, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("assemble: 回收插件 %q 失败: %w", id, err))
			continue
		}
		report.Reclaimed = append(report.Reclaimed, id)
	}
	return report, errors.Join(errs...)
}

// Transfer 把动态装配后的清单与 fiber 对齐进 Deferred 记录:
// 插件经 Activator/Reloader 换版后,Ensure 不能再按旧清单重挂,
// 空闲回收后应按新清单重装。新插件(activation=on-demand)也
// 登记进来,使回收/再激活语义与启动集合一致;startup 插件不
// 进 Deferred(生命周期归宿主)。fiber 为 nil 表示当前未挂载。
func (d *Deferred) Transfer(m *plugin.Manifest, f contract.Fiber) {
	if m == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if m.Activation != "on-demand" {
		// 新清单改成 startup:生命周期归宿主,不再空闲回收。
		delete(d.byID, m.ID)
		delete(d.mounted, m.ID)
		for i, id := range d.order {
			if id == m.ID {
				d.order = append(d.order[:i], d.order[i+1:]...)
				break
			}
		}
		return
	}
	if _, ok := d.byID[m.ID]; !ok {
		d.order = append(d.order, m.ID)
	}
	next := *m
	next.Activation = "on-demand"
	d.byID[m.ID] = &next
	if f != nil && f.State() != contract.Disposed {
		d.mounted[m.ID] = f
	} else {
		delete(d.mounted, m.ID)
	}
}

// ReplaceManifest 把一个尚未挂载(或已被回收)的 on-demand 插件换成新清单,
// 下一次 Ensure 按新清单装配——这是懒激活插件的「热重载」形态:
// 没在跑的实例不需要拆,只需要换掉下一次装配的输入。
//
// 门禁与 Reloader.Reload 相同(见 checkReloadGate):清单校验、caps/trust
// 相容性、权限扩大需 consent。gate 为 nil 时权限扩大一律拒绝(fail-closed)。
// 插件正在挂载时拒绝替换——在跑的实例请走 Reloader,或先回收再替换,
// 避免「清单已换、实例还是旧的」这种状态谎报。
func (d *Deferred) ReplaceManifest(m *plugin.Manifest, gate Gate) error {
	if m == nil {
		return fmt.Errorf("assemble: 新清单不能为 nil")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	old, ok := d.byID[m.ID]
	if !ok || old == nil || old.Activation != "on-demand" {
		return fmt.Errorf("assemble: 未知的延迟插件 %q", m.ID)
	}
	if f, mounted := d.mounted[m.ID]; mounted && f != nil && f.State() != contract.Disposed {
		return fmt.Errorf("assemble: 插件 %q 正在挂载(%s),不能直接换清单;先回收或走 Reloader.Reload", m.ID, f.ID())
	}
	if m.Activation != "on-demand" {
		return fmt.Errorf("assemble: 新清单的 activation 必须是 on-demand,得到 %q", m.Activation)
	}
	if err := checkReloadGate(old, m, gate); err != nil {
		return err
	}
	d.byID[m.ID] = m
	delete(d.mounted, m.ID)
	return nil
}
