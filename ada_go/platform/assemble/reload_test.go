package assemble_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// versionedLookup 按清单版本构造插件:提供 svc="插件id@版本";
// Config["fail"]=true 时 Apply 失败,Config["lookupFail"]=true 时构造失败。
func versionedLookup(m *plugin.Manifest) (contract.Plugin, error) {
	if m.Config["lookupFail"] == true {
		return nil, fmt.Errorf("故意构造失败")
	}
	md := m
	return contract.Func(md.ID, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		if md.Config["fail"] == true {
			return nil, contract.Fail(contract.CodeInvalid, "故意装配失败")
		}
		for _, name := range md.Provide {
			if _, err := ctx.Provide(name, md.ID+"@"+md.Version); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}), nil
}

func svcValue(t *testing.T, app *kernaltest.App, name string) string {
	t.Helper()
	v, ok := app.Root().TryService(name)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

func reloadManifest(version string, cfg map[string]any) *plugin.Manifest {
	return &plugin.Manifest{
		ID: "dev", Version: version, Kind: "go",
		Provide: []string{"dev-svc"}, Config: cfg,
	}
}

// 1. 懒激活回收:空闲不足不回收(明示原因),超 ttl 回收,回收后 Ensure 重新装配。
func TestDeferredReclaimIdleAndReEnsure(t *testing.T) {
	app := newApp(t)
	ms := lazyManifests()
	plan := assemble.Plan(ms)
	_, deferred, err := assemble.UpLazy(app, ms, plan, lazyLookup(t))
	if err != nil {
		t.Fatalf("UpLazy 失败: %v", err)
	}
	if _, err := deferred.ReclaimIdle(context.Background(), 0, time.Now()); err == nil {
		t.Fatalf("ttl=0 应报错")
	}
	f1, err := deferred.Ensure(context.Background(), "lazy")
	if err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	st, ok := deferred.Status("lazy")
	if !ok || !st.Mounted || st.State != "active" || st.LastActive.IsZero() {
		t.Fatalf("挂载后状态应明示 active: %+v ok=%v", st, ok)
	}

	rep, err := deferred.ReclaimIdle(context.Background(), time.Hour, st.LastActive.Add(30*time.Minute))
	if err != nil || len(rep.Reclaimed) != 0 || len(rep.Skipped) != 1 || rep.Skipped[0].Reason != "not-idle" {
		t.Fatalf("空闲不足应跳过并明示 not-idle: %+v err=%v", rep, err)
	}
	rep, err = deferred.ReclaimIdle(context.Background(), time.Hour, st.LastActive.Add(2*time.Hour))
	if err != nil || len(rep.Reclaimed) != 1 || rep.Reclaimed[0] != "lazy" {
		t.Fatalf("超 ttl 应回收 lazy: %+v err=%v", rep, err)
	}
	if f1.State() != contract.Disposed {
		t.Fatalf("回收后旧 fiber 应 disposed,实际 %s", f1.State())
	}
	if st, _ := deferred.Status("lazy"); st.Mounted || st.State != "not-mounted" {
		t.Fatalf("回收后状态应明示 not-mounted: %+v", st)
	}
	if got := svcValue(t, app, "lazy-svc"); got != "" {
		t.Fatalf("回收后服务应下线,实际 %q", got)
	}

	f2, err := deferred.Ensure(context.Background(), "lazy")
	if err != nil {
		t.Fatalf("回收后 Ensure 应重新装配: %v", err)
	}
	if f2.ID() == f1.ID() || f2.State() != contract.Active {
		t.Fatalf("重新装配应是新 fiber 且 active: %s vs %s, %s", f2.ID(), f1.ID(), f2.State())
	}
	if got := svcValue(t, app, "lazy-svc"); got == "" {
		t.Fatalf("重新装配后服务应恢复")
	}
}

// 2. 有 dependents 的懒插件本轮不回收;依赖者下线后下一轮回收。
func TestDeferredReclaimSkipsDependents(t *testing.T) {
	app := newApp(t)
	lazy := mf("lazy", []string{"lazy-svc"}, nil, nil)
	lazy.Activation = "on-demand"
	ms := []*plugin.Manifest{lazy}
	plan := assemble.Plan(ms)
	_, deferred, err := assemble.UpLazy(app, ms, plan, lazyLookup(t))
	if err != nil {
		t.Fatalf("UpLazy 失败: %v", err)
	}
	if _, err := deferred.Ensure(context.Background(), "lazy"); err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	// 依赖者在懒插件激活后挂载(startup 插件 inject on-demand 服务时
	// UpLazy 会等就绪超时,宿主应先 Ensure 或把消费者也设为 on-demand)。
	consumer, err := app.Plugin(contract.Func("consumer", func(contract.Context, contract.Config) (contract.Dispose, error) {
		return nil, nil
	}).WithInject("lazy-svc"), contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 consumer 失败: %v", err)
	}
	st, _ := deferred.Status("lazy")
	rep, err := deferred.ReclaimIdle(context.Background(), time.Minute, st.LastActive.Add(time.Hour))
	if err != nil || len(rep.Reclaimed) != 0 || len(rep.Skipped) != 1 || rep.Skipped[0].Reason != "has-dependents" {
		t.Fatalf("有依赖者应跳过并明示: %+v err=%v", rep, err)
	}

	if err := consumer.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载 consumer 失败: %v", err)
	}
	rep, err = deferred.ReclaimIdle(context.Background(), time.Minute, st.LastActive.Add(time.Hour))
	if err != nil || len(rep.Reclaimed) != 1 || rep.Reclaimed[0] != "lazy" {
		t.Fatalf("依赖者下线后应回收: %+v err=%v", rep, err)
	}
}

// 3. ReplaceManifest:未挂载可换清单并按新版装配;挂载中拒绝;权限扩大需 consent。
func TestDeferredReplaceManifest(t *testing.T) {
	app := newApp(t)
	ms := lazyManifests()
	plan := assemble.Plan(ms)
	var seen []string
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		seen = append(seen, m.ID+"@"+m.Version)
		return lazyLookup(t)(m)
	}
	_, deferred, err := assemble.UpLazy(app, ms, plan, lookup)
	if err != nil {
		t.Fatalf("UpLazy 失败: %v", err)
	}

	next := mf("lazy", []string{"lazy-svc"}, nil, nil)
	next.Activation = "on-demand"
	next.Version = "0.2.0"
	next.Host = []string{"shell"}
	if err := deferred.ReplaceManifest(next, nil); err == nil {
		t.Fatalf("权限扩大且无 Gate 应拒绝")
	}
	if err := deferred.ReplaceManifest(next, func(old, new *plugin.Manifest) error { return nil }); err != nil {
		t.Fatalf("Gate 放行后应可换清单: %v", err)
	}
	if _, err := deferred.Ensure(context.Background(), "lazy"); err != nil {
		t.Fatalf("Ensure 失败: %v", err)
	}
	if len(seen) == 0 || seen[len(seen)-1] != "lazy@0.2.0" {
		t.Fatalf("Ensure 应按新清单装配,实际 %v", seen)
	}
	again := mf("lazy", []string{"lazy-svc"}, nil, nil)
	again.Activation = "on-demand"
	again.Version = "0.3.0"
	if err := deferred.ReplaceManifest(again, nil); err == nil {
		t.Fatalf("挂载中换清单应拒绝")
	}
}

// 4. 热重载成功:同进程换版,依赖者重新装配看到新版服务,代次与状态明示。
func TestReloaderReloadSuccess(t *testing.T) {
	app := newApp(t)
	r, err := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{})
	if err != nil {
		t.Fatalf("NewReloader 失败: %v", err)
	}
	f1, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil))
	if err != nil {
		t.Fatalf("Mount 失败: %v", err)
	}
	var consumerSeen []string
	consumer, err := app.Plugin(contract.Func("consumer", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		v, err := ctx.Service("dev-svc")
		if err != nil {
			return nil, err
		}
		consumerSeen = append(consumerSeen, v.(string))
		return nil, nil
	}).WithInject("dev-svc"), contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 consumer 失败: %v", err)
	}
	if consumer.State() != contract.Active || len(consumerSeen) != 1 || consumerSeen[0] != "dev@0.1.0" {
		t.Fatalf("consumer 应看到 v1: %v %s", consumerSeen, consumer.State())
	}

	rep, err := r.Reload(context.Background(), reloadManifest("0.2.0", nil))
	if err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if rep.Generation != 2 || rep.FiberID == f1.ID() || rep.StatePreserved {
		t.Fatalf("重载报告不正确: %+v", rep)
	}
	if f1.State() != contract.Disposed {
		t.Fatalf("旧 fiber 应 disposed,实际 %s", f1.State())
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("服务应为新版,实际 %q", got)
	}
	if consumer.State() != contract.Active || consumerSeen[len(consumerSeen)-1] != "dev@0.2.0" {
		t.Fatalf("consumer 应重新装配并看到新版: %v %s", consumerSeen, consumer.State())
	}
	st, ok := r.Status("dev")
	if !ok || !st.Mounted || st.Version != "0.2.0" || st.Generation != 2 || st.LastError != "" {
		t.Fatalf("状态应明示新版: %+v ok=%v", st, ok)
	}
}

// 5. 热重载失败回滚:新版 Apply 失败 → 旧版重新装配恢复,错误明示阶段与回滚。
func TestReloaderReloadFailureRollsBack(t *testing.T) {
	app := newApp(t)
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{})
	if _, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil)); err != nil {
		t.Fatalf("Mount 失败: %v", err)
	}

	_, err := r.Reload(context.Background(), reloadManifest("0.2.0", map[string]any{"fail": true}))
	var re *assemble.ReloadError
	if !errors.As(err, &re) {
		t.Fatalf("应返回 ReloadError,实际 %v", err)
	}
	if !re.RolledBack || re.Stage != "ready" {
		t.Fatalf("应明示已回滚: %+v", re)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.1.0" {
		t.Fatalf("回滚后服务应恢复旧版,实际 %q", got)
	}
	st, _ := r.Status("dev")
	if !st.Mounted || st.Version != "0.1.0" || st.Generation != 1 || !strings.Contains(st.LastError, "回滚") {
		t.Fatalf("状态应明示旧版仍在跑且有失败记录: %+v", st)
	}

	// 修正后再次重载应成功,代次只按成功次数递增。
	rep, err := r.Reload(context.Background(), reloadManifest("0.2.0", nil))
	if err != nil || rep.Generation != 2 {
		t.Fatalf("修正后重载应成功: %+v err=%v", rep, err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("服务应为新版,实际 %q", got)
	}
}

// 6. lookup 失败(等价 TS 编译失败)发生在拆旧之前:旧 fiber 原样保留。
func TestReloaderLookupFailureKeepsOld(t *testing.T) {
	app := newApp(t)
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{})
	f1, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil))
	if err != nil {
		t.Fatalf("Mount 失败: %v", err)
	}
	_, err = r.Reload(context.Background(), reloadManifest("0.2.0", map[string]any{"lookupFail": true}))
	var re *assemble.ReloadError
	if !errors.As(err, &re) || re.Stage != "lookup" || re.RolledBack {
		t.Fatalf("应明示 lookup 阶段失败且无需回滚: %v", err)
	}
	st, _ := r.Status("dev")
	if st.FiberID != f1.ID() || f1.State() != contract.Active {
		t.Fatalf("旧 fiber 应原样保留: %+v %s", st, f1.State())
	}
}

// 7. 门禁拒绝:权限扩大无 consent、Gate 拒绝、caps/trust 冲突、未知 host
// 命名空间——四种都拒绝且旧版零影响;Gate 放行后扩大才生效。
func TestReloaderGateRefusals(t *testing.T) {
	app := newApp(t)
	allow := false
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{
		Gate: func(old, new *plugin.Manifest) error {
			if !allow {
				return fmt.Errorf("用户未同意")
			}
			return nil
		},
	})
	// Mount 时声明权限同样要过 Gate(不能用首次挂载绕过 consent)。
	withHost := reloadManifest("0.1.0", nil)
	withHost.Host = []string{"fs"}
	if _, err := r.Mount(context.Background(), withHost); err == nil {
		t.Fatalf("未同意时 Mount 声明权限应拒绝")
	}
	allow = true
	f1, err := r.Mount(context.Background(), withHost)
	if err != nil {
		t.Fatalf("同意后 Mount 应成功: %v", err)
	}
	allow = false

	cases := []struct {
		name   string
		mutate func(m *plugin.Manifest)
	}{
		{"host 扩大未同意", func(m *plugin.Manifest) { m.Host = []string{"fs", "shell"} }},
		{"caps 扩大未同意", func(m *plugin.Manifest) { m.Host = []string{"fs"}; m.Caps = []string{"fs.read"} }},
		{"trust 变化未同意", func(m *plugin.Manifest) { m.Host = []string{"fs"}; m.Trust = "verified" }},
		{"caps 与 trust 冲突", func(m *plugin.Manifest) { m.Host = []string{"fs"}; m.Caps = []string{"exec.shell"} }},
		{"未知 host 命名空间", func(m *plugin.Manifest) { m.Host = []string{"fs", "nope"} }},
	}
	for _, tc := range cases {
		next := reloadManifest("0.2.0", nil)
		tc.mutate(next)
		// caps/trust 冲突与未知命名空间即使 Gate 放行也必须拒绝:
		// 它们是校验层的事,consent 不能覆盖。
		if tc.name == "caps 与 trust 冲突" || tc.name == "未知 host 命名空间" {
			allow = true
		}
		_, err := r.Reload(context.Background(), next)
		allow = false
		var re *assemble.ReloadError
		if !errors.As(err, &re) || re.Stage != "gate" {
			t.Fatalf("%s: 应在 gate 阶段拒绝,实际 %v", tc.name, err)
		}
		st, _ := r.Status("dev")
		if st.FiberID != f1.ID() || f1.State() != contract.Active || svcValue(t, app, "dev-svc") != "dev@0.1.0" {
			t.Fatalf("%s: 拒绝后旧版应零影响: %+v", tc.name, st)
		}
	}

	// 同意后 host 扩大可以重载。
	allow = true
	next := reloadManifest("0.2.0", nil)
	next.Host = []string{"fs", "shell"}
	if _, err := r.Reload(context.Background(), next); err != nil {
		t.Fatalf("同意后扩大权限重载应成功: %v", err)
	}
}

// 8. 无 Gate 时权限不变可重载、扩大一律拒绝(fail-closed)。
func TestReloaderNoGateFailClosed(t *testing.T) {
	app := newApp(t)
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{})
	if _, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil)); err != nil {
		t.Fatalf("无权限 Mount 应成功: %v", err)
	}
	next := reloadManifest("0.2.0", nil)
	next.Host = []string{"shell"}
	if _, err := r.Reload(context.Background(), next); err == nil {
		t.Fatalf("无 Gate 时权限扩大应拒绝")
	}
	if _, err := r.Reload(context.Background(), reloadManifest("0.2.0", nil)); err != nil {
		t.Fatalf("权限不变重载应成功: %v", err)
	}
}

// statefulPlugin 实现 StateExporter/StateImporter:计数跨重载保留。
type statefulPlugin struct {
	id    string
	count int
}

func (p *statefulPlugin) Name() string              { return p.id }
func (p *statefulPlugin) Inject() contract.Inject   { return contract.Inject{} }
func (p *statefulPlugin) Provide() []string         { return []string{"dev-svc"} }
func (p *statefulPlugin) Config() *schema.Schema    { return nil }
func (p *statefulPlugin) ExportState() (any, error) { return p.count, nil }
func (p *statefulPlugin) ImportState(state any) error {
	n, ok := state.(int)
	if !ok {
		return fmt.Errorf("状态类型不对: %T", state)
	}
	p.count = n
	return nil
}
func (p *statefulPlugin) Apply(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
	p.count++
	_, err := ctx.Provide("dev-svc", fmt.Sprintf("count=%d", p.count))
	return nil, err
}

// 9. 状态保留:实现可选接口时计数跨重载延续,报告明示 StatePreserved。
func TestReloaderStatePreserved(t *testing.T) {
	app := newApp(t)
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		return &statefulPlugin{id: m.ID}, nil
	}
	r, _ := assemble.NewReloader(app, lookup, assemble.ReloadOptions{})
	if _, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil)); err != nil {
		t.Fatalf("Mount 失败: %v", err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "count=1" {
		t.Fatalf("首次装配计数应为 1,实际 %q", got)
	}
	rep, err := r.Reload(context.Background(), reloadManifest("0.2.0", nil))
	if err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if !rep.StatePreserved {
		t.Fatalf("报告应明示状态已保留: %+v", rep)
	}
	if got := svcValue(t, app, "dev-svc"); got != "count=2" {
		t.Fatalf("计数应跨重载延续到 2(重置会回到 1),实际 %q", got)
	}
}

// 10. Broker 同步:授权跟随生效版本——扩大授予、缩小到零撤销、回滚恢复旧授权。
func TestReloaderBrokerSync(t *testing.T) {
	app := newApp(t)
	broker := caps.NewBroker(nil)
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{
		Gate:   func(old, new *plugin.Manifest) error { return nil },
		Broker: broker,
	})
	has := func(spec string) bool {
		c, err := caps.Parse(spec)
		if err != nil {
			t.Fatalf("caps 解析失败: %v", err)
		}
		return broker.Has("dev", c, "")
	}
	v1 := reloadManifest("0.1.0", nil)
	v1.Caps = []string{"fs.read"}
	if _, err := r.Mount(context.Background(), v1); err != nil {
		t.Fatalf("Mount 失败: %v", err)
	}
	if !has("fs.read") {
		t.Fatalf("挂载后应授予 fs.read")
	}

	v2 := reloadManifest("0.2.0", nil) // caps 缩小到零
	if _, err := r.Reload(context.Background(), v2); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if has("fs.read") {
		t.Fatalf("caps 缩小到零后旧授权应撤销")
	}

	v3 := reloadManifest("0.3.0", map[string]any{"fail": true})
	v3.Caps = []string{"fs.read"}
	if _, err := r.Reload(context.Background(), v3); err == nil {
		t.Fatalf("新版装配失败应报错")
	}
	if has("fs.read") {
		t.Fatalf("回滚到无 caps 的旧版后,不应残留新版授权")
	}

	if err := r.Dispose(context.Background(), "dev"); err != nil {
		t.Fatalf("Dispose 失败: %v", err)
	}
	if _, ok := r.Status("dev"); ok {
		t.Fatalf("Dispose 后不应再受管")
	}
	if got := svcValue(t, app, "dev-svc"); got != "" {
		t.Fatalf("Dispose 后服务应下线,实际 %q", got)
	}
}

// 11. Adopt 接管已挂载 fiber 后可热重载;未受管 Reload / 重复 Mount 报错。
func TestReloaderAdoptAndErrors(t *testing.T) {
	app := newApp(t)
	r, _ := assemble.NewReloader(app, versionedLookup, assemble.ReloadOptions{})
	if _, err := r.Reload(context.Background(), reloadManifest("0.1.0", nil)); err == nil {
		t.Fatalf("未受管插件 Reload 应报错")
	}
	p, err := versionedLookup(reloadManifest("0.1.0", nil))
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	f, err := app.Plugin(p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载失败: %v", err)
	}
	if err := r.Adopt(reloadManifest("0.1.0", nil), f); err != nil {
		t.Fatalf("Adopt 失败: %v", err)
	}
	if err := r.Adopt(reloadManifest("0.1.0", nil), f); err == nil {
		t.Fatalf("重复 Adopt 应报错")
	}
	if _, err := r.Mount(context.Background(), reloadManifest("0.1.0", nil)); err == nil {
		t.Fatalf("已受管插件 Mount 应报错")
	}
	rep, err := r.Reload(context.Background(), reloadManifest("0.2.0", nil))
	if err != nil || rep.Generation != 2 {
		t.Fatalf("Adopt 后 Reload 应成功: %+v err=%v", rep, err)
	}
	if got := svcValue(t, app, "dev-svc"); got != "dev@0.2.0" {
		t.Fatalf("服务应为新版,实际 %q", got)
	}
	// provide 变化在报告里明示。
	next := reloadManifest("0.3.0", nil)
	next.Provide = []string{"dev-svc", "extra-svc"}
	rep, err = r.Reload(context.Background(), next)
	if err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if len(rep.AddedServices) != 1 || rep.AddedServices[0] != "extra-svc" || len(rep.RemovedServices) != 0 {
		t.Fatalf("provide 变化应明示: %+v", rep)
	}
}
