package lazy_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/assemble"
	hostlazy "github.com/issueye/ada_go_v2/platform/host/lazy"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// fakeDeferred 造一个 startup + 两个 on-demand 的装配,返回管理器与挂载计数。
func fakeDeferred(t *testing.T, opts hostlazy.Options) (*hostlazy.Manager, *int) {
	t.Helper()
	mounts := 0
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		id := m.ID
		return contract.Func(id, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
			mounts++
			for _, name := range m.Provide {
				if _, err := ctx.Provide(name, id); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}), nil
	}
	lazyA := &plugin.Manifest{ID: "lazy-a", Version: "0.1.0", Kind: "go", Activation: "on-demand"}
	lazyB := &plugin.Manifest{ID: "lazy-b", Version: "0.1.0", Kind: "go", Activation: "on-demand"}
	ms := []*plugin.Manifest{
		{ID: "core", Version: "0.1.0", Kind: "go", Provide: []string{"core-svc"}},
		lazyA, lazyB,
	}
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	plan := assemble.Plan(ms)
	if !plan.OK() {
		t.Fatalf("计划应通过: %v", plan.Err())
	}
	_, deferred, err := assemble.UpLazy(app, ms, plan, lookup)
	if err != nil {
		t.Fatalf("UpLazy 失败: %v", err)
	}
	if mounts != 1 {
		t.Fatalf("启动只应挂载 core,实际挂载 %d", mounts)
	}
	return hostlazy.NewWithOptions(deferred, opts), &mounts
}

// 消费前 Ensure 整批激活且幂等;回收后下一次 Ensure 重新激活。
func TestManagerEnsureReclaimReEnsure(t *testing.T) {
	mgr, mounts := fakeDeferred(t, hostlazy.Options{IdleTTL: time.Minute})
	ctx := context.Background()
	if got := mgr.IDs(); len(got) != 2 {
		t.Fatalf("应有 2 个懒插件: %v", got)
	}
	for _, st := range mgr.Statuses() {
		if st.Mounted {
			t.Fatalf("Ensure 前不应挂载: %+v", st)
		}
	}
	if err := mgr.Ensure(ctx); err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	if *mounts != 3 {
		t.Fatalf("Ensure 后应挂载全部 3 个,实际 %d", *mounts)
	}
	if err := mgr.Ensure(ctx); err != nil {
		t.Fatalf("重复 Ensure 失败: %v", err)
	}
	if *mounts != 3 {
		t.Fatalf("重复 Ensure 不应重挂,实际 %d", *mounts)
	}

	// 未到空闲时长不回收;活动刷新后同样不回收。
	report, err := mgr.ReclaimOnce(ctx, time.Now().Add(30*time.Second))
	if err != nil || len(report.Reclaimed) != 0 {
		t.Fatalf("未空闲不应回收: %+v err=%v", report, err)
	}
	mgr.Touch()
	report, err = mgr.ReclaimOnce(ctx, time.Now().Add(30*time.Second))
	if err != nil || len(report.Reclaimed) != 0 {
		t.Fatalf("刚活动不应回收: %+v err=%v", report, err)
	}

	// 空闲超过 TTL 回收全部懒插件(core 不在回收范围)。
	report, err = mgr.ReclaimOnce(ctx, time.Now().Add(2*time.Minute))
	if err != nil {
		t.Fatalf("回收失败: %v", err)
	}
	if len(report.Reclaimed) != 2 {
		t.Fatalf("应回收 2 个懒插件: %+v", report)
	}
	for _, st := range mgr.Statuses() {
		if st.Mounted {
			t.Fatalf("回收后不应挂载: %+v", st)
		}
	}

	// 回收后再激活:重新挂载,不是恢复旧实例。
	if err := mgr.Ensure(ctx); err != nil {
		t.Fatalf("回收后 Ensure 失败: %v", err)
	}
	if *mounts != 5 {
		t.Fatalf("回收后应重新挂载 2 个,累计 %d", *mounts)
	}
}

// 后台回收循环按检查间隔执行,stop 后不再回收。
func TestManagerStartReclaimsIdle(t *testing.T) {
	mgr, _ := fakeDeferred(t, hostlazy.Options{IdleTTL: time.Millisecond, CheckInterval: 5 * time.Millisecond})
	ctx := context.Background()
	if err := mgr.Ensure(ctx); err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	stop := mgr.Start(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for {
		mounted := 0
		for _, st := range mgr.Statuses() {
			if st.Mounted {
				mounted++
			}
		}
		if mounted == 0 {
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("后台循环应在空闲后回收,仍挂载 %d", mounted)
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	stop() // 重复 stop 安全
}

// nil Manager 全部空转,宿主不必到处判空。
func TestNilManagerIsSafe(t *testing.T) {
	var mgr *hostlazy.Manager
	if err := mgr.Ensure(context.Background()); err != nil {
		t.Fatalf("nil Ensure 应空转: %v", err)
	}
	mgr.Touch()
	if got := mgr.IDs(); len(got) != 0 {
		t.Fatalf("nil IDs 应为空: %v", got)
	}
	mgr.Start(context.Background())()
	if hostlazy.New(nil, nil) != nil {
		t.Fatalf("deferred 为 nil 时应返回 nil Manager")
	}
}

// 内置插件的 on-demand 选型门禁:名单固定、且依赖图无 pending。
//
// 名单写死在这里是故意的:新增 on-demand 标记必须同时改这份名单,
// 改的人会被迫回答「它被 startup 插件依赖吗、回收会拆掉什么」。
func TestBuiltinOnDemandSelection(t *testing.T) {
	ms, err := plugin.LoadDir("../../../plugins")
	if err != nil {
		t.Fatalf("加载内置清单失败: %v", err)
	}
	want := []string{
		"bot-helper", "bot-task-helper", "bus-helper", "command-helper",
		"git-helper", "http-helper", "index-helper", "mcp-client",
		"memory-helper", "plugin-helper", "schedule-helper",
		"subagent-helper", "workspace-helper",
	}
	providerOf := map[string]*plugin.Manifest{}
	var got []string
	var enabled []*plugin.Manifest
	for _, m := range ms {
		if m.Kind == "ui" {
			continue
		}
		enabled = append(enabled, m)
		for _, svc := range m.Provide {
			providerOf[svc] = m
		}
		if m.Activation == "on-demand" {
			got = append(got, m.ID)
			// Go 插件清单由注册表生成,手写 activation 会被重生成抹掉
			// 并被 catalog 一致性测试拒绝;懒标记只能落在 TS 清单上。
			if m.Kind != "ts" {
				t.Fatalf("on-demand 插件 %s 是 kind=%s,清单生成会抹掉 activation", m.ID, m.Kind)
			}
		}
	}
	sort.Strings(got)
	if len(got) != len(want) {
		t.Fatalf("on-demand 名单变化: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("on-demand 名单变化: got=%v want=%v", got, want)
		}
	}

	// 依赖图无 pending:startup 插件的必需依赖必须由 startup 插件提供,
	// 否则 UpLazy 会等就绪超时。on-demand 插件彼此依赖由 EnsureAll
	// 的计划序保证,不在此列。
	for _, m := range enabled {
		if m.Activation == "on-demand" {
			continue
		}
		for _, svc := range m.Inject.Required {
			p := providerOf[svc]
			if p == nil {
				t.Fatalf("startup 插件 %s 的必需依赖 %q 无人提供", m.ID, svc)
			}
			if p.Activation == "on-demand" {
				t.Fatalf("startup 插件 %s 依赖 on-demand 插件 %s 提供的 %q,启动会 pending", m.ID, p.ID, svc)
			}
		}
	}

	// 全部内置插件(除纯 UI)的计划必须可执行,懒标记不破坏依赖图。
	if plan := assemble.Plan(enabled); !plan.OK() {
		t.Fatalf("内置插件计划应通过: %v", plan.Err())
	}
}
