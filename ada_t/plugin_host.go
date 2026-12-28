package adat

// 插件宿主 API:清单校验 → 运行时装载 → 槽位视图 → 能力白名单/事件前缀。
//
// 设计取舍(见 docs/plugins.md):
//   - 插件是「一个组件包 + 一份 plugin.json」,组件名全局唯一;
//   - 插件只声明槽位与组件,尺寸/位置/主题由宿主决定;
//   - 插件能调的宿主服务由 capabilities 白名单限定(默认拒绝);
//   - 插件事件名自动加 plugin.<id>. 前缀,多插件不会串流;
//   - 安全边界在编译期(受限表达式/无 eval)+ 能力白名单,不是进程隔离。

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ap "github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t/internal/compile"
	"github.com/issueye/ada_t/internal/rt"
	"github.com/issueye/ada_t/plugin"
)

// PluginInfo 是插件摘要(与运行时记录同构)。
type PluginInfo = rt.PluginInfo

// PluginTrust 是宿主对插件的信任策略。
type PluginTrust struct {
	// RequireDigest 要求清单带摘要:旧清单是 sha256,新清单是 ui.digest。
	RequireDigest bool
	// RequirePrebuilt 拒绝源码目录,只接受 ui.manifest.json 预编译产物。
	RequirePrebuilt bool
	// RequireSignature 要求 plugin.sig.json 且验签通过(生产根使用)。
	RequireSignature bool
	// PublicKeys 是旧清单内嵌 signature 的公钥列表(兼容)。
	PublicKeys []ed25519.PublicKey
	// Keys 是新信封的 keyring:keyId → 公钥。
	Keys map[string]ed25519.PublicKey
	// Index 是安装索引(ada install 写出的 index.json)给出的信任结论:插件 id → 结论。
	//
	// 有它就优先采信:安装期已经验过签名,桌面没有发布者公钥也重验不了;
	// 未列出的插件仍走下面的 keyring/PublicKeys 规则(手工投放的开发模式)。
	Index map[string]TrustRecord
}

func (t PluginTrust) verify(pkg *compile.Package, m *plugin.Manifest) error {
	uiDigest := ""
	if pkg != nil && pkg.Artifact != nil {
		uiDigest = pkg.Artifact.Digest
	}
	if m.UI != nil {
		switch {
		case uiDigest != "":
			if m.UI.Digest != "" && m.UI.Digest != uiDigest {
				return fmt.Errorf("adat: 插件 %s 的 ui.digest 与产物不符(清单 %s,实际 %s)", m.ID, m.UI.Digest, uiDigest)
			}
			if m.UI.Digest == "" && (t.RequireDigest || t.RequireSignature) {
				return fmt.Errorf("adat: 插件 %s 缺少 ui.digest(信任策略要求)", m.ID)
			}
		default:
			if t.RequirePrebuilt || t.RequireSignature {
				return fmt.Errorf("adat: 插件 %s 只有源码、没有预编译产物(信任策略要求)", m.ID)
			}
		}
	}
	if m.SHA256 != "" {
		if pkg == nil || m.SHA256 != pkg.Digest() {
			return fmt.Errorf("adat: 插件 %s 的产物摘要与清单不符(清单 %s)", m.ID, m.SHA256)
		}
	}
	if t.RequireDigest {
		hasDigest := m.SHA256 != ""
		if uiDigest != "" && m.UI != nil && m.UI.Digest != "" && m.UI.Digest == uiDigest {
			hasDigest = true
		}
		if !hasDigest {
			return fmt.Errorf("adat: 插件 %s 缺少摘要(信任策略要求)", m.ID)
		}
	}
	// 安装索引优先:它是安装期验签的结论,桌面直接采信,不再要求 plugin.sig.json。
	// 摘要仍做一次交叉核对——索引与清单对同一份安装记录给出不同摘要,说明其一被改过。
	if rec, ok := t.Index[m.ID]; ok {
		if rec.Digest != "" && m.Digest != "" && rec.Digest != m.Digest {
			return fmt.Errorf("adat: 插件 %s 的清单摘要与安装索引不符(索引 %s,清单 %s)", m.ID, rec.Digest, m.Digest)
		}
		return nil
	}
	if t.RequireSignature {
		if pkg == nil || pkg.Artifact == nil {
			return fmt.Errorf("adat: 插件 %s 缺少预编译产物,无法验签", m.ID)
		}
		if m.Dir == "" {
			return fmt.Errorf("adat: 插件 %s 缺少来源目录,无法验签", m.ID)
		}
		if err := verifyEnvelope(m, pkg.Artifact, t.Keys); err != nil {
			return fmt.Errorf("adat: %w", err)
		}
	}
	if len(t.PublicKeys) > 0 {
		if err := plugin.VerifySignature(m, t.PublicKeys...); err != nil {
			return fmt.Errorf("adat: %w", err)
		}
	}
	return nil
}

// verifyEnvelope 校验 plugin.sig.json:清单原文 + 组合摘要 + keyring。
func verifyEnvelope(m *plugin.Manifest, artifact *compile.Manifest, keys map[string]ed25519.PublicKey) error {
	b, err := os.ReadFile(filepath.Join(m.Dir, ap.SignatureFile))
	if err != nil {
		return fmt.Errorf("插件 %s 缺少 %s: %w", m.ID, ap.SignatureFile, err)
	}
	sig, err := ap.ParseSignature(b)
	if err != nil {
		return err
	}
	if sig.KeyID == "" {
		return fmt.Errorf("插件 %s 的签名缺少 keyId", m.ID)
	}
	pub, ok := keys[sig.KeyID]
	if !ok {
		return fmt.Errorf("插件 %s 的签名密钥 %q 不在 keyring 里", m.ID, sig.KeyID)
	}
	if err := ap.VerifySignature(pub, m.Raw, sig); err != nil {
		return fmt.Errorf("插件 %s: %w", m.ID, err)
	}
	// 纯 UI 插件能独立重算组合摘要(UI 产物 + 附加文件);
	// 全栈插件的 backendDigest 只有安装端知道,桌面只信签名里的组合摘要。
	if m.IsUIOnly() {
		// 资产落点不进附加文件(本体由 assets 声明分量绑定,下载前后摘要不变)。
		// legacy 产物文件表即 uiDigest 覆盖集(与 format 3 的
		// UICoveredPaths 同口径,只是清单形状不同)。
		covered := map[string]bool{}
		join := func(name string) string {
			if d := m.UIDir(); d != "" && d != "." {
				return d + "/" + name
			}
			return name
		}
		covered[join(ap.ArtifactName)] = true
		for _, f := range artifact.Files {
			covered[join(f.Name)] = true
		}
		for name := range m.AssetCoveredPaths() {
			covered[name] = true
		}
		extras, err := ap.ExtrasDigest(m.Dir, covered, 0, 0)
		if err != nil {
			return fmt.Errorf("插件 %s 的附加文件无效: %w", m.ID, err)
		}
		if sig.Digest != ap.PayloadDigestWithAssets("", artifact.Digest, extras, ap.AssetsDigest(m.Assets)) {
			return fmt.Errorf("插件 %s 的签名摘要与产物不符:文件被篡改,或为旧版 digest 算法签名,需重新安装(重新签名发布)", m.ID)
		}
	}
	return nil
}

// SlotView 是一个已挂载的插件槽位视图。宿主用自己的 ui.Context 绘制它
// (backend/embed 的 Draw),或在测试里用 Fire 注入事件。
type SlotView struct {
	ID        string // 视图 id(渲染窗口键;传给 embed.Draw)
	Slot      string
	Plugin    string
	Component string
	Width     int
	Height    int
	Order     int
	Title     string
	// Description 是清单 slots[].description 的透出(command 指令
	// 面板的说明行);宿主画菜单类贡献时读它,插件不自绘行。
	Description string
}

// PluginStats 是一个插件的运行统计。
type PluginStats struct {
	PluginInfo
	Views     int
	SlotCount int
	Runtime   map[string]float64 // 全局注册表计数(实例/handler/订阅/窗口/渲染)
}

// retiredSlots 是已退役的宿主槽位:旧插件清单里声明它们时
// 跳过该贡献而不是整包装载失败(评审低 13)。composer.stats
// 随输入区去重整删,旧 session-stats 类插件仍可能声明。
var retiredSlots = map[string]bool{
	"composer.stats": true,
}

// RegisterSlot 注册一个宿主插槽:插件只能往已注册的插槽投放贡献。
// 幂等(重复注册不报错)。
func (a *App) RegisterSlot(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("adat: 插槽名不能为空")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.slots {
		if s == name {
			return nil
		}
	}
	a.slots = append(a.slots, name)
	return nil
}

// Slots 返回已注册的插槽名。
func (a *App) Slots() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]string(nil), a.slots...)
	sort.Strings(out)
	return out
}

func (a *App) slotRegistered(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.slots {
		if s == name {
			return true
		}
	}
	return false
}

// LoadPlugin 装载插件:校验清单与信任策略、检查组件名冲突,再交给运行时。
// SlotMode 下会为每个槽位贡献自动挂载一个视图(卸载时自动回收)。
func (a *App) LoadPlugin(pkg *compile.Package, m *plugin.Manifest) (PluginInfo, error) {
	return a.loadPlugin(pkg, m, true)
}

// LoadBuiltinPlugin 装载随宿主二进制内置的组件包(如桌面应用的固定面板)。
// 它与 LoadPlugin 的区别只有信任来源:内置包已经在宿主代码里,不需要签名/预编译;
// 清单、槽位与组件冲突仍然照常校验。不要把这条路径用于从磁盘加载的第三方插件。
func (a *App) LoadBuiltinPlugin(pkg *compile.Package, m *plugin.Manifest) (PluginInfo, error) {
	return a.loadPlugin(pkg, m, false)
}

func (a *App) loadPlugin(pkg *compile.Package, m *plugin.Manifest, verifyTrust bool) (PluginInfo, error) {
	if m == nil || pkg == nil {
		return PluginInfo{}, fmt.Errorf("adat: 插件清单与组件包都不能为 nil")
	}
	if err := plugin.Validate(m); err != nil {
		return PluginInfo{}, err
	}
	if verifyTrust {
		if err := a.opts.PluginTrust.verify(pkg, m); err != nil {
			return PluginInfo{}, err
		}
	}
	for _, c := range m.UISlots() {
		if retiredSlots[c.Slot] {
			// 已退役槽位(评审低 13):旧插件声明它不再整包装载
			// 失败,该贡献跳过挂载,其余槽位照常。
			continue
		}
		if !a.slotRegistered(c.Slot) {
			return PluginInfo{}, fmt.Errorf("adat: 插件 %s 投放到未注册的插槽 %q(先调用 RegisterSlot;已注册: %v)",
				m.ID, c.Slot, a.Slots())
		}
	}
	if a.rt == nil {
		return PluginInfo{}, fmt.Errorf("adat: 应用未初始化")
	}
	if err := a.rt.LoadPlugin(m, pkg); err != nil {
		return PluginInfo{}, err
	}
	info, _ := a.rt.PluginInfo(m.ID)
	// 信任结论以安装索为准(安装期验签);内置包不经索引,标 builtin。
	if rec, ok := a.opts.PluginTrust.Index[m.ID]; ok {
		info.Trust, info.Signed = rec.Trust, rec.Signed
	} else if !verifyTrust {
		info.Trust = "builtin"
	}

	if !a.opts.SlotMode || len(m.UISlots()) == 0 {
		return info, nil
	}
	views := make([]SlotView, 0, len(m.UISlots()))
	for i, c := range m.UISlots() {
		if retiredSlots[c.Slot] {
			if a.opts.Logf != nil {
				a.opts.Logf("插件 %s 的槽位 %s 已退役,跳过该贡献,其余照常装载", m.ID, c.Slot)
			}
			continue
		}
		viewID := fmt.Sprintf("slot:%s:%s:%d", c.Slot, m.ID, i)
		if _, err := a.rt.MountWindowOwned(viewID, c.Component, nil, m.ID); err != nil {
			_ = a.rt.UnloadPlugin(m.ID)
			return PluginInfo{}, fmt.Errorf("adat: 挂载插件 %s 的槽位视图 %s 失败: %w", m.ID, c.Slot, err)
		}
		views = append(views, SlotView{
			ID: viewID, Slot: c.Slot, Plugin: m.ID, Component: c.Component,
			Width: c.Width, Height: c.Height, Order: c.Order, Title: c.Title, Description: c.Description,
		})
	}
	a.mu.Lock()
	a.views = append(a.views, views...)
	a.mu.Unlock()
	return info, nil
}

// LoadAdditional 装载一个附加组件包(不带插件清单,例如宿主的调试面板):
// 组件进入全局注册表、可直接挂载;需要「可卸载 + 能力白名单」时用 LoadPlugin。
func (a *App) LoadAdditional(pkg *compile.Package) error {
	if a.rt == nil {
		return fmt.Errorf("adat: 应用未初始化")
	}
	return a.rt.LoadAdditional(pkg)
}

// UnloadPlugin 卸载插件并回收它的全部槽位视图。
// 宿主应停止 Draw 这些视图(它们已从 SlotViews 移除)。
func (a *App) UnloadPlugin(id string) error {
	if a.rt == nil {
		return fmt.Errorf("adat: 应用未初始化")
	}
	if err := a.rt.UnloadPlugin(id); err != nil {
		return err
	}
	a.mu.Lock()
	kept := a.views[:0]
	for _, v := range a.views {
		if v.Plugin != id {
			kept = append(kept, v)
		}
	}
	a.views = kept
	a.mu.Unlock()
	return nil
}

// Plugins 返回已装载插件摘要。
func (a *App) Plugins() []PluginInfo {
	if a.rt == nil {
		return nil
	}
	return a.rt.Plugins()
}

// PluginInfo 返回单个插件摘要。
func (a *App) PluginInfo(id string) (PluginInfo, bool) {
	if a.rt == nil {
		return PluginInfo{}, false
	}
	return a.rt.PluginInfo(id)
}

// SlotViews 返回槽位视图;slot 为空返回全部。按槽位、order、id 排序,
// 宿主据此决定绘制顺序。
func (a *App) SlotViews(slot string) []SlotView {
	a.mu.Lock()
	out := make([]SlotView, 0, len(a.views))
	for _, v := range a.views {
		if slot == "" || v.Slot == slot {
			out = append(out, v)
		}
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Slot != out[j].Slot {
			return out[i].Slot < out[j].Slot
		}
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// MountSlotInstance 在某个槽位上按 key 挂载一份组件实例。
//
// 与 SlotViews 的区别是「一条数据一个实例」:同一个组件的不同 key 是独立实例
// (状态、事件与清理函数互不影响),props 作为根组件的初始属性,由宿主按条目
// (消息、行)分别绘制。实例不进 SlotViews——它们不属于常驻槽位视图,调用方自己
// 持有返回的 ID 并负责 UnmountSlotInstance;插件卸载时按 owner 自动回收。
func (a *App) MountSlotInstance(slot, key string, props map[string]any) ([]SlotView, error) {
	if a.rt == nil {
		return nil, fmt.Errorf("adat: 应用未初始化")
	}
	views := a.SlotViews(slot)
	if len(views) == 0 {
		return nil, nil
	}
	out := make([]SlotView, 0, len(views))
	for _, v := range views {
		id := v.ID + "@" + slotKey(key)
		if _, err := a.rt.MountWindowOwned(id, v.Component, props, v.Plugin); err != nil {
			a.UnmountSlotInstance(out)
			return nil, fmt.Errorf("adat: 挂载槽位实例 %s 失败: %w", id, err)
		}
		v.ID = id
		out = append(out, v)
	}
	return out, nil
}

// UnmountSlotInstance 卸载 MountSlotInstance 挂载的实例;可重复调用。
func (a *App) UnmountSlotInstance(views []SlotView) {
	if a.rt == nil {
		return
	}
	for _, v := range views {
		a.rt.UnmountWindow(v.ID)
	}
}

// slotKey 把调用方的 key 收成视图 ID 的一段:只留字母数字与 -_.,其余换成 _。
// 视图 ID 还带插件前缀,所以这里只要稳定、可区分即可,不需要还原。
func slotKey(key string) string {
	if key == "" {
		return "_"
	}
	var b strings.Builder
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// PluginStats 返回插件运行统计(含全局注册表计数)。
func (a *App) PluginStats(id string) (PluginStats, error) {
	info, ok := a.PluginInfo(id)
	if !ok {
		return PluginStats{}, fmt.Errorf("adat: 插件 %s 未装载", id)
	}
	views := a.SlotViews("")
	n := 0
	for _, v := range views {
		if v.Plugin == id {
			n++
		}
	}
	m, _ := a.rt.Stats()
	return PluginStats{PluginInfo: info, Views: n, SlotCount: len(info.Slots), Runtime: m}, nil
}

// SetTheme 设置主题令牌并下发到插件(ctx.theme())。
func (a *App) SetTheme(tokens map[string]any) error {
	if a.rt == nil {
		return fmt.Errorf("adat: 应用未初始化")
	}
	if err := a.rt.SetTheme(tokens); err != nil {
		return err
	}
	a.mu.Lock()
	a.theme = tokens
	a.mu.Unlock()
	return nil
}

// Theme 返回当前主题令牌。
func (a *App) Theme() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]any, len(a.theme))
	for k, v := range a.theme {
		out[k] = v
	}
	return out
}

// ExposeHost 暴露一个宿主服务方法给插件调用(ctx.api.call(service, method))。
// 插件必须在 plugin.json 的 capabilities 里声明 service.method 才能调用;
// 未声明即拒绝(capability denied)。
func (a *App) ExposeHost(service, method string, fn any) error {
	return a.Expose(service, method, fn)
}

// CallerPluginID 返回本次宿主服务调用的调用方插件 id:服务函数
// 首参声明 context.Context 时注入,值由分发层按组件所属插件绑定
// (插件代码写不了)。宿主组件调用为空串。需要身份绑定的服务以
// 它为准核对 payload 自报的 pluginId,不一致即拒绝——已装载的
// A 插件不能冒充同样已装载的 B 插件。
func CallerPluginID(ctx context.Context) string { return rt.CallerPluginID(ctx) }

// WithCallerPluginID 把调用方插件 id 绑进 ctx(ada_tsx 宿主桥
// dispatch 用,与 ada_t 分发注入同一键,服务函数读法一致)。
func WithCallerPluginID(ctx context.Context, pluginID string) context.Context {
	return rt.WithCallerPluginID(ctx, pluginID)
}

// HostCapabilities 返回已暴露的宿主服务方法(service.method),供宿主
// 生成插件能力白名单文档或校验插件清单。
func (a *App) HostCapabilities() []string {
	if a.rt == nil {
		return nil
	}
	return a.rt.Capabilities()
}

// EmitTo 向指定插件广播事件;插件里 ctx.on(event, fn) 接收。
// 事件名在运行时被加上 plugin.<id>. 前缀,其它插件收不到。
func (a *App) EmitTo(pluginID, event string, payload any) error {
	if _, ok := a.PluginInfo(pluginID); !ok {
		return fmt.Errorf("adat: 插件 %s 未装载", pluginID)
	}
	a.rt.Notify("plugin."+pluginID+"."+event, payload)
	return nil
}

// OnPluginEvent 监听插件经 ctx.emitHost 发来的事件(回调在独立 goroutine 上)。
func (a *App) OnPluginEvent(fn func(pluginID, event string, payload any)) {
	if a.rt == nil || fn == nil {
		return
	}
	a.rt.OnHostEvent(func(name string, payload any) {
		if !strings.HasPrefix(name, "plugin.") {
			return
		}
		rest := strings.TrimPrefix(name, "plugin.")
		i := strings.IndexByte(rest, '.')
		if i <= 0 {
			return
		}
		fn(rest[:i], rest[i+1:], payload)
	})
}

// —— 编译入口(宿主无需 import internal 包) ——

// CompileSource 从内存源码编译一个组件包(宿主不需要为「占位组件」落盘)。
// entryFile 形如 "Host.tsx"。
func CompileSource(entryFile, src string) (*compile.Package, error) {
	return compile.CompileFiles(entryFile, map[string]string{entryFile: src}, compile.Options{})
}

// CompileDir 编译一个组件目录(entry 为空时目录内只能有一个 .tsx)。
func CompileDir(dir, entry string) (*compile.Package, error) {
	return compile.CompileDir(dir, compile.Options{Entry: entry})
}

// CompilePlugin 编译一个插件目录:读取 plugin.json,优先装载 ui.manifest.json
// 预编译产物;没有产物时按清单的 ui 目录 + 入口组件现场编译(仅本地开发)。
func CompilePlugin(dir string) (*compile.Package, *plugin.Manifest, error) {
	m, err := plugin.Load(dir)
	if err != nil {
		return nil, nil, err
	}
	pkg, err := CompilePluginManifest(dir, m)
	if err != nil {
		return nil, nil, err
	}
	return pkg, m, nil
}

// CompilePluginManifest 用已经解析好的清单编译插件目录。
//
// 供「先读清单判断有没有界面、再编译」的宿主使用:清单只解析一次,
// 分类与编译不会读到两份不同的解释(ADR 0027 §4)。
func CompilePluginManifest(dir string, m *plugin.Manifest) (*compile.Package, error) {
	if m == nil {
		return nil, fmt.Errorf("adat: 插件清单为 nil")
	}
	uiDir := dir
	if !m.Legacy {
		uiDir = filepath.Join(dir, m.UIDir())
	}
	pkg, err := compilePluginDir(uiDir, m)
	if err != nil {
		return nil, err
	}
	if _, ok := componentByName(pkg, m.UIEntry()); !ok {
		return nil, fmt.Errorf("adat: 插件 %s 的入口组件 %q 不存在", m.ID, m.UIEntry())
	}
	for _, c := range m.UISlots() {
		if _, ok := componentByName(pkg, c.Component); !ok {
			return nil, fmt.Errorf("adat: 插件 %s 的槽位 %s 引用了不存在的组件 %q", m.ID, c.Slot, c.Component)
		}
	}
	return pkg, nil
}

// compilePluginDir 先在 uiDir 找预编译产物,找不到才编译 .tsx 源码。
func compilePluginDir(uiDir string, m *plugin.Manifest) (*compile.Package, error) {
	if format, err := ap.ProbeArtifactFormat(uiDir); err == nil && format == ap.ArtifactFormat {
		return nil, fmt.Errorf("adat: 插件 %s 是 format %d(ada_tsx)产物,ada_t 不装载,请走 ada_tsx 宿主桥", m.ID, format)
	}
	if _, err := os.Stat(filepath.Join(uiDir, ap.ArtifactName)); err == nil {
		return compile.ParseBuilt(uiDir)
	}
	return compile.CompileDir(uiDir, compile.Options{Entry: m.UIEntry()})
}

// PluginDigest 返回编译产物摘要("sha256:…"):预编译产物用清单摘要,
// 源码编译用组件包摘要。
func PluginDigest(pkg *compile.Package) string {
	if pkg == nil {
		return ""
	}
	if pkg.Artifact != nil {
		return pkg.Artifact.Digest
	}
	return pkg.Digest()
}

// LoadPluginDir 编译并装载一个插件目录(等价 CompilePlugin + LoadPlugin)。
func (a *App) LoadPluginDir(dir string) (PluginInfo, error) {
	pkg, m, err := CompilePlugin(dir)
	if err != nil {
		return PluginInfo{}, err
	}
	return a.LoadPlugin(pkg, m)
}

// LoadPluginAt 与 LoadPluginDir 相同,名字强调「整目录」语义(清单 + UI 产物)。
func (a *App) LoadPluginAt(root string) (PluginInfo, error) {
	return a.LoadPluginDir(root)
}

func componentByName(pkg *compile.Package, name string) (*compile.Component, bool) {
	for _, c := range pkg.Components {
		if c.Name == name {
			return c, true
		}
	}
	return nil, false
}
