package tsx

// Plugin author elements (batch 3, frontend plugin mygo-tsx refactor):
// the ada_t template vocabulary plugins were written against — Icon by
// name, Image from an inline data URL, Markdown, AlertDialog, Popover,
// Modal and Split — as real mygo/ui elements, so migrated builtins and
// third-party format 3 plugins share one author surface. Semantics
// follow the ada_t backend (backend/mygoui) they replace:
//
//   - Icon: name resolved by the host (Options.IconResolver); unknown
//     names render empty text, never crash the panel.
//   - Image: only data:image/…;base64 inline sources, size-capped;
//     file/network sources are refused (the picture is a data-plane
//     object, not a fetch). Decoded bitmaps are cached per session by
//     source hash with a byte budget, so a preview stream swapping src
//     every frame does not accumulate frames.
//   - AlertDialog: open is a two-way signal prop; buttons is a
//     comma-separated label list (or string array); a button click
//     closes and fires onAction({index, label}); Escape closes with
//     onAction({index: -1, label: ""}) via the open watch below.
//   - Popover: two children — anchor, then panel. Popover owns the
//     anchor's onClick (toggle); outside press /
//     Escape closes; every open change fires onChange(open).
//   - Modal: Dialog with panel styling from the style prop; open is
//     two-way, user dismissal fires onChange(false).
//   - Split: two children, size is the first pane's DIP size (two-way
//     via value/onChange when bound), vertical flips the axis.

import (
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"

	// The inline-image whitelist includes webp/bmp; mygo's decoder only
	// knows PNG/JPEG/GIF, so register the x/image decoders (same as
	// the ada_t backend).
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

func parseRole(name string) (ui.AccessRole, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "button":
		return ui.RoleButton, true
	case "tab":
		return ui.RoleTab, true
	case "tablist":
		return ui.RoleTabList, true
	case "list":
		return ui.RoleList, true
	case "listitem", "option":
		return ui.RoleOption, true
	case "menuitem":
		return ui.RoleMenuItem, true
	case "checkbox":
		return ui.RoleCheckBox, true
	case "radio":
		return ui.RoleRadio, true
	case "radiogroup":
		return ui.RoleRadioGroup, true
	case "listbox":
		return ui.RoleListBox, true
	case "menu":
		return ui.RoleMenu, true
	case "status":
		return ui.RoleStatus, true
	case "separator":
		return ui.RoleSeparator, true
	case "slider":
		return ui.RoleSlider, true
	case "switch":
		return ui.RoleSwitch, true
	case "dialog":
		return ui.RoleDialog, true
	case "alertdialog":
		return ui.RoleAlertDialog, true
	case "image", "img":
		return ui.RoleImage, true
	case "link":
		return ui.RoleLink, true
	case "heading":
		return ui.RoleHeading, true
	case "textbox":
		return ui.RoleTextField, true
	}
	return 0, false
}

// scrollStateFor returns the session's retained scroll state for key,
// creating it on first use: a ScrollView remounted under the same
// scrollKey (tab switch, list recycling) resumes its position.
func (s *session) scrollStateFor(key string) *ui.ScrollState {
	if s.scrollStates == nil {
		s.scrollStates = map[string]*ui.ScrollState{}
	}
	st := s.scrollStates[key]
	if st == nil {
		st = ui.NewScrollState()
		s.scrollStates[key] = st
	}
	return st
}

func (s *session) mountIcon(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	resolve := s.app.opts.IconResolver
	nameFn, dynamic := s.getDynamicString(props, propsVal, s.keys.name)
	var el ui.Element
	if dynamic {
		el = ui.Icon(func() *ui.SVG {
			if resolve == nil {
				return nil
			}
			return resolve(nameFn())
		})
	} else {
		var svg *ui.SVG
		if resolve != nil {
			svg = resolve(s.getStaticString(props, s.keys.name))
		}
		if svg == nil {
			el = ui.Text("")
		} else {
			el = ui.Icon(svg)
		}
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

const (
	maxInlineImageURLLength = 12 << 20
	maxInlineImageBytes     = 8 << 20
	maxInlineImageSide      = 2560
	maxCachedImages         = 16
	maxCachedImageBytes     = 32 << 20
)

type cachedBitmap struct {
	src  string
	bmp  *ui.Bitmap
	size int64
	used int64
}

// decodeInlineImage decodes a data:image/…;base64 source. Anything
// else (file path, http URL, non-image MIME) is refused.
func decodeInlineImage(src string) (*ui.Bitmap, error) {
	if len(src) > maxInlineImageURLLength {
		return nil, fmt.Errorf("tsx: inline image exceeds %d byte limit", maxInlineImageURLLength)
	}
	if !strings.HasPrefix(src, "data:") {
		return nil, fmt.Errorf("tsx: Image only supports data:image/…;base64 inline sources")
	}
	comma := strings.IndexByte(src, ',')
	if comma < 0 {
		return nil, fmt.Errorf("tsx: inline image missing data segment")
	}
	header := strings.ToLower(src[len("data:"):comma])
	if !strings.HasSuffix(header, ";base64") {
		return nil, fmt.Errorf("tsx: inline image must be base64 encoded")
	}
	switch strings.TrimSuffix(header, ";base64") {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/bmp", "image/x-ms-bmp":
	default:
		return nil, fmt.Errorf("tsx: unsupported image MIME %q", strings.TrimSuffix(header, ";base64"))
	}
	raw, err := base64.StdEncoding.DecodeString(src[comma+1:])
	if err != nil {
		return nil, fmt.Errorf("tsx: inline image base64 invalid: %w", err)
	}
	if len(raw) == 0 || len(raw) > maxInlineImageBytes {
		return nil, fmt.Errorf("tsx: inline image byte count out of range: %d", len(raw))
	}
	bmp, err := ui.DecodeBitmapScaled(raw, maxInlineImageSide)
	if err != nil {
		return nil, fmt.Errorf("tsx: inline image decode failed: %w", err)
	}
	return bmp, nil
}

// bitmapFor returns the session-cached bitmap for src, decoding on
// first sight and evicting least-recently-used frames over budget.
func (s *session) bitmapFor(src string) (*ui.Bitmap, error) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(src))
	key := strconv.FormatUint(h.Sum64(), 16)
	if s.bitmaps == nil {
		s.bitmaps = map[string]*cachedBitmap{}
	}
	s.bitmapSeq++
	if entry := s.bitmaps[key]; entry != nil && entry.src == src {
		entry.used = s.bitmapSeq
		return entry.bmp, nil
	}
	bmp, err := decodeInlineImage(src)
	if err != nil {
		return nil, err
	}
	pw, ph := bmp.Size()
	s.bitmaps[key] = &cachedBitmap{src: src, bmp: bmp, size: int64(pw) * int64(ph) * 4, used: s.bitmapSeq}
	var total int64
	for _, e := range s.bitmaps {
		total += e.size
	}
	for len(s.bitmaps) > maxCachedImages || (total > maxCachedImageBytes && len(s.bitmaps) > 1) {
		oldestKey, oldestUsed := "", int64(0)
		for k, e := range s.bitmaps {
			if k == key {
				continue
			}
			if oldestKey == "" || e.used < oldestUsed {
				oldestKey, oldestUsed = k, e.used
			}
		}
		if oldestKey == "" {
			break
		}
		total -= s.bitmaps[oldestKey].size
		delete(s.bitmaps, oldestKey)
	}
	return bmp, nil
}

func (s *session) mountImage(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	// src changes rebuild the element (preview streams swap frames);
	// the bitmap cache makes re-decode of a seen frame free.
	if srcFn, dynamic := s.getDynamicString(props, propsVal, s.keys.src); dynamic {
		ui.Dynamic(func() { s.imageFrame(props, propsVal, srcFn()) })
		return engine.Undefined(), nil
	}
	el := s.imageFrame(props, propsVal, s.getStaticString(props, s.keys.src))
	return s.wrapElement(el), nil
}

// imageFrame mounts one Image frame for src inside a Dynamic rebuild.
func (s *session) imageFrame(props *engine.Object, propsVal engine.Value, src string) ui.Element {
	var el ui.Element
	if strings.TrimSpace(src) == "" {
		el = ui.Text("")
	} else if bmp, err := s.bitmapFor(src); err != nil {
		s.app.reportError(err)
		el = ui.Text("[图片无法显示]")
	} else {
		img := ui.Image(bmp)
		switch strings.ToLower(strings.TrimSpace(s.getStaticString(props, s.keys.fit))) {
		case "cover":
			img = img.Fit(ui.Cover)
		case "fill", "fill-box":
			img = img.Fit(ui.FillBox)
		default:
			img = img.Fit(ui.Contain)
		}
		el = img.Element
	}
	s.applyCommonProps(el, props, propsVal)
	return el
}

func (s *session) mountMarkdown(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	textFn, dynamic := s.getDynamicString(props, propsVal, s.keys.text)
	var src func() string
	if dynamic {
		src = textFn
	} else {
		static := s.getStaticString(props, s.keys.text)
		src = func() string { return static }
	}
	opts := &mmd.Options{}
	// fontSize rides in style; the markdown theme needs it up front.
	if fs := s.styleFontSize(props, propsVal); fs > 0 {
		opts.Theme = &mmd.Theme{FontSize: fs}
	}
	el := mmd.View(src, opts).Element
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

// styleFontSize reads style.fontSize (static) if present.
func (s *session) styleFontSize(props *engine.Object, propsVal engine.Value) float32 {
	if props == nil {
		return 0
	}
	v, ok := s.readPropUntracked(props, s.keys.style)
	if !ok || !v.IsObject() {
		return 0
	}
	fv, err := v.AsObject().GetProp(s.r, s.r.KeyFromGoString("fontSize"))
	if err != nil {
		return 0
	}
	f, _ := valueToFloat32(fv)
	return f
}

// gatedOpen 把插件期望的开合 desired 过宿主弹窗门
// (Options.ModalGate):返回真正驱动 Dialog 的信号。期望打开
// 时向协调器申请,轮到才置真(排队期间插件侧 open 已是
// true、onChange 已报打开,面板稍后出现);期望关闭时排队
// 中撤申请、已打开则关面板并释放槽位给下一个。用户
// Esc/遮罩关闭面板时把期望写回 false,插件的 onChange 与
// 取消逻辑照常收到。无门时原样返回 desired(旧行为)。
func (s *session) gatedOpen(desired *ui.Signal[bool]) *ui.Signal[bool] {
	gate, priority := s.app.modalGateOf()
	if gate == nil {
		return desired
	}
	granted := ui.NewSignal(false)
	const (
		gateIdle = iota
		gateQueued
		gateOpen
	)
	state := gateIdle
	var cancel, release func()
	suppress := false // 程序关闭面板时不把 granted 变化当用户关闭
	request := func() {
		if state != gateIdle {
			return
		}
		state = gateQueued
		cancel, release = gate(priority, func() {
			if state != gateQueued {
				return
			}
			state = gateOpen
			granted.Set(true)
		})
	}
	ui.Watch(desired.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if v {
			request()
			return
		}
		switch state {
		case gateQueued:
			state = gateIdle
			if cancel != nil {
				cancel()
			}
		case gateOpen:
			state = gateIdle
			suppress = true
			granted.Set(false)
			suppress = false
			if release != nil {
				release()
			}
		}
	})
	ui.Watch(granted.Get, func(v, prev bool) {
		if v || !prev || suppress || state != gateOpen {
			return
		}
		// 用户关闭(Esc/遮罩/按钮):期望写回 false 并释放。
		state = gateIdle
		desired.Set(false)
		if release != nil {
			release()
		}
	})
	ui.OnCleanup(func() {
		switch state {
		case gateQueued:
			if cancel != nil {
				cancel()
			}
		case gateOpen:
			if release != nil {
				release()
			}
		}
		state = gateIdle
	})
	if desired.Peek() {
		request()
	}
	return granted
}

func (s *session) mountAlertDialog(props *engine.Object, propsVal engine.Value) error {
	openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
	titleFn, titleDyn := s.getDynamicString(props, propsVal, s.keys.title)
	msgFn, msgDyn := s.getDynamicString(props, propsVal, s.keys.message)
	title := s.getStaticString(props, s.keys.title)
	if titleDyn {
		title = titleFn()
	}
	message := s.getStaticString(props, s.keys.message)
	if msgDyn {
		message = msgFn()
	}
	labels := s.alertButtonLabels(props)
	onAction := s.getCallbackProp(props, s.keys.onAction)
	actionFired := false
	fire := func(index int, label string) {
		actionFired = true
		if onAction == nil {
			return
		}
		o := s.r.NewObjectCap(2)
		o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("index"), engine.Int64Value(int64(index)), attrDefault)
		o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("label"), jsString(label), attrDefault)
		if _, err := s.callFn(onAction, engine.Undefined(), []engine.Value{engine.ObjectValue(o)}); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	}
	// Escape / programmatic close without a button: report dismiss as
	// index -1 so the plugin's confirm state settles either way.
	ui.Watch(openSig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if v {
			actionFired = false
			return
		}
		if !actionFired {
			fire(-1, "")
		}
	})
	buttons := make([]ui.AlertButton, len(labels))
	for i, label := range labels {
		i, label := i, label
		buttons[i] = ui.AlertButton{Label: label, OnClick: func() { fire(i, label) }}
	}
	// Title/message follow their getters through Dynamic rebuilds of
	// the alert registration; ui.AlertDialog itself takes values.
	// The panel opens through the host modal gate (gatedOpen):
	// openSig stays the plugin's desired state.
	granted := s.gatedOpen(openSig)
	if titleDyn || msgDyn {
		ui.Dynamic(func() {
			t, m := title, message
			if titleDyn {
				t = titleFn()
			}
			if msgDyn {
				m = msgFn()
			}
			ui.AlertDialog(granted, t, m, buttons...)
		})
		return nil
	}
	ui.AlertDialog(granted, title, message, buttons...)
	return nil
}

func (s *session) alertButtonLabels(props *engine.Object) []string {
	if props == nil {
		return []string{"确定"}
	}
	v, ok := s.readPropUntracked(props, s.keys.buttons)
	if !ok || v.IsNullish() {
		return []string{"确定"}
	}
	if engine.IsArray(v) {
		labels := jsArrayToStrings(s.r, v.AsObject())
		if len(labels) > 0 {
			return labels
		}
		return []string{"确定"}
	}
	var out []string
	for _, part := range strings.Split(valueToString(s.r, v), ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return []string{"确定"}
	}
	return out
}

// childThunks splits a children value into per-child mount callbacks.
// JSX children arrive as one thunk mounting every child in order; for
// two-child elements (Popover anchor/panel, Split panes) the compiler
// emits an array of thunks when children are elements. A single thunk
// is returned as one entry.
func (s *session) childThunks(childrenVal engine.Value) []func() {
	if engine.IsArray(childrenVal) {
		var out []func()
		for _, item := range jsArrayValues(s.r, childrenVal.AsObject()) {
			it := item
			out = append(out, func() { _ = s.mountValue(it) })
		}
		return out
	}
	if childrenVal.IsUndefined() || childrenVal.IsNull() {
		return nil
	}
	return []func(){func() { _ = s.mountChildrenCallback(childrenVal) }}
}

func (s *session) mountPopover(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	kids := s.childThunks(childrenVal)
	if len(kids) != 2 {
		// Degenerate shape: render children plainly rather than crash.
		el := ui.Column()
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil
	}
	openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
	onChange := s.getCallbackProp(props, s.keys.onChange)
	if onChange != nil {
		ui.Watch(openSig.Get, func(v, prev bool) {
			if v == prev {
				return
			}
			if _, err := s.callFn(onChange, engine.Undefined(), []engine.Value{engine.Bool(v)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	// The anchor is the first element its thunk mounts; Popover owns
	// its onClick (toggle), extra logic belongs in onChange.
	var anchor ui.Element
	captured := false
	s.captureElement = func(el ui.Element) {
		if !captured {
			captured = true
			anchor = el
		}
	}
	kids[0]()
	s.captureElement = nil
	if !captured {
		anchor = ui.Box()
	}
	anchor.OnClick(func() { openSig.Set(!ui.Untrack(openSig.Get)) })
	placement := ui.Placement{Side: ui.SideBottom}
	switch strings.ToLower(strings.TrimSpace(s.getStaticString(props, s.keys.placement))) {
	case "top":
		placement.Side = ui.SideTop
	case "left":
		placement.Side = ui.SideLeft
	case "right":
		placement.Side = ui.SideRight
	}
	panel := kids[1]
	ui.Popover(anchor, openSig, func(panelEl ui.Element) {
		if props != nil {
			s.applyClassProp(props, propsVal, func(a ...style.Attr) { panelEl.Style(a...) })
			s.applyStyleProp(props, propsVal, func(a ...style.Attr) { panelEl.Style(a...) })
		}
		panel()
	}, placement)
	return s.wrapElement(anchor), nil
}

func (s *session) mountModal(props *engine.Object, propsVal, childrenVal engine.Value) error {
	openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
	onChange := s.getCallbackProp(props, s.keys.onChange)
	if onChange != nil {
		ui.Watch(openSig.Get, func(v, prev bool) {
			if v == prev {
				return
			}
			if _, err := s.callFn(onChange, engine.Undefined(), []engine.Value{engine.Bool(v)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	// Panel opens through the host modal gate (gatedOpen):
	// openSig stays the plugin's desired state, onChange reports
	// desired changes (a queued modal reports open before it
	// shows; user dismissal writes desired back to false).
	ui.Dialog(s.gatedOpen(openSig), func(panel ui.Element) {
		if props != nil {
			s.applyClassProp(props, propsVal, func(a ...style.Attr) { panel.Style(a...) })
			s.applyStyleProp(props, propsVal, func(a ...style.Attr) { panel.Style(a...) })
		}
		if title := s.getStaticString(props, s.keys.title); title != "" {
			panel.Label(title)
		}
		_ = s.mountChildrenCallback(childrenVal)
	})
	return nil
}

func (s *session) mountSplit(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	kids := s.childThunks(childrenVal)
	if len(kids) != 2 {
		el := ui.Text("[Split 需要两个子节点]")
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil
	}
	def := 240.0
	if v, ok := s.getStaticFloat(props, s.keys.size); ok && v > 0 {
		def = v
	}
	sig64 := s.bindFloatSignalProp(props, propsVal, s.keys.value, def)
	sizeSig := ui.NewSignal(float32(ui.Untrack(sig64.Get)))
	ui.Watch(sig64.Get, func(v, _ float64) {
		if ui.Untrack(sizeSig.Get) != float32(v) {
			sizeSig.Set(float32(v))
		}
	})
	ui.Watch(sizeSig.Get, func(v, _ float32) {
		if ui.Untrack(sig64.Get) != float64(v) {
			sig64.Set(float64(v))
		}
	})
	var split *ui.SplitElement
	if v, ok := s.getStaticBool(props, s.keys.vertical); ok && v {
		split = ui.SplitVertical(sizeSig, kids[0], kids[1])
	} else {
		split = ui.Split(sizeSig, kids[0], kids[1])
	}
	if onChange := s.getCallbackProp(props, s.keys.onChange); onChange != nil {
		split.OnChange(func() {
			if _, err := s.callFn(onChange, engine.Undefined(), []engine.Value{engine.NumberValue(float64(ui.Untrack(sizeSig.Get)))}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	s.applyCommonProps(split.Element, props, propsVal)
	return s.wrapElement(split.Element), nil
}
