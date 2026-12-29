package assemble

// 本文件是「agent 生成的插件动态生效」的装配层入口(批 G1):
// 运行中的宿主进程收到激活请求后,在同一进程内把扫描层里的插件
// 目录校验、consent 门禁、增量装配(新插件 Mount、已装配插件
// Reload、未挂载懒插件换清单后 Ensure),工具下一轮对话可见,
// 不需要重启机器人进程。
//
// 分工与红线:
//   - 本层只做装配机制:落点判定复用 plugin.Placement,清单/caps
//     门禁与启动装配同源(checkReloadGate/Plan),不认识业务;
//   - consent 决定不在本层:宿主注入 ConsentChecker(批 G2 的
//     持久化记录),未注入时权限面扩大一律 pending(fail-closed),
//     agent 不能自己批准自己的新插件权限;
//   - 事件只做通知:激活成功/待同意经请求携带的 Notify 发 bus
//     主题供桌面重扫,门禁在 Activate 方法里,不走事件;
//   - 持久化靠落点本身:插件目录在五级扫描层内,重启时宿主经
//     ADA_RPC_PLUGIN_DIRS 重新发现(MergeScoped),动态≠临时。
//     机器人 preset 是全机器人共享的发布数据(rpc-release),
//     外部插件本就不写进 preset,这里也不写——写进去会污染所有
//     机器人且发布包重打即丢。等级决定重启后谁能看见:private
//     只给当前机器人,global 所有机器人,shared 编排名单,
//     workspace 跟随仓库。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_plugin"
)

// 激活结果状态。pending_* 不是错误:调用方应把原因转告用户,
// 不要在同一轮里反复重试。
const (
	ActivateStatusActivated         = "activated"          // 新插件已挂载
	ActivateStatusReloaded          = "reloaded"           // 已装配插件已换新版
	ActivateStatusPendingConsent    = "pending_consent"    // 权限面未同意,未装配
	ActivateStatusRejected          = "rejected"           // 用户已拒绝该权限面,未装配
	ActivateStatusPendingDependency = "pending_dependency" // 必需依赖缺失/冲突,未装配
	ActivateStatusUIOnly            = "ui_only"            // 纯 UI 插件,agent 侧无后端
)

// 激活通知主题(桌面重扫触发点,契约见 docs/plugin-authoring.md §5.2):
// 正文是 JSON ActivateNotice,attrs 带 plugin/status。
const (
	TopicPluginActivated      = "topic/plugin/activated"
	TopicPluginConsentPending = "topic/plugin/consent-pending"
)

// Surface 是一个插件的权限面:consent 比较与展示的统一口径,
// 与 install consent(声明任一权限需 -yes)及 Reloader Gate
// (相对旧版扩大需重新同意)同源,只是多带 assets 明细——
// 资产下载来源同样是权限,安装同意逐项展示它。
type Surface struct {
	Caps           []string       `json:"caps,omitempty"`
	Host           []string       `json:"host,omitempty"`
	HostMethods    []string       `json:"hostMethods,omitempty"`
	UICapabilities []string       `json:"uiCapabilities,omitempty"`
	Assets         []plugin.Asset `json:"assets,omitempty"`
	// Commands 是输入区指令贡献(command 槽位,批 2):此前该槽位
	// 只注册不渲染,声明无效果;接线后它是在用户输入区面板里
	// 新增一个可点入口并拿到当前会话回调,属权限面扩大——新增/
	// 改名指令都要重新 consent,agent 不能自己批准。条目形如
	// "<component>" 或 "<component>:<title>":<description>"
	// (引号定界防拼接碰撞;改标题或改说明都算变化,防借已
	// 同意指令换文案冒充内置指令)。
	Commands []string `json:"commands,omitempty"`
	// UIRuntime 是 UI 运行时标识(ada_plugin.UIRuntimeSurface,
	// 含 ui.apiVersion,批2):带 ui 段即有值。同名
	// ui.capabilities 在 ada_t 受限表达式与 ada_tsx 完整 JS 下
	// 权力不同,运行时标识变化(或旧记录缺失)算权限面扩大,
	// 触发重新 consent——不能拿旧运行时的同意覆盖新运行时。
	UIRuntime string `json:"uiRuntime,omitempty"`
	// Waterfalls/Emits 是 events 声明维度(下沉批0):waterfall
	// 改写/短路、emit 广播伪造都影响他人看到的事实,第三方
	// 新增任一事件都要重新 consent。内置可信件(preset/builtin
	// 来源)不走启动 gate 与动态激活 consent,口径见 consent.go
	// ApplyStartupGate——豁免的是同意流程,不是注册校验:
	// bridge 对一切 TS 插件校验注册事件在声明内。
	Waterfalls []string `json:"waterfalls,omitempty"`
	Emits      []string `json:"emits,omitempty"`
}

// SurfaceOf 从清单提取权限面(排序去重,比较与落盘都确定)。
func SurfaceOf(m *plugin.Manifest) Surface {
	if m == nil {
		return Surface{}
	}
	s := Surface{
		Caps:           sortedUnique(m.Caps),
		Host:           sortedUnique(m.Host),
		HostMethods:    sortedUnique(m.HostMethods),
		UICapabilities: sortedUnique(m.UICapabilities()),
	}
	if len(m.Assets) > 0 {
		s.Assets = append([]plugin.Asset(nil), m.Assets...)
		sort.Slice(s.Assets, func(i, j int) bool { return s.Assets[i].Name < s.Assets[j].Name })
	}
	for _, slot := range m.UISlots() {
		if slot.Slot != "command" {
			continue
		}
		entry := slot.Component
		title := strings.TrimSpace(slot.Title)
		desc := strings.TrimSpace(slot.Description)
		if title != "" || desc != "" {
			entry += fmt.Sprintf(":%q:%q", title, desc)
		}
		s.Commands = append(s.Commands, entry)
	}
	s.Commands = sortedUnique(s.Commands)
	if m.UI != nil {
		s.UIRuntime = ada_plugin.UIRuntimeSurface
	}
	if m.Events != nil {
		s.Waterfalls = sortedUnique(m.Events.Waterfall)
		s.Emits = sortedUnique(m.Events.Emit)
	}
	return s
}

// Empty 报告权限面为空:没有声明任何权限,按 install/Reloader
// 口径不需要 consent(纯工具骨架即此形态)。
func (s Surface) Empty() bool {
	return len(s.Caps)+len(s.Host)+len(s.HostMethods)+len(s.UICapabilities)+len(s.Assets)+len(s.Commands)+len(s.Waterfalls)+len(s.Emits) == 0 && s.UIRuntime == ""
}

// Expansion 列出 current 相对 baseline 新增的权限面条目
// (caps:/host:/hostMethods:/ui:/assets: 前缀)。比较保守:
// caps 目标收窄也算扩大,host 的 "*" 覆盖全部命名空间,
// hostMethods 通配覆盖其下精确名——宁可多问一次 consent。
func (s Surface) Expansion(baseline Surface) []string {
	var out []string
	add := func(kind string, have, want []string) {
		set := make(map[string]bool, len(have))
		for _, v := range have {
			set[v] = true
		}
		if kind == "host" && set["*"] {
			return
		}
		for _, v := range want {
			if set[v] {
				continue
			}
			if kind == "hostMethods" && hostMethodCovered(have, v) {
				continue
			}
			out = append(out, kind+":"+v)
		}
	}
	add("caps", baseline.Caps, s.Caps)
	add("host", baseline.Host, s.Host)
	add("hostMethods", baseline.HostMethods, s.HostMethods)
	add("ui", baseline.UICapabilities, s.UICapabilities)
	add("command", baseline.Commands, s.Commands)
	add("waterfall", baseline.Waterfalls, s.Waterfalls)
	add("emit", baseline.Emits, s.Emits)
	if s.UIRuntime != "" && s.UIRuntime != baseline.UIRuntime {
		out = append(out, "ui-runtime:"+s.UIRuntime)
	}
	haveAssets := make(map[string]plugin.Asset, len(baseline.Assets))
	for _, a := range baseline.Assets {
		haveAssets[a.Name] = a
	}
	for _, a := range s.Assets {
		if old, ok := haveAssets[a.Name]; !ok || old != a {
			out = append(out, "assets:"+a.Name)
		}
	}
	sort.Strings(out)
	return out
}

// Covers 报告 s 是否完整覆盖 other(权限不变/缩小判定)。
func (s Surface) Covers(other Surface) bool { return len(other.Expansion(s)) == 0 }

// Union 合并两个权限面(已同意记录与当前装配基线取并集)。
func (s Surface) Union(o Surface) Surface {
	out := Surface{
		Caps:           sortedUnique(append(append([]string(nil), s.Caps...), o.Caps...)),
		Host:           sortedUnique(append(append([]string(nil), s.Host...), o.Host...)),
		HostMethods:    sortedUnique(append(append([]string(nil), s.HostMethods...), o.HostMethods...)),
		UICapabilities: sortedUnique(append(append([]string(nil), s.UICapabilities...), o.UICapabilities...)),
		Commands:       sortedUnique(append(append([]string(nil), s.Commands...), o.Commands...)),
		Waterfalls:     sortedUnique(append(append([]string(nil), s.Waterfalls...), o.Waterfalls...)),
		Emits:          sortedUnique(append(append([]string(nil), s.Emits...), o.Emits...)),
		// 运行时标识不取并集:已同意面(o)的标识优先;只有基线
		// (s,当前装配旧版)有标识时用它。新版标识与两者都不同
		// 时 Expansion 仍报扩大,不会被并集静默覆盖。
		UIRuntime: o.UIRuntime,
	}
	if out.UIRuntime == "" {
		out.UIRuntime = s.UIRuntime
	}
	byName := map[string]plugin.Asset{}
	for _, a := range append(append([]plugin.Asset(nil), s.Assets...), o.Assets...) {
		byName[a.Name] = a
	}
	for _, a := range byName {
		out.Assets = append(out.Assets, a)
	}
	sort.Slice(out.Assets, func(i, j int) bool { return out.Assets[i].Name < out.Assets[j].Name })
	return out
}

func hostMethodCovered(declared []string, method string) bool {
	for _, d := range declared {
		if strings.HasSuffix(d, ".*") && strings.HasPrefix(method, strings.TrimSuffix(d, "*")) {
			return true
		}
	}
	return false
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string(nil), in...)
	sort.Strings(out)
	kept := out[:1]
	for _, v := range out[1:] {
		if v != kept[len(kept)-1] {
			kept = append(kept, v)
		}
	}
	return kept
}

// ConsentRequest 是激活时交给宿主 consent 检查的全部事实。
type ConsentRequest struct {
	Manifest  *plugin.Manifest // 待装清单(已降 trust)
	Dir       string           // 插件目录绝对路径
	Scope     plugin.Scope     // 落点等级
	Surface   Surface          // 待装权限面
	Baseline  Surface          // 已同意基线(当前装配版本;新插件为空)
	Expansion []string         // 相对基线扩大的条目
	Existing  bool             // 是否已有同 id 插件在装配集合里
}

// ConsentDecision 是 consent 检查结果。Allowed=false 时 Status
// 取 pending_consent / rejected,Message 给调用方转告用户。
type ConsentDecision struct {
	Allowed    bool
	Status     string
	Message    string
	RecordPath string // 待同意记录文件(桌面行内确认读它);无记录时为空
}

// ConsentChecker 由宿主注入:查持久化同意记录、必要时落盘
// 待同意请求。实现必须 fail-closed:读不到记录/记录损坏时
// 不得放行扩大了的权限面。
type ConsentChecker interface {
	CheckConsent(ctx context.Context, req ConsentRequest) (ConsentDecision, error)
}

// ActivateRequest 是一次激活请求:Dir 与 ID 二选一(ID 在扫描层里找)。
type ActivateRequest struct {
	Dir       string
	ID        string
	SessionID string
	// Notify 发 bus 通知(topic/plugin/*);nil 表示无桌面通道,
	// 激活照常完成,结果里明示通知未发。通知失败不回滚装配。
	Notify func(ctx context.Context, topic, text string, attrs map[string]string) error
}

// ActivateResult 是一次激活的结果(同时是 plugin.activate 的回包形状)。
type ActivateResult struct {
	Status       string   `json:"status"`
	PluginID     string   `json:"pluginId"`
	Name         string   `json:"name,omitempty"`
	Version      string   `json:"version,omitempty"`
	Dir          string   `json:"dir"`
	Scope        string   `json:"scope"`
	Generation   int      `json:"generation,omitempty"`
	FiberID      string   `json:"fiberId,omitempty"`
	Expansion    []string `json:"expansion,omitempty"`
	Surface      Surface  `json:"surface"`
	ConsentPath  string   `json:"consentPath,omitempty"`
	Problems     []string `json:"problems,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Notified     bool     `json:"notified"`
	PersistedVia string   `json:"persistedVia"`
	Message      string   `json:"message"`
}

// ActivateNotice 是 bus 通知正文(JSON)。
type ActivateNotice struct {
	PluginID    string   `json:"pluginId"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Dir         string   `json:"dir"`
	Scope       string   `json:"scope"`
	Status      string   `json:"status"`
	Generation  int      `json:"generation,omitempty"`
	Expansion   []string `json:"expansion,omitempty"`
	ConsentPath string   `json:"consentPath,omitempty"`
	SessionID   string   `json:"sessionId,omitempty"`
}

// ActivatorOptions 是 Activator 的接线。Manifests 是启动装配的
// 清单集合(含 disabled 与外部等级插件),激活后由 Activator
// 维护更新版,Manifests() 供 hello 现算。
type ActivatorOptions struct {
	Dirs      []plugin.ScopedDir
	Manifests []*plugin.Manifest
	Deferred  *Deferred
	Consent   ConsentChecker
	// UserDisabled 是用户停用集(桌面 prefs 注入):其中的插件
	// agent 不能自行启用,与 consent 禁用是两层,任一层都挡。
	UserDisabled map[string]bool
	Logf         func(format string, args ...any)
}

// approvedSurfaceChecker 是 ConsentChecker 的可选扩展:查已同意
// 权限面。启动 gate 禁用的插件基线只能算已同意面,不能算它
// 自己未被同意的当前面,否则 expansion 为空绕过 consent。
type approvedSurfaceChecker interface {
	ApprovedSurface(id, dir string) (Surface, bool, error)
}

// Activator 持有运行中装配的动态激活状态。并发安全:激活串行,
// 避免两个请求交叉拆装同一插件。
type Activator struct {
	app          *kernel.App
	lookup       Lookup
	dirs         []plugin.ScopedDir
	deferred     *Deferred
	consent      ConsentChecker
	userDisabled map[string]bool
	logf         func(format string, args ...any)
	reloader     *Reloader

	mu        sync.Mutex
	manifests []*plugin.Manifest
}

// NewActivator 创建动态激活器。lookup 与 UpLazy 共用同一形态。
func NewActivator(app *kernel.App, lookup Lookup, opts ActivatorOptions) (*Activator, error) {
	if app == nil {
		return nil, fmt.Errorf("assemble: Activator 的 app 不能为 nil")
	}
	if lookup == nil {
		return nil, fmt.Errorf("assemble: Activator 需要 Lookup")
	}
	a := &Activator{
		app: app, lookup: lookup, dirs: opts.Dirs,
		deferred: opts.Deferred, consent: opts.Consent, userDisabled: opts.UserDisabled, logf: opts.Logf,
		manifests: append([]*plugin.Manifest(nil), opts.Manifests...),
	}
	// Reloader 的 Gate 回到同一 consent 检查:激活入口已查过一遍,
	// 这里是第二道(拆旧之前),两道同源不能互相绕过。
	reloader, err := NewReloader(app, lookup, ReloadOptions{Gate: a.reloadGate})
	if err != nil {
		return nil, err
	}
	a.reloader = reloader
	return a, nil
}

// Manifests 返回当前清单集合副本(含动态激活的插件),供 hello 现算。
func (a *Activator) Manifests() []*plugin.Manifest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*plugin.Manifest(nil), a.manifests...)
}

func (a *Activator) logfOr(format string, args ...any) {
	if a.logf != nil {
		a.logf(format, args...)
	}
}

// reloadGate 是 Reloader 的 consent 门禁:相对旧版扩大时查
// 宿主 ConsentChecker;未注入时一律拒绝(fail-closed)。
// 调用时 Activator.mu 已持有(Activate 串行段内),这里只读
// 请求上下文里暂存的判定,不再取锁。
func (a *Activator) reloadGate(old, new *plugin.Manifest) error {
	expansion := SurfaceOf(new).Expansion(SurfaceOf(old))
	// trust 缺省即 third-party(Mount 的空旧清单 trust 为空):
	// 归一后比较,否则无权限新插件也会被误判「trust 变化」。
	trustOf := func(m *plugin.Manifest) string {
		if m.Trust == "" {
			return string(caps.TrustThirdParty)
		}
		return m.Trust
	}
	if len(expansion) == 0 && trustOf(old) == trustOf(new) {
		return nil
	}
	if a.consent == nil {
		return fmt.Errorf("插件 %q 扩大了权限(%s),需要用户同意;宿主未接 consent 记录,一律拒绝",
			new.ID, strings.Join(expansion, ", "))
	}
	// 入口 CheckConsent 已按同一扩张判定放行(记录里已同意),
	// 这里再查一遍记录:桌面在入口检查与拆旧之间改了决定时,
	// 以最新记录为准。
	scope, _ := plugin.Placement(new.Dir, a.dirs)
	dec, err := a.consent.CheckConsent(context.Background(), ConsentRequest{
		Manifest: new, Dir: new.Dir, Scope: scope,
		Surface: SurfaceOf(new), Baseline: SurfaceOf(old),
		Expansion: expansion, Existing: old.ID != "" && old.Version != "",
	})
	if err != nil {
		return err
	}
	if !dec.Allowed {
		return fmt.Errorf("插件 %q 的权限扩大未获同意(%s)", new.ID, strings.Join(expansion, ", "))
	}
	return nil
}

// Activate 执行一次动态激活:落点 → 清单 → 冲突/停用 → 计划 →
// consent → 装配(Mount/Reload/Ensure)→ 通知。校验类失败返回
// error(消息可操作);pending_* 与 rejected 返回结果不报错。
func (a *Activator) Activate(ctx context.Context, req ActivateRequest) (ActivateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	dir, err := a.resolveDir(req)
	if err != nil {
		return ActivateResult{}, err
	}
	scope, inLayer := plugin.Placement(dir, a.dirs)
	if !inLayer {
		return ActivateResult{}, fmt.Errorf(
			"插件目录 %s 不在五级扫描层内(%s),动态装配与重启都不会发现它;请把整个目录移到某一层扫描目录下(如项目层 <工作区>/.ada/plugins/<id>),或用 plugin_scaffold 按等级落点重新生成",
			dir, a.layerList())
	}
	m, err := plugin.Load(dir)
	if err != nil {
		return ActivateResult{}, fmt.Errorf("读取插件清单失败: %w", err)
	}
	plugin.ApplySourceTrust(m)
	if base := filepath.Base(dir); base != m.ID {
		// 层目录自身是单插件形态时目录名可以不是 id;其余形态
		// 目录名必须与 id 一致,否则重启扫描与动态装配会认错插件。
		if !a.isLayerRoot(dir) {
			return ActivateResult{}, fmt.Errorf("插件 id %q 与目录名 %q 不一致:请把目录改名为 %s 或修正 plugin.json 的 id", m.ID, base, m.ID)
		}
	}
	if m.Disabled {
		return ActivateResult{}, fmt.Errorf("插件 %q 的清单声明了 disabled:true;先去掉该字段再激活(停用请走插件列表,不要写进清单)", m.ID)
	}

	existing := a.findManifest(m.ID)
	baseline := Surface{}
	// 已同意面并入基线;启动 gate 因 consent 禁用的插件,基线
	// 只算已同意面(它自己的当前面未被同意,不能当基线)。
	approved, hasRecord := Surface{}, false
	if checker, ok := a.consent.(approvedSurfaceChecker); ok {
		var err error
		approved, hasRecord, err = checker.ApprovedSurface(m.ID, dir)
		if err != nil {
			return ActivateResult{}, fmt.Errorf("consent 检查失败: %w", err)
		}
	}
	if existing != nil {
		baseline = SurfaceOf(existing).Union(approved)
		if existing.Disabled {
			if a.userDisabled[m.ID] || !hasRecord {
				return ActivateResult{}, fmt.Errorf(
					"插件 %q 已被用户停用(插件列表/机器人覆盖),agent 不能自行重新启用;请让用户在插件列表里启用它", m.ID)
			}
			// consent 禁用:不报错,走下面的 consent 判定——
			// 已同意则装配,pending/rejected 返回对应状态。
			baseline = approved
		}
		if err := a.checkConflict(existing, m, dir, scope); err != nil {
			return ActivateResult{}, err
		}
	} else if hasRecord {
		baseline = approved
	}
	if m.Kind == "go" {
		return ActivateResult{}, fmt.Errorf(
			"插件 %q 是 Go 插件(kind=go):实现必须编译进宿主并注册 builtins,运行期不能动态装配;请改用 TS 插件或重编宿主", m.ID)
	}

	surface := SurfaceOf(m)
	expansion := surface.Expansion(baseline)
	result := ActivateResult{
		PluginID: m.ID, Name: m.Name, Version: m.Version,
		Dir: dir, Scope: string(scope), Surface: surface, Expansion: expansion,
		PersistedVia: persistedVia(scope, dir),
	}

	// 计划先行:依赖缺失/冲突时不进 consent——先让 agent 把
	// 提供者激活或改清单,不要拿一个装不上的插件去打扰用户同意。
	if m.Kind != "ui" {
		if problems := a.planProblems(m); len(problems) > 0 {
			result.Status = ActivateStatusPendingDependency
			result.Problems = problems
			result.Message = fmt.Sprintf(
				"插件 %s 暂不能装配(pending):%s。先激活提供者插件或修正 inject/provide 后再调 plugin_activate;本次未装配、未请求同意。",
				m.ID, strings.Join(problems, ";"))
			return result, nil
		}
	}

	// consent:权限面相对基线扩大才需要同意;不变/缩小免问
	// (与 Reloader Gate 同口径)。未注入检查器时扩大一律 pending。
	if len(expansion) > 0 {
		dec, err := a.checkConsent(ctx, ConsentRequest{
			Manifest: m, Dir: dir, Scope: scope, Surface: surface,
			Baseline: baseline, Expansion: expansion, Existing: existing != nil,
		})
		if err != nil {
			return ActivateResult{}, fmt.Errorf("consent 检查失败: %w", err)
		}
		result.ConsentPath = dec.RecordPath
		if !dec.Allowed {
			result.Status = dec.Status
			if result.Status == "" {
				result.Status = ActivateStatusPendingConsent
			}
			result.Message = dec.Message
			if result.Status == ActivateStatusPendingConsent {
				a.notify(ctx, req, TopicPluginConsentPending, &result)
			}
			return result, nil
		}
	}

	if m.Kind == "ui" {
		result.Status = ActivateStatusUIOnly
		result.Message = fmt.Sprintf(
			"插件 %s 是纯 UI 插件(kind=ui),agent 侧没有后端可装配;已登记激活,桌面收到激活通知后自动重扫,卡片出现在右侧信息栏(panel.right);通知未达时插件列表手动刷新或重启桌面也可。落点 %s 层,重启后仍会被发现。",
			m.ID, plugin.ScopeLabel(scope))
		a.notify(ctx, req, TopicPluginActivated, &result)
		return result, nil
	}

	// caps 授权表与当前运行版本对齐:broker 在 caps 服务里,
	// 每次激活现取(懒激活后才挂载的 caps-static 也能接上)。
	a.syncBroker()

	status, generation, fiberID, err := a.mount(ctx, m, existing)
	if err != nil {
		return ActivateResult{}, err
	}
	result.Status = status
	result.Generation = generation
	result.FiberID = fiberID
	a.remember(m, scope)
	if m.UI != nil {
		result.Warnings = append(result.Warnings,
			"带 ui 面板:agent 侧已装配,桌面收到激活通知(已发 "+TopicPluginActivated+")后自动重扫挂载面板;未出现时在插件列表手动刷新或重启桌面")
	}
	if len(m.Assets) > 0 {
		result.Warnings = append(result.Warnings,
			"声明了 assets:动态激活不触发资产下载/物化(与重启装配同口径),资产就绪仍走安装/宿主下载路径")
	}
	if len(m.Caps) > 0 && a.broker() == nil {
		result.Warnings = append(result.Warnings,
			"声明了 caps 但当前装配没有 caps 服务(caps-static 未启用):caps 授权未灌入,与重启装配同口径")
	}
	verb := "已激活"
	if status == ActivateStatusReloaded {
		verb = "已热重载到新版"
	}
	result.Message = fmt.Sprintf(
		"插件 %s@%s %s(%s 层,%s)。工具下一轮对话可见(不在直接暴露名单时经 tool_find/tool_exec 访问);重启机器人进程后仍在:%s。",
		m.ID, m.Version, verb, plugin.ScopeLabel(scope), dir, result.PersistedVia)
	a.notify(ctx, req, TopicPluginActivated, &result)
	a.logfOr("动态装配:插件 %s@%s %s(scope=%s generation=%d)", m.ID, m.Version, status, scope, generation)
	return result, nil
}

// checkConsent 无注入检查器时 fail-closed:扩大一律 pending。
func (a *Activator) checkConsent(ctx context.Context, req ConsentRequest) (ConsentDecision, error) {
	if a.consent == nil {
		return ConsentDecision{
			Status: ActivateStatusPendingConsent,
			Message: fmt.Sprintf(
				"插件 %s 声明了需要用户同意的权限(%s),本次未装配。agent 不能自己批准自己的新插件权限;请让用户在桌面插件列表里同意后再调 plugin_activate。",
				req.Manifest.ID, strings.Join(req.Expansion, ", ")),
		}, nil
	}
	return a.consent.CheckConsent(ctx, req)
}

// mount 按插件当前状态选装配路径,返回状态/代次/fiber。
func (a *Activator) mount(ctx context.Context, m, existing *plugin.Manifest) (string, int, string, error) {
	// 已受管(此前动态激活过):直接 Reload,失败回滚旧版。
	if _, ok := a.reloader.Status(m.ID); ok {
		rep, err := a.reloader.Reload(ctx, m)
		if err != nil {
			return "", 0, "", err
		}
		a.transferDeferred(m, rep.FiberID)
		return ActivateStatusReloaded, rep.Generation, rep.FiberID, nil
	}
	if existing != nil {
		// 已挂载(startup 或懒激活已 Ensure):Adopt 后 Reload。
		if fiber := a.mountedFiber(m.ID); fiber != nil {
			if err := a.reloader.Adopt(existing, fiber); err != nil {
				return "", 0, "", err
			}
			rep, err := a.reloader.Reload(ctx, m)
			if err != nil {
				return "", 0, "", err
			}
			a.transferDeferred(m, rep.FiberID)
			return ActivateStatusReloaded, rep.Generation, rep.FiberID, nil
		}
		// 未挂载的懒插件:换清单后 Ensure,再 Adopt 进 Reloader
		// 使后续变更走 Reload。activation 改成 startup 时清单
		// 仍按 on-demand 换(Deferred 只认 on-demand),挂载后
		// 由 Reloader 接管,重启后按新清单 activation 装配。
		if a.deferred != nil {
			if _, ok := a.deferred.Status(m.ID); ok {
				next := *m
				next.Activation = "on-demand"
				gate := func(old, new *plugin.Manifest) error { return a.reloadGate(old, new) }
				if err := a.deferred.ReplaceManifest(&next, gate); err != nil {
					return "", 0, "", err
				}
				fiber, err := a.deferred.Ensure(ctx, m.ID)
				if err != nil {
					return "", 0, "", fmt.Errorf("插件 %q 激活失败: %w", m.ID, err)
				}
				if err := a.reloader.Adopt(m, fiber); err != nil {
					return "", 0, "", err
				}
				a.transferDeferred(m, fiber.ID())
				return ActivateStatusActivated, 1, fiber.ID(), nil
			}
		}
	}
	// 新插件(或启动集合里有但没挂载的 startup 插件):首次挂载。
	fiber, err := a.reloader.Mount(ctx, m)
	if err != nil {
		return "", 0, "", err
	}
	a.transferDeferred(m, fiber.ID())
	return ActivateStatusActivated, 1, fiber.ID(), nil
}

// transferDeferred 把 Deferred 的记录对齐到动态装配后的清单与
// fiber:Ensure 不能再按旧清单重挂,空闲回收后按新清单重装。
// 新插件是 on-demand 时也登记进去,回收/再激活语义一致。
func (a *Activator) transferDeferred(m *plugin.Manifest, fiberID string) {
	if a.deferred == nil {
		return
	}
	var fiber contract.Fiber
	if f, ok := a.app.Fiber(fiberID); ok {
		fiber = f
	}
	a.deferred.Transfer(m, fiber)
}

// mountedFiber 从装配快照找插件当前 fiber;未挂载返回 nil。
func (a *Activator) mountedFiber(id string) contract.Fiber {
	for _, f := range a.app.Inspect().Fibers {
		if f.Plugin == id && f.State != contract.Disposed.String() {
			if fiber, ok := a.app.Fiber(f.ID); ok {
				return fiber
			}
		}
	}
	return nil
}

func (a *Activator) broker() *caps.Broker {
	if raw, ok := a.app.Root().TryService("caps"); ok {
		if b, ok := raw.(*caps.Broker); ok {
			return b
		}
	}
	return nil
}

func (a *Activator) syncBroker() {
	if b := a.broker(); b != nil {
		a.reloader.SetBroker(b)
	}
}

// planProblems 用候选清单集合跑 Plan,只报与本插件有关的问题:
// 无关的既有问题不应挡住一次增量装配(启动计划本就是绿的)。
func (a *Activator) planProblems(m *plugin.Manifest) []string {
	candidate := make([]*plugin.Manifest, 0, len(a.manifests)+1)
	replaced := false
	for _, old := range a.manifests {
		if old != nil && old.ID == m.ID {
			candidate = append(candidate, m)
			replaced = true
			continue
		}
		candidate = append(candidate, old)
	}
	if !replaced {
		candidate = append(candidate, m)
	}
	provides := map[string]bool{}
	for _, name := range m.Provide {
		provides[name] = true
	}
	// 已在运行中装配注册的服务视为有提供者:清单集合可能不含
	// 全部启动插件(宿主只传了外部集合时),不能误报 pending。
	registered := map[string]bool{}
	for _, svc := range a.app.Inspect().Services {
		registered[svc.Name] = true
	}
	var out []string
	for _, p := range Plan(candidate).Problems {
		if p.Kind == ProblemMissingProvider && p.Plugin == m.ID && registered[p.Service] {
			continue
		}
		switch {
		case p.Plugin == m.ID:
			out = append(out, p.String())
		case p.Kind == ProblemDuplicateProvider && provides[p.Service]:
			out = append(out, p.String())
		case p.Kind == ProblemCycle && strings.Contains(p.Plugin, m.ID):
			out = append(out, p.String())
		}
	}
	return out
}

// checkConflict 按五级等级裁决同 id 不同目录的激活:
// 内置永不被覆盖,低信任不能覆盖高信任(与 MergeScoped 同源)。
func (a *Activator) checkConflict(existing, m *plugin.Manifest, dir string, scope plugin.Scope) error {
	if existing.Dir != "" {
		if abs, err := filepath.Abs(existing.Dir); err == nil && abs == dir {
			return nil // 同一目录:换版重载
		}
	}
	curScope, ok := plugin.SourceScope(existing)
	if !ok {
		curScope = plugin.ScopeBuiltin
	}
	if win, reason := plugin.ChallengerWins(scope, curScope); !win {
		return fmt.Errorf(
			"插件 %q 已由 %s 层装配(%s),%s 层的同 id 目录不能覆盖它:%s。请换 id,或改装配中的那份目录",
			m.ID, plugin.ScopeLabel(curScope), existing.Dir, plugin.ScopeLabel(scope), reason)
	}
	return nil
}

func (a *Activator) findManifest(id string) *plugin.Manifest {
	for _, m := range a.manifests {
		if m != nil && m.ID == id {
			return m
		}
	}
	return nil
}

// remember 把激活后的清单记进集合并登记来源等级。
func (a *Activator) remember(m *plugin.Manifest, scope plugin.Scope) {
	plugin.RegisterSource(m, scope)
	for i, old := range a.manifests {
		if old != nil && old.ID == m.ID {
			a.manifests[i] = m
			return
		}
	}
	a.manifests = append(a.manifests, m)
}

// resolveDir 把请求解析成插件目录绝对路径:Dir 优先;
// 只给 ID 时在扫描层里找同名目录(直接子目录或分类孙目录)。
func (a *Activator) resolveDir(req ActivateRequest) (string, error) {
	if strings.TrimSpace(req.Dir) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(req.Dir))
		if err != nil {
			return "", fmt.Errorf("插件目录 %q 不合法: %w", req.Dir, err)
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			return "", fmt.Errorf("插件目录 %s 不存在:先用 plugin_scaffold 生成,或核对路径", abs)
		}
		return abs, nil
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return "", fmt.Errorf("plugin_activate 需要 dir(插件目录)或 id(插件 id)之一")
	}
	var found []string
	for _, sd := range a.dirs {
		for _, cand := range []string{
			filepath.Join(sd.Dir, id),
		} {
			if _, err := os.Stat(filepath.Join(cand, "plugin.json")); err == nil {
				if abs, err := filepath.Abs(cand); err == nil {
					found = append(found, abs)
				}
			}
		}
		// 分类孙目录:<层>/<分类>/<id>。
		entries, err := os.ReadDir(sd.Dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			cand := filepath.Join(sd.Dir, e.Name(), id)
			if _, err := os.Stat(filepath.Join(cand, "plugin.json")); err == nil {
				if abs, err := filepath.Abs(cand); err == nil {
					found = append(found, abs)
				}
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("扫描层里找不到插件 %q(%s):先用 plugin_scaffold 生成,或传 dir 指定目录", id, a.layerList())
	case 1:
		return found[0], nil
	default:
		sort.Strings(found)
		return "", fmt.Errorf("插件 %q 在多个扫描层都有(%s):请传 dir 指定要激活的那一份", id, strings.Join(found, ", "))
	}
}

func (a *Activator) isLayerRoot(dir string) bool {
	for _, sd := range a.dirs {
		if abs, err := filepath.Abs(sd.Dir); err == nil && abs == dir {
			return true
		}
	}
	return false
}

func (a *Activator) layerList() string {
	parts := make([]string, 0, len(a.dirs))
	for _, sd := range a.dirs {
		parts = append(parts, string(sd.Scope)+"="+sd.Dir)
	}
	if len(parts) == 0 {
		return "宿主未注入任何扫描层"
	}
	return strings.Join(parts, ", ")
}

// notify 发 bus 通知;失败只记警告不回滚(事件是通知不是门禁)。
func (a *Activator) notify(ctx context.Context, req ActivateRequest, topic string, result *ActivateResult) {
	if req.Notify == nil {
		result.Warnings = append(result.Warnings, "无桌面 bus 通道,激活通知未发;桌面插件列表手动刷新或重启桌面后可见")
		return
	}
	notice := ActivateNotice{
		PluginID: result.PluginID, Name: result.Name, Version: result.Version,
		Dir: result.Dir, Scope: result.Scope, Status: result.Status,
		Generation: result.Generation, Expansion: result.Expansion,
		ConsentPath: result.ConsentPath, SessionID: req.SessionID,
	}
	body, err := json.Marshal(notice)
	if err != nil {
		return
	}
	attrs := map[string]string{"plugin": result.PluginID, "status": result.Status}
	if err := req.Notify(ctx, topic, string(body), attrs); err != nil {
		result.Warnings = append(result.Warnings, "激活通知发布失败(不影响装配): "+err.Error())
		return
	}
	result.Notified = true
}

// persistedVia 说明重启后靠什么仍在:扫描层重新发现,不写 preset。
func persistedVia(scope plugin.Scope, dir string) string {
	return fmt.Sprintf("%s 层扫描目录 %s,重启时经 ADA_RPC_PLUGIN_DIRS 重新发现装配(不写共享 preset)", plugin.ScopeLabel(scope), dir)
}
