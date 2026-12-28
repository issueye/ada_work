package plugins

// ada_tsx 宿主桥(批2/批3):format 3 产物与真 TSX 源码插件经
// ada_tsx 挂载槽位,与 ada_t legacy 插件并存于同一 Host、同一
// 槽位表。路由口径见 tsx_source.go(routeTSX):
//
//   - ui 目录有 format 3 产物 → 产物装载(校验摘要);
//   - 组件源码是真 TSX → 源码装载(内存编译);
//   - 否则 → ada_t 旧路径(批4 删除)。
//
// 安全面(deny-by-default,按信任分级裁剪):
//   - 每插件一个 tsx.App(独立 realm),Options.Security 按 trust:
//     builtin/official 能力全面,verified 居中(无 shortcut/theme),
//     third-party 裁剪(仅 toast/announce);限额取
//     ada_plugin.LimitsForTrust(宿主策略,不进清单);
//   - host 服务只经 BindDispatch("host", caller, ...) 暴露:
//     caller 身份 Go 侧绑定,Authorize 逐调用复核
//     ui.capabilities 方法级白名单 + host 调用频率令牌桶;
//   - 事件名空间隔离:宿主→插件事件名 plugin.<id>.<event>,
//     插件→宿主经 hostEvents.emit,宿主按绑定身份加前缀后进
//     onPluginEvent,插件伪造不了别的插件的事件;
//   - 主题令牌经 BindSignal("theme") 下发,SyncTheme 同步更新。
//
// 插件侧形态:
//
//	import { host, hostEvents, onEvent, useSignal } from "mygo/go";
//	const bots = await host.dispatch("host.bots.list");
//	hostEvents.emit("page.open", {});
//	onEvent("plugin.<id>.session", (p) => { ... });
//	const [theme] = useSignal("theme"); // JSON.parse(theme()) -> 令牌表

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
	tsx "github.com/issueye/ada_tsx"
)

// tsxPlugin 是一个经 ada_tsx 装载的插件。
type tsxPlugin struct {
	id       string
	manifest *plugin.Manifest
	trust    string
	signed   bool
	app      *tsx.App
	theme    *ui.Signal[string] // JSON 令牌表(JS 侧 JSON.parse(theme()))
	limiter  *callLimiter
	slots    []tsxSlot
}

type tsxSlot struct {
	view   adat.SlotView
	module string // 组件入口模块(message.renderer 按实例挂载用)
	draw   func() // tsx App.ViewFunc(module),构建期调用
}

// retiredTSXSlots 与 ada_t retiredSlots 同集:已退役槽位贡献跳过
// 不整包失败。ada_t 侧未导出,这里镜像一份(批3 删 ada_t 后只剩这份)。
var retiredTSXSlots = map[string]bool{"composer.stats": true}

func tokensJSON(tokens map[string]any) string {
	raw, err := json.Marshal(tokens)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// hostService 是宿主服务注册表一项(与 ada_t ExposeHost 同一份
// 注册,见 Host.exposeHost)。
type hostService struct {
	fn any
}

// exposeHost 注册一个宿主服务方法:同时进 ada_t 运行时与 tsx
// dispatch 注册表,两条装载路径看到同一份 host.* 全集。
func (h *Host) exposeHost(service, method string, fn any) error {
	h.tsxMu.Lock()
	if h.tsxServices == nil {
		h.tsxServices = map[string]hostService{}
	}
	h.tsxServices[service+"."+method] = hostService{fn: fn}
	h.tsxMu.Unlock()
	return h.adat.ExposeHost(service, method, fn)
}

// hostCapabilityNames 返回已暴露 host.* 方法名全集(排序)。
func (h *Host) hostCapabilityNames() []string {
	h.tsxMu.Lock()
	defer h.tsxMu.Unlock()
	out := make([]string, 0, len(h.tsxServices))
	for name := range h.tsxServices {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// trustOf 判定插件信任等级:安装索引结论优先;内置标 builtin;
// 其余(开发模式手工投放)按 third-party 裁剪,不自述提升。
func (h *Host) trustOf(m *plugin.Manifest) (string, bool) {
	if rec, ok := h.trustIndex[m.ID]; ok && rec.Trust != "" {
		return rec.Trust, rec.Signed
	}
	if IsBuiltinUI(m.ID) {
		return "builtin", false
	}
	return "third-party", false
}

// tsxSecurityFor 按信任等级裁剪 ada_tsx 安全面。
func tsxSecurityFor(trust string, lim ada_plugin.UILimits) tsx.Security {
	sec := tsx.Security{
		Limits: tsx.Limits{
			MaxNodes:         lim.MaxNodes,
			MaxHandlers:      lim.MaxHandlers,
			MaxSubscriptions: lim.MaxSubscriptions,
			MaxTimers:        lim.MaxTimers,
		},
	}
	if lim.ExecTimeoutMs > 0 {
		sec.ExecTimeout = time.Duration(lim.ExecTimeoutMs) * time.Millisecond
	}
	switch trust {
	case "builtin", "official":
		sec.Capabilities = tsx.Capabilities{
			Clipboard: true, OpenURL: true, Shortcut: true,
			Theme: true, Toast: true, Announce: true,
		}
	case "verified":
		sec.Capabilities = tsx.Capabilities{
			Clipboard: true, OpenURL: true, Toast: true, Announce: true,
		}
	default: // third-party 裁剪
		sec.Capabilities = tsx.Capabilities{Toast: true, Announce: true}
	}
	return sec
}

// isTSXArtifact 报告插件 ui 目录是否为 format 3 产物。
func isTSXArtifact(dir string, m *plugin.Manifest) bool {
	if m == nil || m.UI == nil {
		return false
	}
	format, err := ada_plugin.ProbeArtifactFormat(filepath.Join(dir, m.UIDir()))
	return err == nil && format == ada_plugin.ArtifactFormat
}

// loadTSXPlugin 装载 ada_tsx 插件(产物或源码形态,见
// resolveTSXBundle):校验能力声明后建 tsx.App 并登记槽位视图。
// 调用方已做 consent/停用检查。
func (h *Host) loadTSXPlugin(dir string, m *plugin.Manifest) (string, error) {
	route := routeTSX(dir, m)
	bundle, components, err := h.resolveTSXBundle(dir, m, route)
	if err != nil {
		return "", fmt.Errorf("装载插件 %s: %w", m.ID, err)
	}
	trust, signed := h.trustOf(m)
	lim := ada_plugin.LimitsForTrust(trust)
	if err := h.checkCapabilities(m); err != nil {
		return "", err
	}
	// 槽位必须已注册、组件必须在组件表里(与 ada_t 路径同口径)。
	for _, c := range m.UISlots() {
		if retiredTSXSlots[c.Slot] {
			continue
		}
		if !h.adatSlotRegistered(c.Slot) {
			return "", fmt.Errorf("装载插件 %s: 投放到未注册的插槽 %q", m.ID, c.Slot)
		}
		if _, ok := components[c.Component]; !ok {
			return "", fmt.Errorf("装载插件 %s: 槽位 %s 引用了不存在的组件 %q", m.ID, c.Slot, c.Component)
		}
	}
	h.tsxMu.Lock()
	if h.tsxPlugins == nil {
		h.tsxPlugins = map[string]*tsxPlugin{}
	}
	if _, dup := h.tsxPlugins[m.ID]; dup {
		h.tsxMu.Unlock()
		return "", fmt.Errorf("装载插件 %s: 已装载", m.ID)
	}
	h.tsxMu.Unlock()

	tp := &tsxPlugin{
		id: m.ID, manifest: m, trust: trust, signed: signed,
		theme:   ui.NewSignal(tokensJSON(h.currentTokens())),
		limiter: newCallLimiter(lim.HostCallsPerSecond, lim.HostCallBurst),
	}
	app := tsx.New(tsx.Options{
		Bytecode:     bundle,
		MemoryLimit:  lim.MemoryBytes,
		Security:     tsxSecurityFor(trust, lim),
		IconResolver: resolvePluginIcon,
		OnError: func(err error) {
			log.Printf("[plugin] %s (ada_tsx): %v", m.ID, err)
			if h.dispatch != nil {
				h.dispatch(func() {})
			}
		},
		OnConsole: func(level, message string) {
			log.Printf("[plugin] %s console.%s: %s", m.ID, level, message)
		},
	})
	tp.app = app
	// host dispatch:caller Go 侧绑定,Authorize 逐调用复核
	// ui.capabilities 白名单 + 调用频率。方法名即能力名
	// (host.bots.list),与清单声明同形。
	app.BindDispatch("host", tsx.NewCallerIdentity(m.ID),
		func(ctx context.Context, caller tsx.CallerIdentity, method string, args []any) (any, error) {
			return h.dispatchHost(ctx, caller.PluginID(), method, args)
		},
		tsx.DispatchOptions{Authorize: func(caller tsx.CallerIdentity, method string) bool {
			if caller.PluginID() != m.ID || !m.Allows(method) {
				return false
			}
			return tp.limiter.allow()
		}})
	// 插件→宿主事件:只暴露 emit,宿主按绑定身份加名空间前缀。
	app.BindAsOnly("hostEvents", &hostEventsService{host: h, pluginID: m.ID}, "Emit")
	// 主题令牌下发。
	tsx.BindSignal(app, "theme", tp.theme)

	for i, c := range m.UISlots() {
		if retiredTSXSlots[c.Slot] {
			log.Printf("[plugin] 插件 %s 的槽位 %s 已退役,跳过该贡献,其余照常装载", m.ID, c.Slot)
			continue
		}
		module := components[c.Component]
		tp.slots = append(tp.slots, tsxSlot{
			view: adat.SlotView{
				ID:   fmt.Sprintf("slot:%s:%s:%d", c.Slot, m.ID, i),
				Slot: c.Slot, Plugin: m.ID, Component: c.Component,
				Width: c.Width, Height: c.Height, Order: c.Order,
				Title: c.Title, Description: c.Description,
			},
			module: module,
			draw:   app.ViewFunc(module),
		})
	}
	h.tsxMu.Lock()
	h.tsxPlugins[m.ID] = tp
	h.tsxMu.Unlock()
	h.mu.Lock()
	h.loaded[m.ID] = dir
	h.mu.Unlock()
	form := "产物"
	if route == tsxRouteSource {
		form = "源码"
	}
	log.Printf("插件已装载(ada_tsx %s): %s v%s trust=%s(%d 个槽位贡献)", form, m.ID, m.Version, trust, len(tp.slots))
	return m.ID, nil
}

// adatSlotRegistered 查 ada_t 槽位注册表(两条路径共用一份注册)。
func (h *Host) adatSlotRegistered(name string) bool {
	for _, s := range h.adat.Slots() {
		if s == name {
			return true
		}
	}
	return false
}

// currentTokens 返回当前主题令牌(初始下发用)。
func (h *Host) currentTokens() map[string]any {
	if tokens := h.adat.Theme(); len(tokens) > 0 {
		return tokens
	}
	return defaultTokens()
}

// syncTSXTheme 把主题令牌同步给全部 ada_tsx 插件。
func (h *Host) syncTSXTheme(tokens map[string]any) {
	h.tsxMu.Lock()
	plugins := make([]*tsxPlugin, 0, len(h.tsxPlugins))
	for _, tp := range h.tsxPlugins {
		plugins = append(plugins, tp)
	}
	h.tsxMu.Unlock()
	raw := tokensJSON(tokens)
	for _, tp := range plugins {
		tp.theme.Set(raw)
	}
}

// tsxSlotViews 返回 ada_tsx 插件在槽位里的视图(与 ada_t 视图同形)。
func (h *Host) tsxSlotViews(slot string) []adat.SlotView {
	if h == nil {
		return nil
	}
	h.tsxMu.Lock()
	defer h.tsxMu.Unlock()
	var out []adat.SlotView
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if slot == "" || s.view.Slot == slot {
				out = append(out, s.view)
			}
		}
	}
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

type tsxSlotDraw struct {
	id   string
	draw func()
}

// tsxSlotDraws 收集槽位里应绘制的 ada_tsx 视图挂载函数。
func (h *Host) tsxSlotDraws(slot string, views []adat.SlotView) []tsxSlotDraw {
	want := map[string]bool{}
	for _, v := range views {
		want[v.ID] = true
	}
	if slot == plugin.SlotMessageRenderer {
		return nil // 消息级实例只经 DrawMessage 按 key+props 挂载
	}
	h.tsxMu.Lock()
	byID := map[string]func(){}
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if s.view.Slot == slot && want[s.view.ID] {
				byID[s.view.ID] = s.draw
			}
		}
	}
	h.tsxMu.Unlock()
	// 按 views 的稳定顺序返回:map 迭代顺序随机,immediate 描述里
	// 位置互换会让 mui 按位置对账把组件重挂(状态全丢)。
	draws := make([]tsxSlotDraw, 0, len(byID))
	for _, v := range views {
		if draw, ok := byID[v.ID]; ok {
			draws = append(draws, tsxSlotDraw{id: v.ID, draw: draw})
		}
	}
	return draws
}

// drawTSXSlot 在 retained 构建期挂载槽位里的 ada_tsx 视图。
// immediate 的 Draw/DrawOwned 不能直接调:ViewFunc 造元素必须在
// view 作用域内,那边经 mui.Custom 包一层。
func (h *Host) drawTSXSlot(slot string, views []adat.SlotView) {
	for _, d := range h.tsxSlotDraws(slot, views) {
		d.draw()
	}
}

// isTSXView 报告视图是否来自 ada_tsx 插件。
func (h *Host) isTSXView(viewID string) bool {
	h.tsxMu.Lock()
	defer h.tsxMu.Unlock()
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if s.view.ID == viewID {
				return true
			}
		}
	}
	return false
}

// tsxPluginInfo 返回 ada_tsx 插件摘要(与 ada_t PluginInfo 同形)。
func (h *Host) tsxPluginInfo(id string) (adat.PluginInfo, bool) {
	h.tsxMu.Lock()
	defer h.tsxMu.Unlock()
	tp, ok := h.tsxPlugins[id]
	if !ok {
		return adat.PluginInfo{}, false
	}
	return tp.info(), true
}

func (tp *tsxPlugin) info() adat.PluginInfo {
	m := tp.manifest
	slots := make([]plugin.Contribution, 0, len(m.UISlots()))
	for _, c := range m.UISlots() {
		slots = append(slots, plugin.Contribution{
			Slot: c.Slot, Component: c.Component, Order: c.Order,
			Width: c.Width, Height: c.Height, Title: c.Title, Description: c.Description,
		})
	}
	var comps []string
	if m.UI != nil {
		comps = append(comps, m.UI.Components...)
	}
	return adat.PluginInfo{
		ID: m.ID, Name: m.Name, Version: m.Version, Entry: m.UIEntry(),
		Components: comps, Capabilities: m.UICapabilities(), Slots: slots,
		Trust: tp.trust, Signed: tp.signed,
	}
}

// pluginLoaded 报告插件是否已装载(任一运行时)。
func (h *Host) pluginLoaded(id string) bool {
	if _, ok := h.adat.PluginInfo(id); ok {
		return true
	}
	_, ok := h.tsxPluginInfo(id)
	return ok
}

// emitTo 向插件发事件,按装载运行时路由;事件名空间隔离:
// ada_tsx 插件收到 plugin.<id>.<event>,ada_t 同口径(运行时加前缀)。
func (h *Host) emitTo(id, event string, payload any) error {
	h.tsxMu.Lock()
	tp := h.tsxPlugins[id]
	h.tsxMu.Unlock()
	if tp != nil {
		tp.app.Emit("plugin."+id+"."+event, payload)
		return nil
	}
	return h.adat.EmitTo(id, event, payload)
}

// unloadTSX 卸载 ada_tsx 插件;不是 tsx 插件返回 false。
func (h *Host) unloadTSX(id string) bool {
	h.tsxMu.Lock()
	tp, ok := h.tsxPlugins[id]
	if ok {
		delete(h.tsxPlugins, id)
	}
	h.tsxMu.Unlock()
	if !ok {
		return false
	}
	tp.app.Close()
	return true
}

// stopTSX 关闭全部 ada_tsx 插件(Host.Stop 调用)。
func (h *Host) stopTSX() {
	h.tsxMu.Lock()
	plugins := h.tsxPlugins
	h.tsxPlugins = map[string]*tsxPlugin{}
	h.tsxMu.Unlock()
	for _, tp := range plugins {
		tp.app.Close()
	}
}

// hostEventsService 是插件→宿主事件出口(BindAsOnly 只暴露 Emit)。
type hostEventsService struct {
	host     *Host
	pluginID string
}

// Emit 把插件事件送进宿主 onPluginEvent;身份是 Go 侧绑定的
// pluginID,event 只是插件自报的事件名,名空间由宿主加。
func (s *hostEventsService) Emit(event string, payload any) {
	event = strings.TrimSpace(event)
	if event == "" {
		return
	}
	s.host.onPluginEvent(s.pluginID, event, payload)
}

// dispatchHost 执行一次 host.* 调用:注册表查方法,JSON 形态
// 参数反射转换,ctx 带 caller 身份(与 ada_t 分发同口径,
// adat.CallerPluginID 可读)。白名单与频率已在 Authorize 复核;
// 这里再核插件仍装载,防卸载竞态复活登记。
func (h *Host) dispatchHost(ctx context.Context, callerID, method string, args []any) (any, error) {
	if !h.pluginLoaded(callerID) {
		return nil, fmt.Errorf("host dispatch: 调用方插件 %s 未装载(可能已卸载)", callerID)
	}
	h.tsxMu.Lock()
	svc, ok := h.tsxServices[method]
	h.tsxMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("host dispatch: 宿主未暴露方法 %q", method)
	}
	return invokeHostService(adat.WithCallerPluginID(ctx, callerID), method, svc.fn, args)
}

// invokeHostService 反射调用宿主服务函数:首参 context.Context
// 注入 ctx,其余参数按 JSON 往返转换(JS 来的 []any/map 形态 →
// Go 结构体),返回值 (T) / (T,error) / (error) / () 四种形态。
func invokeHostService(ctx context.Context, method string, fn any, args []any) (any, error) {
	v := reflect.ValueOf(fn)
	t := v.Type()
	if t.Kind() != reflect.Func {
		return nil, fmt.Errorf("host dispatch: %s 不是函数", method)
	}
	in := make([]reflect.Value, 0, t.NumIn())
	argIdx := 0
	for i := 0; i < t.NumIn(); i++ {
		pt := t.In(i)
		if pt == reflect.TypeFor[context.Context]() {
			in = append(in, reflect.ValueOf(ctx))
			continue
		}
		if t.IsVariadic() && i == t.NumIn()-1 {
			// 变参:剩余参数逐个转换后 AppendSlice 形态传入。
			rest := reflect.MakeSlice(pt, 0, len(args)-argIdx)
			for ; argIdx < len(args); argIdx++ {
				converted, err := convertArg(args[argIdx], pt.Elem())
				if err != nil {
					return nil, fmt.Errorf("host dispatch %s 参数 %d: %w", method, argIdx, err)
				}
				rest = reflect.Append(rest, converted)
			}
			in = append(in, rest)
			break
		}
		var raw any
		if argIdx < len(args) {
			raw = args[argIdx]
			argIdx++
		}
		converted, err := convertArg(raw, pt)
		if err != nil {
			return nil, fmt.Errorf("host dispatch %s 参数 %d: %w", method, argIdx-1, err)
		}
		in = append(in, converted)
	}
	var out []reflect.Value
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				out = nil
				panic(rec)
			}
		}()
		out = v.Call(in)
	}()
	switch len(out) {
	case 0:
		return nil, nil
	case 1:
		if err, ok := out[0].Interface().(error); ok {
			return nil, err
		}
		return out[0].Interface(), nil
	default:
		if err, ok := out[len(out)-1].Interface().(error); ok && err != nil {
			return nil, err
		}
		return out[0].Interface(), nil
	}
}

// convertArg 把 JS 形态参数(JSON 值)转成目标 Go 类型。
func convertArg(raw any, pt reflect.Type) (reflect.Value, error) {
	if raw == nil {
		return reflect.Zero(pt), nil
	}
	if rv := reflect.ValueOf(raw); rv.Type().AssignableTo(pt) {
		return rv, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return reflect.Value{}, err
	}
	out := reflect.New(pt)
	if err := json.Unmarshal(data, out.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return out.Elem(), nil
}

// callLimiter 是 host 调用频率令牌桶(每插件一份)。
type callLimiter struct {
	mu     sync.Mutex
	rate   float64 // 每秒补充
	burst  float64
	tokens float64
	last   time.Time
}

func newCallLimiter(perSecond float64, burst int) *callLimiter {
	if burst < 1 {
		burst = 1
	}
	return &callLimiter{rate: perSecond, burst: float64(burst), tokens: float64(burst), last: time.Now()}
}

func (l *callLimiter) allow() bool {
	if l.rate <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}
