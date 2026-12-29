package assemble

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 本文件是开发模式热重载管理器(experimental,见 docs/kernel-contract.md §3):
// 插件变更后在同一宿主进程内重装配,不重启宿主。它只做装配层的事——
// 门禁、拆旧装新、失败回滚、状态明示;文件监听由宿主负责(变更时调用 Reload),
// 本层不引入 watcher 依赖,也不认识任何业务概念。
//
// 状态语义(默认重置):重载 = 卸载旧 fiber + 挂载新 fiber。插件的内存状态、
// 监听器、effect 全部清掉,新版 Apply 从零开始;依赖它的插件会先 pending、
// 新版提供服务后再重新 Apply(它们的状态同样重置)。持久化状态
// (ctx.store / 磁盘 / session 事件)不随重载清除,由插件自己负责迁移。
// 需要保留内存状态的插件可实现 StateExporter/StateImporter 可选接口
// (见下),管理器在拆旧前导出、装新前导入,并在报告里明示是否保留。
//
// 门禁语义(不绕过):重载走与安装/装配相同的校验——清单形状与 host
// 命名空间词表(plugin.Validate)、caps 与 trust 相容性(checkManifestCaps,
// 与 GrantManifests 同源)。权限面(caps/host/hostMethods/ui.capabilities)相对旧版
// 扩大、或 trust 变化,视为需要重新 consent:宿主注入的 Gate 必须放行;
// 未注入 Gate 时一律拒绝(fail-closed),与 install consent
// 「声明权限需 -yes」同口径——已同意过的权限不变/缩小才免重新同意。

// Gate 是宿主注入的 consent 检查:old 为当前生效清单,new 为待装清单。
// 返回 error 即拒绝本次重载(旧版原样保留)。宿主在此实现自己的同意流程
// (交互确认、-yes 标志、开发模式白名单等);管理器不替宿主做同意决定。
type Gate func(old, new *plugin.Manifest) error

// StateExporter 是可选的状态保留接口:旧版插件实现它时,管理器在拆旧前
// 导出状态。导出失败则中止重载、旧版原样保留——宁可不重载,也不能
// 把状态弄丢了还装新版。
type StateExporter interface {
	ExportState() (any, error)
}

// StateImporter 是可选的状态保留接口:新版插件实现它时,管理器在挂载前
// 把旧版导出的状态导入(Apply 里即可读到)。导入失败视为新版装配失败,
// 触发回滚旧版。只实现一侧时不保留状态,报告 StatePreserved=false 明示。
type StateImporter interface {
	ImportState(state any) error
}

// ReloadOptions 控制 Reloader 的门禁与授权接线。
type ReloadOptions struct {
	// Gate 是 consent 检查注入点;为 nil 时权限扩大/trust 变化一律拒绝。
	Gate Gate
	// Broker 非 nil 时,管理器负责把 caps 授权同步到当前生效版本:
	// 装新成功授予新版 caps(缩小到零则撤销),回滚成功恢复旧版 caps。
	// 为 nil 时授权表由宿主自己维护,管理器只做门禁校验不授予。
	Broker *caps.Broker
}

// ReloadReport 是一次成功重载的结果。
type ReloadReport struct {
	ID              string
	Generation      int      // 该插件经管理器装配的代次(首次挂载为 1,每次成功重载 +1)
	FiberID         string   // 新 fiber 的 id
	StatePreserved  bool     // 是否经 StateExporter/StateImporter 保留了内存状态
	AddedServices   []string // 新版新增 provide 的服务
	RemovedServices []string // 新版不再 provide 的服务(依赖者将保持 pending,宿主应明示)
}

// ReloadError 是一次失败重载的明示:失败在哪一步、旧版是否已恢复。
type ReloadError struct {
	ID            string
	Stage         string // gate / lookup / state-export / state-import / mount / ready / rollback
	Cause         error
	RolledBack    bool  // 旧版是否已重新装配并就绪
	RollbackCause error // 回滚本身失败时的原因;此时插件处于未挂载状态
}

func (e *ReloadError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "assemble: 插件 %s 热重载失败(阶段 %s): %v", e.ID, e.Stage, e.Cause)
	switch {
	case e.RolledBack:
		b.WriteString(";旧版已回滚并恢复运行")
	case e.RollbackCause != nil:
		fmt.Fprintf(&b, ";旧版回滚也失败,插件当前未挂载: %v", e.RollbackCause)
	default:
		b.WriteString(";旧版未受影响")
	}
	return b.String()
}

func (e *ReloadError) Unwrap() error { return e.Cause }

// ReloaderStatus 是一个受管插件的明示状态。
type ReloaderStatus struct {
	ID         string
	Version    string // 当前生效清单的版本(重载失败不更新,失败原因看 LastError)
	Generation int
	Mounted    bool
	FiberID    string
	State      string // 未挂载时为 "not-mounted",否则为 fiber 状态
	LastError  string // 最近一次重载失败的明示;成功后清空
}

type reloadEntry struct {
	manifest   *plugin.Manifest
	plugin     contract.Plugin // 当前实例;Adopt 接管时可能为 nil(状态导出不可用)
	fiber      contract.Fiber
	generation int
	lastError  string
}

// Reloader 管理一组插件的挂载与热重载。并发安全:挂载/重载/卸载串行执行,
// 避免两个重载交叉拆装同一个插件。
type Reloader struct {
	app    *kernel.App
	lookup Lookup
	opts   ReloadOptions

	mu      sync.Mutex
	entries map[string]*reloadEntry
}

// NewReloader 创建热重载管理器。lookup 与 assemble.UpLazy 共用同一形态
// (loader.Lookup 可直接传入):TS 插件重载时 lookup 会重新编译源码,
// 编译失败发生在拆旧之前,旧版不受影响。
func NewReloader(app *kernel.App, lookup Lookup, opts ReloadOptions) (*Reloader, error) {
	if app == nil {
		return nil, fmt.Errorf("assemble: Reloader 的 app 不能为 nil")
	}
	if lookup == nil {
		return nil, fmt.Errorf("assemble: Reloader 需要 Lookup")
	}
	return &Reloader{app: app, lookup: lookup, opts: opts, entries: map[string]*reloadEntry{}}, nil
}

// Mount 首次挂载一个受管插件。门禁与重载相同(以空清单为旧版:
// 声明了权限就需要 Gate 放行),避免「首次挂载」成为绕过 consent 的后门。
// 宿主已在安装期完成 consent 时,注入一个直接放行的 Gate 即可明示这一点。
func (r *Reloader) Mount(ctx context.Context, m *plugin.Manifest) (contract.Fiber, error) {
	if m == nil {
		return nil, fmt.Errorf("assemble: 清单不能为 nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[m.ID]; ok {
		return nil, fmt.Errorf("assemble: 插件 %q 已受管,变更请走 Reload", m.ID)
	}
	if err := checkReloadGate(&plugin.Manifest{ID: m.ID}, m, r.opts.Gate); err != nil {
		return nil, &ReloadError{ID: m.ID, Stage: "gate", Cause: err}
	}
	p, f, err := r.mountLocked(ctx, m)
	if err != nil {
		return nil, err
	}
	r.entries[m.ID] = &reloadEntry{manifest: m, plugin: p, fiber: f, generation: 1}
	return f, nil
}

// Adopt 接管一个已由 UpLazy/Ensure 等路径挂载的 fiber,使其可经 Reload 热重载。
// 插件实例对象不在管理器手里,状态导出(StateExporter)对接管的旧版不可用,
// 首次重载按重置语义走并在报告里明示 StatePreserved=false。
func (r *Reloader) Adopt(m *plugin.Manifest, f contract.Fiber) error {
	if m == nil || f == nil {
		return fmt.Errorf("assemble: Adopt 需要清单与 fiber")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[m.ID]; ok {
		return fmt.Errorf("assemble: 插件 %q 已受管", m.ID)
	}
	r.entries[m.ID] = &reloadEntry{manifest: m, fiber: f, generation: 1}
	return nil
}

// Reload 把受管插件换成新清单并重装配,不重启宿主。
//
// 顺序是语义的一部分:先门禁、再 lookup 构造新版(含 TS 编译)、再导出状态,
// 这三步失败时旧版原样保留;之后才拆旧装新。装新或就绪失败时自动回滚:
// 按旧清单重新构造并挂载旧版,报告/错误里明示回滚结果。回滚也失败时
// 插件处于未挂载状态,Status 明示,宿主可修正后再次 Reload(此时以
// 最后生效清单为旧版重新走完整流程)。
func (r *Reloader) Reload(ctx context.Context, m *plugin.Manifest) (ReloadReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil {
		return ReloadReport{}, fmt.Errorf("assemble: 新清单不能为 nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[m.ID]
	if !ok {
		return ReloadReport{}, fmt.Errorf("assemble: 插件 %q 未受管,先 Mount 或 Adopt", m.ID)
	}
	fail := func(stage string, cause error) (ReloadReport, error) {
		re := &ReloadError{ID: m.ID, Stage: stage, Cause: cause}
		e.lastError = re.Error()
		return ReloadReport{}, re
	}

	// 1. 门禁:校验与 consent 都在拆旧之前,拒绝时旧版零影响。
	if err := checkReloadGate(e.manifest, m, r.opts.Gate); err != nil {
		return fail("gate", err)
	}
	// 2. 构造新版:lookup 失败(含 TS 编译错误)同样不碰旧版。
	newPlugin, err := r.lookup(m)
	if err != nil {
		return fail("lookup", fmt.Errorf("解析新版实现失败: %w", err))
	}
	// 3. 状态导出:失败中止,旧版保留。
	var state any
	preserved := false
	if exporter, ok := e.plugin.(StateExporter); ok && e.plugin != nil {
		if importer, ok := newPlugin.(StateImporter); ok {
			state, err = exporter.ExportState()
			if err != nil {
				return fail("state-export", fmt.Errorf("导出旧版状态失败: %w", err))
			}
			if err := importer.ImportState(state); err != nil {
				return fail("state-import", fmt.Errorf("导入状态到新版失败: %w", err))
			}
			preserved = true
		}
	}

	// 4. 拆旧装新。先授予新版 caps:Apply 期间的 caps 门禁调用要能通过,
	// 与启动装配「先 GrantManifests 再 Up」的顺序一致。
	oldManifest, oldFiber := e.manifest, e.fiber
	if oldFiber != nil && oldFiber.State() != contract.Disposed {
		if err := oldFiber.Dispose(ctx); err != nil {
			// 卸载报错不等于没卸载;继续装新,错误记进 LastError 明示,
			// 不能因为旧版清理不干净就把插件留在半死状态。
			e.lastError = fmt.Sprintf("assemble: 重载时卸载旧版 %q 报错(继续装新): %v", m.ID, err)
		}
	}
	e.fiber = nil
	newFiber, mountErr := r.mountPluginLocked(ctx, m, newPlugin)
	if mountErr == nil {
		e.manifest, e.plugin, e.fiber = m, newPlugin, newFiber
		e.generation++
		e.lastError = ""
		return ReloadReport{
			ID: m.ID, Generation: e.generation, FiberID: newFiber.ID(),
			StatePreserved:  preserved,
			AddedServices:   diffServices(oldManifest.Provide, m.Provide),
			RemovedServices: diffServices(m.Provide, oldManifest.Provide),
		}, nil
	}

	// 5. 回滚:按旧清单重新构造旧版(新实例,状态重置——回滚不承诺恢复
	// 拆旧前的内存状态,这一点在文档里明示)。
	stage := "mount"
	if errors.Is(mountErr, errNotReady) {
		stage = "ready"
	}
	re := &ReloadError{ID: m.ID, Stage: stage, Cause: mountErr}
	oldPlugin, lookupErr := r.lookup(oldManifest)
	if lookupErr == nil {
		var oldFiber2 contract.Fiber
		oldFiber2, lookupErr = r.mountPluginLocked(ctx, oldManifest, oldPlugin)
		if lookupErr == nil {
			e.plugin, e.fiber = oldPlugin, oldFiber2
			re.RolledBack = true
		}
	}
	if !re.RolledBack {
		re.RollbackCause = lookupErr
		e.plugin, e.fiber = nil, nil
		// 授权表与实际运行版本对齐:没有在跑的版本就不留授权。
		r.syncBrokerLocked(m.ID, nil)
	}
	e.lastError = re.Error()
	return ReloadReport{}, re
}

// SetBroker 在运行期接上/换掉 caps 授权表:broker 所在插件
// (caps-static)可能懒激活后才挂载,宿主在每次动态激活前现取
// 现接。nil 表示解除,之后只做门禁不授予。
func (r *Reloader) SetBroker(b *caps.Broker) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Broker = b
}

// Dispose 卸载一个受管插件并解除管理;同时撤销其 caps 授权(若接了 Broker)。
func (r *Reloader) Dispose(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return fmt.Errorf("assemble: 插件 %q 未受管", id)
	}
	delete(r.entries, id)
	r.syncBrokerLocked(id, nil)
	if e.fiber == nil || e.fiber.State() == contract.Disposed {
		return nil
	}
	return e.fiber.Dispose(ctx)
}

// Status 返回单个受管插件的状态;未受管时 ok=false。
func (r *Reloader) Status(id string) (ReloaderStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return ReloaderStatus{}, false
	}
	return statusOf(id, e), true
}

// Statuses 返回全部受管插件的状态(按 id 排序)。
func (r *Reloader) Statuses() []ReloaderStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.entries))
	for id := range r.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ReloaderStatus, 0, len(ids))
	for _, id := range ids {
		out = append(out, statusOf(id, r.entries[id]))
	}
	return out
}

func statusOf(id string, e *reloadEntry) ReloaderStatus {
	st := ReloaderStatus{
		ID: id, Version: e.manifest.Version, Generation: e.generation,
		State: "not-mounted", LastError: e.lastError,
	}
	if e.fiber != nil && e.fiber.State() != contract.Disposed {
		st.Mounted = true
		st.FiberID = e.fiber.ID()
		st.State = e.fiber.State().String()
	}
	return st
}

var errNotReady = errors.New("未就绪")

// mountLocked 构造并挂载一个插件(Mount 用;Reload 已提前构造新版)。
func (r *Reloader) mountLocked(ctx context.Context, m *plugin.Manifest) (contract.Plugin, contract.Fiber, error) {
	p, err := r.lookup(m)
	if err != nil {
		return nil, nil, &ReloadError{ID: m.ID, Stage: "lookup", Cause: fmt.Errorf("解析实现失败: %w", err)}
	}
	f, err := r.mountPluginLocked(ctx, m, p)
	if err != nil {
		stage := "mount"
		if errors.Is(err, errNotReady) {
			stage = "ready"
		}
		return nil, nil, &ReloadError{ID: m.ID, Stage: stage, Cause: err}
	}
	return p, f, nil
}

// mountPluginLocked 同步授权后挂载并等待就绪;失败时清掉半成品 fiber
// 并把授权同步回「无版本在跑」(调用方回滚成功时会再同步旧版)。
func (r *Reloader) mountPluginLocked(ctx context.Context, m *plugin.Manifest, p contract.Plugin) (contract.Fiber, error) {
	r.syncBrokerLocked(m.ID, m)
	f, err := r.app.Plugin(p, contract.NewConfig(m.Config))
	if err != nil {
		r.syncBrokerLocked(m.ID, nil)
		return nil, fmt.Errorf("挂载失败: %w", err)
	}
	rctx, cancel := context.WithTimeout(ctx, readyTimeout)
	readyErr := f.Ready(rctx)
	cancel()
	if readyErr != nil {
		state := f.State()
		_ = f.Dispose(context.Background())
		r.syncBrokerLocked(m.ID, nil)
		return nil, fmt.Errorf("%w(状态 %s): %w", errNotReady, state, readyErr)
	}
	if err := verifyProvidedVersions(r.app, m); err != nil {
		_ = f.Dispose(context.Background())
		r.syncBrokerLocked(m.ID, nil)
		return nil, err
	}
	return f, nil
}

// syncBrokerLocked 把授权表对齐到 m(nil 表示无版本在跑,撤销授权)。
// GrantManifests 跳过零 caps 清单,所以缩小到零必须显式 Revoke,
// 否则旧授权会残留给已经不声明能力的版本。
func (r *Reloader) syncBrokerLocked(id string, m *plugin.Manifest) {
	if r.opts.Broker == nil {
		return
	}
	if m == nil || len(m.Caps) == 0 {
		r.opts.Broker.Revoke(id)
		return
	}
	// 门禁已校验 caps/trust,这里失败只可能是词表漂移;授权表保持旧值
	// 比半授予更安全,错误经 caps-gate 的拒绝审计自然暴露。
	_ = GrantManifests(r.opts.Broker, []*plugin.Manifest{m})
}

// checkReloadGate 是重载/换清单共用的门禁:清单校验、caps/trust 相容性、
// 权限扩大与 trust 变化的 consent。old 为空清单时(Mount)任何权限声明
// 都算扩大。校验顺序与安装路径一致:先形状与词表,再授权相容性,最后 consent。
func checkReloadGate(old, new *plugin.Manifest, gate Gate) error {
	if new.Disabled {
		return fmt.Errorf("assemble: 插件 %q 的新清单是 disabled;停用请走卸载,不要用重载表达", new.ID)
	}
	if err := plugin.Validate(new); err != nil {
		return fmt.Errorf("assemble: 新清单校验失败: %w", err)
	}
	if err := checkManifestCaps(new); err != nil {
		return err
	}
	expanded := permissionExpansion(old, new)
	if len(expanded) == 0 && old.Trust == new.Trust {
		// 权限未扩大且 trust 未变:安装期 consent 仍然覆盖,不重复打扰。
		// 宿主注入了 Gate 时仍调用——它可能有自己的额外策略。
		if gate == nil {
			return nil
		}
		if err := gate(old, new); err != nil {
			return fmt.Errorf("assemble: consent 检查拒绝插件 %q: %w", new.ID, err)
		}
		return nil
	}
	if gate == nil {
		return fmt.Errorf("assemble: 插件 %q 重载扩大了权限(%s)或改变了 trust(%q → %q),需要 consent;未注入 Gate 时一律拒绝",
			new.ID, strings.Join(expanded, ", "), old.Trust, new.Trust)
	}
	if err := gate(old, new); err != nil {
		return fmt.Errorf("assemble: consent 检查拒绝插件 %q: %w", new.ID, err)
	}
	return nil
}

// permissionExpansion 列出新版相对旧版新增的权限面(caps/host/hostMethods/ui.capabilities/command/waterfall/emit)。
// 比较是保守的字符串集合差:caps 带目标收窄(如 fs.read:/a → fs.read:/b)
// 也算扩大——宁可多问一次 consent,不能静默放宽。host 的 "*" 覆盖全部命名空间。
func permissionExpansion(old, new *plugin.Manifest) []string {
	var out []string
	add := func(kind string, oldSet, newSet []string) {
		have := make(map[string]bool, len(oldSet))
		for _, s := range oldSet {
			have[s] = true
		}
		if kind == "host" && have["*"] {
			return
		}
		for _, s := range newSet {
			if !have[s] {
				out = append(out, kind+":"+s)
			}
		}
	}
	add("caps", old.Caps, new.Caps)
	add("host", old.Host, new.Host)
	add("hostMethods", old.HostMethods, new.HostMethods)
	add("ui", old.UICapabilities(), new.UICapabilities())
	add("command", SurfaceOf(old).Commands, SurfaceOf(new).Commands)
	add("waterfall", SurfaceOf(old).Waterfalls, SurfaceOf(new).Waterfalls)
	add("emit", SurfaceOf(old).Emits, SurfaceOf(new).Emits)
	// UI 运行时标识变化(含旧版无 ui 段→新版带 ui 段)同 Surface
	// 口径算扩大:同名能力在新运行时下权力不同,须重新 consent。
	if rt := SurfaceOf(new).UIRuntime; rt != "" && rt != SurfaceOf(old).UIRuntime {
		out = append(out, "ui-runtime:"+rt)
	}
	sort.Strings(out)
	return out
}

func diffServices(from, to []string) []string {
	have := make(map[string]bool, len(from))
	for _, s := range from {
		have[s] = true
	}
	var out []string
	for _, s := range to {
		if !have[s] {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
