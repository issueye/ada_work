package mygoui

// widget 属性 → mygo style 属性的映射(retained 版 applyLayout)。
// 每个节点的元素挂一层 s.Dynamic:props 变了整层重算,去掉的属性
// 随之消失(merge 式 Style 做不到),没变的属性由引擎逐项比对。

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/internal/colorval"
	"github.com/issueye/ada_t/widget"
)

// StyleFor 导出属性→样式映射(供外部渲染后端在 mygo 元素上复用)。
func StyleFor(tag string, props map[string]any) s.Attr { return styleFor(tag, props) }

// ParseColor 导出颜色解析(命名色 / #rrggbb / #rrggbbaa)。
func ParseColor(v string) s.Color { return parseColor(v) }

// ParseAlign 导出对齐解析。
func ParseAlign(v string) s.Alignment { return parseAlign(v) }

// styleFor 把节点 props 映射成一束 style 属性。tag 决定文本类属性
// (font-size/bold/color/align 等只对 Text/Icon 生效,align 对容器是
// 子项对齐、对 Text 是行内对齐)。
func styleFor(tag string, props map[string]any) s.Attr {
	var attrs []s.Attr
	add := func(a s.Attr) { attrs = append(attrs, a) }

	// Checkbox/Switch/Rating 是内容宽控件:在 Column 里被拉满宽会让
	// 空白区也吃点击(且 Tester 按标签点中部会落空),默认靠 start。
	if tag == "Checkbox" || tag == "Switch" || tag == "Rating" {
		if _, hasGrow := props["grow"]; !hasGrow && !propBool(props, "fill") && !propBool(props, "fill-x") {
			if _, hasWidth := props["width"]; !hasWidth {
				add(s.AlignSelf(s.Start))
			}
		}
	}
	if propBool(props, "fill") {
		add(s.Width(s.Fill))
		add(s.Height(s.Fill))
	}
	if propBool(props, "fill-x") {
		add(s.Width(s.Fill))
	}
	if propBool(props, "fill-y") {
		add(s.Height(s.Fill))
	}
	if propBool(props, "center") {
		if isContainer(tag) {
			add(s.Align(s.Center))
			add(s.Justify(s.Center))
		} else {
			add(s.AlignSelf(s.Center))
		}
	}
	if v, ok := propFloat(props, "gap"); ok {
		add(s.Gap(float32(v)))
	}
	if v, ok := propFloat(props, "gap-x"); ok {
		add(s.GapX(float32(v)))
	}
	if v, ok := propFloat(props, "gap-y"); ok {
		add(s.GapY(float32(v)))
	}
	if v, ok := props["padding"]; ok {
		if a, ok := paddingAttr(v); ok {
			add(a)
		}
	}
	if v, ok := propFloat(props, "grow"); ok {
		add(s.Grow(float32(v)))
	}
	if v, ok := props["align"].(string); ok && tag != "Text" {
		add(s.Align(parseAlign(v)))
	}
	if v, ok := props["justify"].(string); ok {
		add(s.Justify(parseAlign(v)))
	}
	if v, ok := props["cursor"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "pointer":
			add(s.Cursor(s.CursorPointer))
		case "text":
			add(s.Cursor(s.CursorText))
		case "default":
			add(s.Cursor(s.CursorDefault))
		}
	}
	if v, ok := props["background"].(string); ok {
		add(s.Background(parseColor(v)))
	}
	if tag == "Divider" {
		if v, ok := props["color"].(string); ok {
			add(s.Background(parseColor(v)))
		}
	}
	if v, ok := props["hover-background"].(string); ok {
		add(s.Hover(s.Background(parseColor(v))))
	}
	if v, ok := propFloat(props, "radius"); ok {
		add(s.Radius(float32(v)))
	}
	if w, ok := propFloat(props, "border"); ok && w > 0 {
		edge := s.RGB(200, 200, 200)
		if v, ok := props["border-color"].(string); ok {
			edge = parseColor(v)
		}
		add(s.BorderWidth(float32(w)))
		add(s.BorderColor(edge))
	}
	if propBool(props, "clip") {
		add(s.Overflow(s.Clip))
	}
	if v, ok := propFloat(props, "opacity"); ok {
		add(s.Opacity(float32(v)))
	}
	if v, ok := propFloat(props, "z-index"); ok {
		add(s.ZIndex(int(v)))
	}
	if a, ok := shadowAttr(props); ok {
		add(a)
	}
	attrs = append(attrs, sizeAttrs(props)...)
	attrs = append(attrs, transformAttrs(props)...)
	if tag == "Text" || tag == "Icon" {
		attrs = append(attrs, textAttrs(tag, props)...)
	}
	if a, ok := transitionAttr(props); ok {
		add(a)
	}
	if len(attrs) == 0 {
		return s.Attr{}
	}
	return s.Of(attrs...)
}

func isContainer(tag string) bool {
	switch tag {
	case "Column", "Row", "Scroll", "Modal", "Popover":
		return true
	}
	return false
}

// textAttrs 是 Text/Icon 的字体与颜色属性;hover-color 走 s.Hover 层,
// 不再每帧查 Hovered()。
func textAttrs(tag string, props map[string]any) []s.Attr {
	var attrs []s.Attr
	// font-family 只对 Text 生效：终端/代码类界面需要等宽字体（如
	// "monospace" 或具体族名），缺省仍走宿主界面字体。
	if tag == "Text" {
		if v, ok := props["font-family"].(string); ok && v != "" {
			attrs = append(attrs, s.Font(v))
		}
	}
	if v, ok := propFloat(props, "font-size"); ok {
		attrs = append(attrs, s.FontSize(float32(v)))
		if tag == "Icon" {
			attrs = append(attrs, s.Width(float32(v)), s.Height(float32(v)))
		}
	}
	if tag == "Icon" {
		if v, ok := propFloat(props, "size"); ok {
			attrs = append(attrs, s.Width(float32(v)), s.Height(float32(v)))
		}
	}
	if propBool(props, "bold") {
		attrs = append(attrs, s.FontWeight(s.Bold))
	}
	if v, ok := propFloat(props, "font-weight"); ok {
		attrs = append(attrs, s.FontWeight(int(v)))
	}
	if propBool(props, "italic") {
		attrs = append(attrs, s.Italic(true))
	}
	if propBool(props, "underline") {
		attrs = append(attrs, s.Underline(true))
	}
	if v, ok := props["color"].(string); ok {
		attrs = append(attrs, s.TextColor(parseColor(v)))
	}
	if v, ok := props["hover-color"].(string); ok {
		attrs = append(attrs, s.Hover(s.TextColor(parseColor(v))))
	}
	if tag == "Text" {
		if v, ok := props["align"].(string); ok {
			attrs = append(attrs, s.TextAlign(parseAlign(v)))
		}
		if propBool(props, "single-line") {
			attrs = append(attrs, s.SingleLine(true))
		}
		if v, ok := propFloat(props, "max-lines"); ok && v > 0 {
			attrs = append(attrs, s.MaxLines(int(v)))
		}
		if v, ok := propFloat(props, "line-height"); ok {
			attrs = append(attrs, s.LineHeight(float32(v)))
		}
	}
	return attrs
}

func sizeAttrs(props map[string]any) []s.Attr {
	var attrs []s.Attr
	if p, ok := propPercent(props, "width"); ok {
		attrs = append(attrs, s.Width(s.Percent(p)))
	} else if v, ok := propFloat(props, "width"); ok {
		attrs = append(attrs, s.Width(float32(v)))
	}
	if p, ok := propPercent(props, "height"); ok {
		attrs = append(attrs, s.Height(s.Percent(p)))
	} else if v, ok := propFloat(props, "height"); ok {
		attrs = append(attrs, s.Height(float32(v)))
	}
	if v, ok := propFloat(props, "min-width"); ok {
		attrs = append(attrs, s.MinWidth(float32(v)))
	}
	if v, ok := propFloat(props, "max-width"); ok {
		attrs = append(attrs, s.MaxWidth(float32(v)))
	}
	if v, ok := propFloat(props, "min-height"); ok {
		attrs = append(attrs, s.MinHeight(float32(v)))
	}
	if v, ok := propFloat(props, "max-height"); ok {
		attrs = append(attrs, s.MaxHeight(float32(v)))
	}
	if v, ok := propFloat(props, "basis"); ok {
		attrs = append(attrs, s.Basis(float32(v)))
	}
	return attrs
}

// shadowAttr 应用 shadow/shadow2 两层阴影(卡片常见的近/远两层)。
func shadowAttr(props map[string]any) (s.Attr, bool) {
	var shadows []s.BoxShadow
	for _, spec := range []struct {
		blurKey, yKey, colorKey string
		defY                    float32
		defColor                s.Color
	}{
		{"shadow", "shadow-y", "shadow-color", 1, s.RGBA(0, 0, 0, 0.04)},
		{"shadow2", "shadow2-y", "shadow2-color", 12, s.RGBA(0, 0, 0, 0.08)},
	} {
		blur, ok := propFloat(props, spec.blurKey)
		if !ok || blur <= 0 {
			continue
		}
		y := spec.defY
		if v, ok := propFloat(props, spec.yKey); ok {
			y = float32(v)
		}
		c := spec.defColor
		if v, ok := props[spec.colorKey].(string); ok {
			c = parseColor(v)
		}
		shadows = append(shadows, s.BoxShadow{Y: y, Blur: float32(blur), Color: c})
	}
	if len(shadows) == 0 {
		return s.Attr{}, false
	}
	return s.Shadow(shadows), true
}

// applyA11y 把 TSX 容器的可访问性属性映射到元素。role/label/focusable
// 等是元素属性而非样式,用绑定跟随 props 变化:每项给一个函数绑定,
// props 里没有时给零值(不声明)。selected 用 AccessSelected(只告诉
// 读屏),不改变插件自己的强调色配色。
func applyA11y(el ui.Element, st *nodeState) ui.Element {
	props := func() map[string]any { return st.node.Get().Props }
	// Role 没有函数绑定形式:用 Effect 跟随 role 属性(零值=自动推断)。
	ui.Effect(func() {
		var role ui.AccessRole
		if v, ok := props()["role"].(string); ok && strings.TrimSpace(v) != "" {
			role = parseA11yRole(v)
		}
		el.Role(role)
	})
	el = el.Label(func() string {
		if v, ok := props()["label"].(string); ok {
			return v
		}
		return ""
	})
	el = el.Description(func() string {
		if v, ok := props()["description"].(string); ok {
			return v
		}
		return ""
	})
	// Focusable 无绑定形式:Effect 里按需设置(只开不关,focusable
	// 从 true 变回 false 的场景不存在;关掉会让 Tab 顺序跳变)。
	ui.Effect(func() {
		if propBool(props(), "focusable") {
			el.Focusable()
		}
	})
	el = el.AccessSelected(func() bool {
		p := props()
		if _, ok := p["selected"]; ok {
			return propBool(p, "selected")
		}
		return false
	})
	el = el.Expanded(func() bool {
		p := props()
		if _, ok := p["expanded"]; ok {
			return propBool(p, "expanded")
		}
		return false
	})
	return el
}

// parseA11yRole 解析 TSX role 名到 mygo 的可访问角色。只支持对自定义可点击
// 容器有意义的常见角色;未知值回退 RoleAuto(由 mygo 按行为推断)。
func parseA11yRole(v string) ui.AccessRole {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "button":
		return ui.RoleButton
	case "link":
		return ui.RoleLink
	case "listitem":
		return ui.RoleListItem
	case "tab":
		return ui.RoleTab
	case "tablist":
		return ui.RoleTabList
	case "radio":
		return ui.RoleRadio
	case "checkbox":
		return ui.RoleCheckBox
	case "switch":
		return ui.RoleSwitch
	case "heading":
		return ui.RoleHeading
	case "region":
		return ui.RoleRegion
	case "status":
		return ui.RoleStatus
	case "log":
		return ui.RoleLog
	case "group":
		return ui.RoleGroup
	}
	return 0
}

func parseAlign(v string) s.Alignment {
	switch v {
	case "start":
		return s.Start
	case "center":
		return s.Center
	case "end":
		return s.End
	case "stretch":
		return s.Stretch
	case "space-between":
		return s.SpaceBetween
	case "space-around":
		return s.SpaceAround
	case "space-evenly":
		return s.SpaceEvenly
	case "baseline":
		return s.Baseline
	}
	return s.Start
}

// parseColor 支持 #rgb/#rgba/#rrggbb/#rrggbbaa 与有限命名色(令牌化之前的过渡)。
// 非法 #hex 在编译期已拒绝;这里再兜底一次,避免 s.Hex panic 带走主线程
// (动态 a-bind 的颜色值绕过了编译期校验)。
func parseColor(v string) s.Color {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "#") {
		if colorval.ValidHex(v) {
			return s.Hex(v)
		}
		return s.RGB(130, 130, 130)
	}
	switch strings.ToLower(v) {
	case "white":
		return s.RGB(255, 255, 255)
	case "black":
		return s.RGB(10, 10, 10)
	case "red":
		return s.RGB(220, 60, 60)
	case "green":
		return s.RGB(60, 170, 90)
	case "blue":
		return s.RGB(60, 110, 220)
	case "gray", "grey":
		return s.RGB(130, 130, 130)
	}
	return s.RGB(0, 0, 0)
}

// paddingAttr 支持 CSS 风格的一/二/四值:8、8,10、9,10,9,10。
func paddingAttr(v any) (s.Attr, bool) {
	switch t := v.(type) {
	case float64:
		return s.Padding(float32(t)), true
	case string:
		vals, ok := paddingValues(t)
		if !ok {
			return s.Attr{}, false
		}
		switch len(vals) {
		case 1:
			return s.Padding(vals[0]), true
		case 2:
			return s.Padding(vals[0], vals[1]), true
		default:
			return s.Padding(vals[0], vals[1], vals[2], vals[3]), true
		}
	default:
		if f, ok := propFloat(map[string]any{"v": v}, "v"); ok {
			return s.Padding(float32(f)), true
		}
	}
	return s.Attr{}, false
}

func paddingValues(v string) ([]float32, bool) {
	parts := strings.Split(v, ",")
	if len(parts) != 1 && len(parts) != 2 && len(parts) != 4 {
		return nil, false
	}
	out := make([]float32, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil, false
		}
		out = append(out, float32(f))
	}
	return out, true
}

func propFloat(props map[string]any, key string) (float64, bool) {
	switch v := props[key].(type) {
	case float64:
		return v, true
	case bool:
		// 无值属性(grow)coerce 成 true;grow=true 即 1 倍
		if v {
			return 1, true
		}
		return 0, false
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// propPercent 读取 "70%" 这种百分比尺寸;和 propFloat 分开,避免把百分比
// 误当 DIP。只接受 0–100 的有限值,超出按 100 截断。
func propPercent(props map[string]any, key string) (float32, bool) {
	v, ok := props[key].(string)
	if !ok {
		return 0, false
	}
	v = strings.TrimSpace(v)
	if !strings.HasSuffix(v, "%") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 32)
	if err != nil || f < 0 {
		return 0, false
	}
	if f > 100 {
		f = 100
	}
	return float32(f), true
}

func propBool(props map[string]any, key string) bool {
	switch v := props[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

func strProp(props map[string]any, key string) string {
	if v, ok := props[key]; ok {
		return sprintAny(v)
	}
	return ""
}

func numProp(props map[string]any, key string) float64 {
	if v, ok := propFloat(props, key); ok {
		return v
	}
	return 0
}

// nodeText 是 widget.Node.Text 的 props 版(绑定里用)。
func nodeText(n *widget.Node) string { return n.Text() }
