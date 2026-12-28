package tsx

import (
	"strconv"
	"strings"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/style"
)

// compiledStyle wraps a pre-compiled style.Attr created by createStyle(...)
// so reusing a style across thousands of rows has zero parsing overhead.
type compiledStyle struct {
	attr style.Attr
}

func (s *session) jsCreateStyle(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	attr := s.parseStyleValue(engine.Arg(args, 0))
	o := r.NewObject()
	o.SetInternal(&compiledStyle{attr: attr})
	return engine.ObjectValue(o), nil
}

// applyStyleProp applies a `style` prop descriptor (static data OR reactive getter)
// to el. Static styles parse once; per-property getters bind only that single
// property reactively; top-level style getters bind via style.Dynamic.
func (s *session) applyStyleProp(props *engine.Object, propVal engine.Value, apply func(...style.Attr)) {
	desc, ok := props.GetOwnProperty(s.keys.style)
	if !ok {
		return
	}
	if desc.IsAccessorDescriptor() {
		getter := desc.GetterObject()
		if getter == nil {
			return
		}
		apply(style.Dynamic(func() style.Attr {
			v, err := s.callFn(getter, propVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return style.Attr{}
			}
			return s.parseStyleValue(v)
		}))
		return
	}
	v := desc.Value
	if v.IsNullish() || v.IsFalse() {
		return
	}
	if engine.IsCallable(v) {
		fn := v.AsObject()
		apply(style.Dynamic(func() style.Attr {
			res, err := s.callFn(fn, engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return style.Attr{}
			}
			return s.parseStyleValue(res)
		}))
		return
	}
	attr := s.parseStyleValue(v)
	apply(attr)
}

func (s *session) parseStyleValue(v engine.Value) style.Attr {
	if v.IsString() {
		// style="p-3 bg-panel" is a class string.
		classes := valueToString(s.r, v)
		return style.Dynamic(func() style.Attr { return s.parseClassString(classes) })
	}
	if v.IsNullish() || v.IsBool() || !v.IsObject() {
		return style.Attr{}
	}
	o := v.AsObject()
	// Fast path: pre-compiled style from createStyle(...)
	if cs, ok := o.Internal().(*compiledStyle); ok {
		return cs.attr
	}
	// Array of styles: [base, cond && extra]
	if engine.IsArray(v) {
		items := jsArrayValues(s.r, o)
		attrs := make([]style.Attr, 0, len(items))
		for _, item := range items {
			if item.IsNullish() || item.IsBool() {
				continue
			}
			if engine.IsCallable(item) {
				fn := item.AsObject()
				attrs = append(attrs, style.Dynamic(func() style.Attr {
					res, err := s.callFn(fn, engine.Undefined(), nil)
					if err != nil {
						s.app.reportError(formatRuntimeError(s.r, err))
						return style.Attr{}
					}
					return s.parseStyleValue(res)
				}))
				continue
			}
			attrs = append(attrs, s.parseStyleValue(item))
		}
		return style.Of(attrs...)
	}
	return s.parseStyleObject(o)
}

func (s *session) parseStyleObject(o *engine.Object) style.Attr {
	keys := o.OwnEnumerableStringKeys()
	if len(keys) == 0 {
		return style.Attr{}
	}
	objVal := engine.ObjectValue(o)
	attrs := make([]style.Attr, 0, len(keys))
	for _, k := range keys {
		desc, ok := o.GetOwnProperty(k)
		if !ok {
			continue
		}
		name := k.String().GoString()
		if desc.IsAccessorDescriptor() {
			getter := desc.GetterObject()
			if getter == nil {
				continue
			}
			if attr, ok := s.parseDynamicStyleProp(name, objVal, getter); ok {
				attrs = append(attrs, attr)
			}
			continue
		}
		val := desc.Value
		if val.IsUndefined() {
			continue
		}
		if engine.IsCallable(val) {
			if attr, ok := s.parseDynamicStyleProp(name, engine.Undefined(), val.AsObject()); ok {
				attrs = append(attrs, attr)
			}
			continue
		}
		if attr, ok := s.parseStaticStyleProp(name, val); ok {
			attrs = append(attrs, attr)
		}
	}
	if len(attrs) == 1 {
		return attrs[0]
	}
	return style.Of(attrs...)
}

func (s *session) parseDynamicStyleProp(name string, this engine.Value, getter *engine.Object) (style.Attr, bool) {
	read := func() engine.Value {
		v, err := s.callFn(getter, this, nil)
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return engine.Undefined()
		}
		return v
	}

	switch name {
	// Fast single-property reactive bindings (ZERO style-tree rebuild!)
	case "width":
		return style.Width(func() style.Length { return parseLength(s.r, read()) }), true
	case "height":
		return style.Height(func() style.Length { return parseLength(s.r, read()) }), true
	case "minWidth":
		return style.MinWidth(func() style.Length { return parseLength(s.r, read()) }), true
	case "maxWidth":
		return style.MaxWidth(func() style.Length { return parseLength(s.r, read()) }), true
	case "minHeight":
		return style.MinHeight(func() style.Length { return parseLength(s.r, read()) }), true
	case "maxHeight":
		return style.MaxHeight(func() style.Length { return parseLength(s.r, read()) }), true
	case "top":
		return style.Top(func() style.Length { return parseInsetLength(s.r, read()) }), true
	case "right":
		return style.Right(func() style.Length { return parseInsetLength(s.r, read()) }), true
	case "bottom":
		return style.Bottom(func() style.Length { return parseInsetLength(s.r, read()) }), true
	case "left":
		return style.Left(func() style.Length { return parseInsetLength(s.r, read()) }), true
	case "opacity":
		return style.Opacity(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "fontSize":
		return style.FontSize(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "gap":
		return style.Gap(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "grow", "flexGrow":
		return style.Grow(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "background", "bg", "backgroundColor":
		return style.Background(func() style.Color { return parseColor(s.r, read()) }), true
	case "color", "textColor":
		return style.TextColor(func() style.Color { return parseColor(s.r, read()) }), true
	case "borderColor":
		return style.BorderColor(func() style.Color { return parseColor(s.r, read()) }), true
	case "rotate":
		return style.Rotate(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "scale":
		return style.Scale(func() float32 { f, _ := valueToFloat32(read()); return f }), true
	case "invisible":
		return style.Invisible(func() bool { return valueToBool(read()) }), true
	case "collapse":
		return style.Collapse(func() bool { return valueToBool(read()) }), true
	case "zIndex":
		return style.ZIndex(func() int { n, _ := valueToInt(read()); return n }), true
	default:
		// General fallback for any other reactive style property
		propName := name
		return style.Dynamic(func() style.Attr {
			v := read()
			if attr, ok := s.parseStaticStyleProp(propName, v); ok {
				return attr
			}
			return style.Attr{}
		}), true
	}
}

func (s *session) parseStaticStyleProp(name string, v engine.Value) (style.Attr, bool) {
	r := s.r
	switch name {
	// Sizing
	case "width":
		return style.Width(parseLength(r, v)), true
	case "height":
		return style.Height(parseLength(r, v)), true
	case "minWidth":
		return style.MinWidth(parseLength(r, v)), true
	case "maxWidth":
		return style.MaxWidth(parseLength(r, v)), true
	case "minHeight":
		return style.MinHeight(parseLength(r, v)), true
	case "maxHeight":
		return style.MaxHeight(parseLength(r, v)), true
	case "size":
		l := parseLength(r, v)
		return style.Size(l), true
	case "aspectRatio":
		f, _ := valueToFloat32(v)
		return style.AspectRatio(f), true

	// Padding & Margin
	case "padding":
		return style.Padding(parseEdges(r, v)), true
	case "paddingX":
		f, _ := valueToFloat32(v)
		return style.PaddingX(f), true
	case "paddingY":
		f, _ := valueToFloat32(v)
		return style.PaddingY(f), true
	case "paddingTop":
		f, _ := valueToFloat32(v)
		return style.PaddingTop(f), true
	case "paddingRight":
		f, _ := valueToFloat32(v)
		return style.PaddingRight(f), true
	case "paddingBottom":
		f, _ := valueToFloat32(v)
		return style.PaddingBottom(f), true
	case "paddingLeft":
		f, _ := valueToFloat32(v)
		return style.PaddingLeft(f), true
	case "margin":
		return style.Margin(parseMarginEdges(r, v)), true
	case "marginX":
		return style.MarginX(parseMarginSide(r, v)), true
	case "marginY":
		return style.MarginY(parseMarginSide(r, v)), true
	case "marginTop":
		return style.MarginTop(parseMarginSide(r, v)), true
	case "marginRight":
		return style.MarginRight(parseMarginSide(r, v)), true
	case "marginBottom":
		return style.MarginBottom(parseMarginSide(r, v)), true
	case "marginLeft":
		return style.MarginLeft(parseMarginSide(r, v)), true

	// Flex / Layout
	case "gap":
		f, _ := valueToFloat32(v)
		return style.Gap(f), true
	case "gapX":
		f, _ := valueToFloat32(v)
		return style.GapX(f), true
	case "gapY":
		f, _ := valueToFloat32(v)
		return style.GapY(f), true
	case "direction", "flexDirection":
		return style.Direction(parseAxis(valueToString(r, v))), true
	case "align", "alignItems":
		return style.Align(parseAlignment(valueToString(r, v))), true
	case "justify", "justifyContent":
		return style.Justify(parseAlignment(valueToString(r, v))), true
	case "alignSelf":
		return style.AlignSelf(parseAlignment(valueToString(r, v))), true
	case "alignContent":
		return style.AlignContent(parseAlignment(valueToString(r, v))), true
	case "justifyItems":
		return style.JustifyItems(parseAlignment(valueToString(r, v))), true
	case "justifySelf":
		return style.JustifySelf(parseAlignment(valueToString(r, v))), true
	case "grow", "flexGrow", "flex":
		f, _ := valueToFloat32(v)
		return style.Grow(f), true
	case "shrink", "flexShrink":
		f, _ := valueToFloat32(v)
		return style.Shrink(f), true
	case "noShrink":
		return style.NoShrink(valueToBool(v)), true
	case "basis", "flexBasis":
		return style.Basis(parseLength(r, v)), true
	case "wrap", "flexWrap":
		return style.Wrap(valueToBool(v)), true
	case "reverse":
		return style.Reverse(valueToBool(v)), true
	case "order":
		n, _ := valueToInt(v)
		return style.Order(n), true

	// Positioning
	case "position":
		return style.Position(parsePosition(valueToString(r, v))), true
	case "top":
		return style.Top(parseInsetLength(r, v)), true
	case "right":
		return style.Right(parseInsetLength(r, v)), true
	case "bottom":
		return style.Bottom(parseInsetLength(r, v)), true
	case "left":
		return style.Left(parseInsetLength(r, v)), true
	case "insets":
		return style.Insets(parseInsetLength(r, v)), true
	case "zIndex":
		n, _ := valueToInt(v)
		return style.ZIndex(n), true
	case "overflow":
		return style.Overflow(parseOverflow(valueToString(r, v))), true

	// Visual
	case "background", "bg", "backgroundColor":
		return style.Background(parseColor(r, v)), true
	case "color", "textColor":
		return style.TextColor(parseColor(r, v)), true
	case "borderColor":
		return style.BorderColor(parseColor(r, v)), true
	case "borderWidth":
		return style.BorderWidth(parseEdges(r, v)), true
	case "borderStyle":
		if strings.EqualFold(valueToString(r, v), "dashed") {
			return style.BorderStyle(style.Dashed), true
		}
		return style.BorderStyle(style.Solid), true
	case "radius", "borderRadius":
		return parseRadiusAttr(r, v), true
	case "opacity":
		f, _ := valueToFloat32(v)
		return style.Opacity(f), true
	case "blur":
		f, _ := valueToFloat32(v)
		return style.Blur(f), true
	case "cursor":
		return style.Cursor(parseCursor(valueToString(r, v))), true
	case "invisible":
		return style.Invisible(valueToBool(v)), true
	case "collapse":
		return style.Collapse(valueToBool(v)), true
	case "shadow", "boxShadow":
		if sh, ok := parseShadow(r, v); ok {
			return style.Shadow(sh), true
		}
		return style.Attr{}, false

	// Typography
	case "font", "fontFamily":
		return style.Font(valueToString(r, v)), true
	case "fontSize":
		f, _ := valueToFloat32(v)
		return style.FontSize(f), true
	case "fontWeight":
		return style.FontWeight(parseWeight(r, v)), true
	case "italic":
		return style.Italic(valueToBool(v)), true
	case "underline":
		return style.Underline(valueToBool(v)), true
	case "strikethrough":
		return style.Strikethrough(valueToBool(v)), true
	case "lineHeight":
		f, _ := valueToFloat32(v)
		return style.LineHeight(f), true
	case "letterSpacing":
		f, _ := valueToFloat32(v)
		return style.LetterSpacing(f), true
	case "textAlign":
		return style.TextAlign(parseAlignment(valueToString(r, v))), true
	case "noWrap":
		return style.NoWrap(valueToBool(v)), true
	case "maxLines":
		n, _ := valueToInt(v)
		return style.MaxLines(n), true
	case "ellipsis":
		if v.IsBool() {
			if v.AsBool() {
				return style.Ellipsis("…"), true
			}
			return style.Attr{}, false
		}
		return style.Ellipsis(valueToString(r, v)), true
	case "singleLine":
		return style.SingleLine(valueToBool(v)), true
	case "placeholderColor":
		return style.PlaceholderColor(parseColor(r, v)), true
	case "selectionColor":
		return style.SelectionColor(parseColor(r, v)), true
	case "caretColor":
		return style.CaretColor(parseColor(r, v)), true

	// Transforms
	case "rotate":
		f, _ := valueToFloat32(v)
		return style.Rotate(f), true
	case "scale":
		f, _ := valueToFloat32(v)
		return style.Scale(f), true
	case "scaleX":
		f, _ := valueToFloat32(v)
		return style.ScaleX(f), true
	case "scaleY":
		f, _ := valueToFloat32(v)
		return style.ScaleY(f), true
	case "translate":
		if engine.IsArray(v) {
			el := jsArrayValues(r, v.AsObject())
			var x, y float32
			if len(el) > 0 {
				x, _ = valueToFloat32(el[0])
			}
			if len(el) > 1 {
				y, _ = valueToFloat32(el[1])
			}
			return style.Translate(x, y), true
		}
		return style.Attr{}, false
	case "origin":
		if engine.IsArray(v) {
			el := jsArrayValues(r, v.AsObject())
			var x, y float32
			if len(el) > 0 {
				x, _ = valueToFloat32(el[0])
			}
			if len(el) > 1 {
				y, _ = valueToFloat32(el[1])
			}
			return style.Origin(x, y), true
		}
		return style.Attr{}, false

	// Grid
	case "columnSpan":
		n, _ := valueToInt(v)
		return style.ColumnSpan(n), true
	case "rowSpan":
		n, _ := valueToInt(v)
		return style.RowSpan(n), true
	case "columnStart":
		n, _ := valueToInt(v)
		return style.ColumnStart(n), true
	case "rowStart":
		n, _ := valueToInt(v)
		return style.RowStart(n), true

	// Native pseudo-states (ZERO JavaScript runs on hover/press/focus!)
	// 状态内属性必须是常量:mygo 的 Hover 等不接受 Dynamic 属性,内层
	// getter(如 theme().fillHover)先求值成静态值,整个状态再包一层
	// Dynamic,依赖的信号变化时重算。
	case "hover":
		return s.stateStyleAttr(v, style.Hover), true
	case "pressed", "active":
		return s.stateStyleAttr(v, style.Pressed), true
	case "focused":
		return s.stateStyleAttr(v, style.Focused), true
	case "focusVisible":
		return s.stateStyleAttr(v, style.FocusVisible), true
	case "focusWithin":
		return s.stateStyleAttr(v, style.FocusWithin), true
	case "disabled":
		return s.stateStyleAttr(v, style.Disabled), true
	case "checked":
		return s.stateStyleAttr(v, style.Checked), true
	case "invalid":
		return s.stateStyleAttr(v, style.Invalid), true
	case "groupHover":
		return s.stateStyleAttr(v, style.GroupHover), true
	case "groupPressed":
		return s.stateStyleAttr(v, style.GroupPressed), true
	case "groupFocusWithin":
		return s.stateStyleAttr(v, style.GroupFocusWithin), true
	case "enter":
		return s.stateStyleAttr(v, style.Enter), true
	case "exit":
		return s.stateStyleAttr(v, style.Exit), true
	}
	return style.Attr{}, false
}

// stateStyleAttr 把伪状态样式包成 Dynamic:内层属性求值成常量后交给
// mygo 的状态构造器,信号变化时 Dynamic 重跑、状态随之更新。
func (s *session) stateStyleAttr(v engine.Value, wrap func(...style.Attr) style.Attr) style.Attr {
	return style.Dynamic(func() style.Attr {
		return wrap(s.parseStaticStyleValue(v))
	})
}

// parseStaticStyleValue 与 parseStyleValue 同形,但 accessor/函数值立即
// 求值,只产出静态属性(供伪状态内部使用)。
func (s *session) parseStaticStyleValue(v engine.Value) style.Attr {
	if v.IsNullish() || v.IsBool() || !v.IsObject() {
		return style.Attr{}
	}
	o := v.AsObject()
	if cs, ok := o.Internal().(*compiledStyle); ok {
		return cs.attr
	}
	if engine.IsArray(v) {
		items := jsArrayValues(s.r, o)
		attrs := make([]style.Attr, 0, len(items))
		for _, item := range items {
			if item.IsNullish() || item.IsBool() {
				continue
			}
			if engine.IsCallable(item) {
				res, err := s.callFn(item.AsObject(), engine.Undefined(), nil)
				if err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
					continue
				}
				attrs = append(attrs, s.parseStaticStyleValue(res))
				continue
			}
			attrs = append(attrs, s.parseStaticStyleValue(item))
		}
		return style.Of(attrs...)
	}
	objVal := engine.ObjectValue(o)
	var attrs []style.Attr
	for _, k := range o.OwnEnumerableStringKeys() {
		desc, ok := o.GetOwnProperty(k)
		if !ok {
			continue
		}
		name := k.String().GoString()
		var val engine.Value
		if desc.IsAccessorDescriptor() {
			getter := desc.GetterObject()
			if getter == nil {
				continue
			}
			res, err := s.callFn(getter, objVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				continue
			}
			val = res
		} else {
			val = desc.Value
			if engine.IsCallable(val) {
				res, err := s.callFn(val.AsObject(), engine.Undefined(), nil)
				if err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
					continue
				}
				val = res
			}
		}
		if val.IsUndefined() {
			continue
		}
		if attr, ok := s.parseStaticStyleProp(name, val); ok {
			attrs = append(attrs, attr)
		}
	}
	if len(attrs) == 1 {
		return attrs[0]
	}
	return style.Of(attrs...)
}

func parseLength(r *engine.Realm, v engine.Value) style.Length {
	if v.IsNumber() {
		return style.Px(float32(v.AsNumber()))
	}
	if v.IsString() {
		return parseLengthString(valueToString(r, v), false)
	}
	return 0
}

func parseInsetLength(r *engine.Realm, v engine.Value) style.Length {
	if v.IsNumber() {
		return style.Offset(float32(v.AsNumber()))
	}
	if v.IsString() {
		return parseLengthString(valueToString(r, v), true)
	}
	return 0
}

func parseLengthString(s string, allowNeg bool) style.Length {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "fill":
		return style.Fill
	case "auto":
		return style.Auto
	case "min-content", "mincontent":
		return style.MinContent
	case "max-content", "maxcontent":
		return style.MaxContent
	case "fit-content", "fit":
		return style.Fit
	}
	if before, ok := strings.CutSuffix(s, "%"); ok {
		if f, err := strconv.ParseFloat(before, 32); err == nil {
			return style.Percent(float32(f))
		}
	}
	s = strings.TrimSuffix(s, "px")
	if f, err := strconv.ParseFloat(s, 32); err == nil {
		if allowNeg {
			return style.Offset(float32(f))
		}
		return style.Px(float32(f))
	}
	return 0
}

func parseEdges(r *engine.Realm, v engine.Value) style.Edges {
	if v.IsNumber() {
		return style.Pad(float32(v.AsNumber()))
	}
	if engine.IsArray(v) {
		el := jsArrayValues(r, v.AsObject())
		nums := make([]float32, len(el))
		for i, x := range el {
			nums[i], _ = valueToFloat32(x)
		}
		return style.Pad(nums...)
	}
	return style.Edges{}
}

func parseMarginSide(r *engine.Realm, v engine.Value) float32 {
	if v.IsString() && strings.EqualFold(strings.TrimSpace(valueToString(r, v)), "auto") {
		return style.AutoMargin
	}
	f, _ := valueToFloat32(v)
	return f
}

func parseMarginEdges(r *engine.Realm, v engine.Value) style.Edges {
	if v.IsNumber() {
		return style.Pad(float32(v.AsNumber()))
	}
	if v.IsString() && strings.EqualFold(strings.TrimSpace(valueToString(r, v)), "auto") {
		return style.Pad(style.AutoMargin)
	}
	if engine.IsArray(v) {
		el := jsArrayValues(r, v.AsObject())
		nums := make([]float32, len(el))
		for i, x := range el {
			nums[i] = parseMarginSide(r, x)
		}
		return style.Pad(nums...)
	}
	return style.Edges{}
}

func parseRadiusAttr(r *engine.Realm, v engine.Value) style.Attr {
	if v.IsNumber() {
		return style.Radius(float32(v.AsNumber()))
	}
	if engine.IsArray(v) {
		el := jsArrayValues(r, v.AsObject())
		if len(el) == 0 {
			return style.Attr{}
		}
		nums := make([]float32, len(el))
		for i, x := range el {
			nums[i], _ = valueToFloat32(x)
		}
		return style.Radius(nums[0], nums[1:]...)
	}
	return style.Attr{}
}

func parseColor(r *engine.Realm, v engine.Value) style.Color {
	if !v.IsString() {
		return style.Color{}
	}
	return parseColorString(valueToString(r, v))
}

func parseColorString(raw string) style.Color {
	s := strings.TrimSpace(raw)
	if s == "" {
		return style.Color{}
	}
	// Theme palette tokens (automatically adapt to light/dark theme!)
	switch s {
	case "transparent":
		return style.Transparent
	case "background", "bg":
		return style.Palette.Background
	case "surface":
		return style.Palette.Surface
	case "surfaceHover":
		return style.Palette.SurfaceHover
	case "surfacePressed":
		return style.Palette.SurfacePressed
	case "border":
		return style.Palette.Border
	case "borderStrong":
		return style.Palette.BorderStrong
	case "text":
		return style.Palette.Text
	case "textMuted", "muted":
		return style.Palette.TextMuted
	case "accent":
		return style.Palette.Accent
	case "accentHover":
		return style.Palette.AccentHover
	case "accentPressed":
		return style.Palette.AccentPressed
	case "accentText":
		return style.Palette.AccentText
	case "danger", "error":
		return style.Palette.Danger
	case "warning":
		return style.Palette.Warning
	case "success":
		return style.Palette.Success
	case "selection":
		return style.Palette.Selection
	case "focus":
		return style.Palette.Focus
	case "scrollbar":
		return style.Palette.Scrollbar
	case "inverse":
		return style.Palette.Inverse
	case "inverseText":
		return style.Palette.InverseText
	case "white":
		return style.RGB(255, 255, 255)
	case "black":
		return style.RGB(0, 0, 0)
	}
	if strings.HasPrefix(s, "#") {
		if c, err := style.ParseHex(s); err == nil {
			return c
		}
		return style.Color{}
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "rgba(") && strings.HasSuffix(lower, ")") {
		parts := strings.Split(lower[5:len(lower)-1], ",")
		if len(parts) == 4 {
			rv, _ := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			gv, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			bv, _ := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			av, _ := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			return style.RGBA(clampU8(rv), clampU8(gv), clampU8(bv), float32(av))
		}
	}
	if strings.HasPrefix(lower, "rgb(") && strings.HasSuffix(lower, ")") {
		parts := strings.Split(lower[4:len(lower)-1], ",")
		if len(parts) == 3 {
			rv, _ := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			gv, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			bv, _ := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			return style.RGB(clampU8(rv), clampU8(gv), clampU8(bv))
		}
	}
	return style.Color{}
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func parseAxis(s string) style.Axis {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "horizontal", "row":
		return style.Horizontal
	case "stacked", "stack":
		return style.Stacked
	default:
		return style.Vertical
	}
}

func parseAlignment(s string) style.Alignment {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "start", "flex-start", "left":
		return style.Start
	case "center":
		return style.Center
	case "end", "flex-end", "right":
		return style.End
	case "stretch":
		return style.Stretch
	case "between", "space-between", "spacebetween":
		return style.SpaceBetween
	case "around", "space-around", "spacearound":
		return style.SpaceAround
	case "evenly", "space-evenly", "spaceevenly":
		return style.SpaceEvenly
	default:
		return style.Start
	}
}

func parsePosition(s string) style.PositionMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "absolute":
		return style.Absolute
	default:
		return style.Relative
	}
}

func parseOverflow(s string) style.OverflowMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "clip", "hidden":
		return style.Clip
	case "scroll", "scroll-y":
		return style.Scroll
	case "scroll-x", "scrollx":
		return style.ScrollX
	case "scroll-both", "scrollboth", "both":
		return style.ScrollBoth
	case "clip-x", "clipx":
		return style.ClipX
	case "clip-y", "clipy":
		return style.ClipY
	default:
		return style.Visible
	}
}

func parseWeight(r *engine.Realm, v engine.Value) style.Weight {
	if n, ok := valueToInt(v); ok {
		return style.Weight(n)
	}
	switch strings.ToLower(strings.TrimSpace(valueToString(r, v))) {
	case "thin":
		return style.Thin
	case "light":
		return style.Light
	case "regular", "normal":
		return style.Regular
	case "medium":
		return style.Medium
	case "semibold", "semi-bold":
		return style.Weight(600)
	case "bold":
		return style.Bold
	case "black", "heavy":
		return style.Black
	default:
		return style.Regular
	}
}

func parseCursor(s string) style.CursorShape {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pointer":
		return style.CursorPointer
	case "text":
		return style.CursorText
	case "move":
		return style.CursorMove
	case "not-allowed", "notallowed":
		return style.CursorNotAllowed
	case "crosshair":
		return style.CursorCrosshair
	case "grab":
		return style.CursorGrab
	case "grabbing":
		return style.CursorGrabbing
	case "ew-resize":
		return style.CursorResizeEW
	case "ns-resize":
		return style.CursorResizeNS
	case "none":
		return style.CursorNone
	default:
		return style.CursorDefault
	}
}

func parseShadow(r *engine.Realm, v engine.Value) (style.BoxShadow, bool) {
	if !v.IsObject() {
		return style.BoxShadow{}, false
	}
	o := v.AsObject()
	var sh style.BoxShadow
	if x, err := o.GetProp(r, r.KeyFromGoString("x")); err == nil {
		sh.X, _ = valueToFloat32(x)
	}
	if y, err := o.GetProp(r, r.KeyFromGoString("y")); err == nil {
		sh.Y, _ = valueToFloat32(y)
	}
	if blur, err := o.GetProp(r, r.KeyFromGoString("blur")); err == nil {
		sh.Blur, _ = valueToFloat32(blur)
	}
	if spread, err := o.GetProp(r, r.KeyFromGoString("spread")); err == nil {
		sh.Spread, _ = valueToFloat32(spread)
	}
	if col, err := o.GetProp(r, r.KeyFromGoString("color")); err == nil {
		sh.Color = parseColor(r, col)
	}
	if inset, err := o.GetProp(r, r.KeyFromGoString("inset")); err == nil && !inset.IsUndefined() {
		sh.Inset = valueToBool(inset)
	}
	return sh, true
}
