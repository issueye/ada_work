package lobeui

// render.go:把 ada_t widget 树映射到 Onevra 组件(而非仅套主题的 mygo 基础控件)。
//
// 包路径与 Backend 名称保留以兼容已有调用方;核心控件已切换为 Onevra:
//   - 容器 Column / Row:布局属性复用 mygoui.ApplyLayout,递归渲染子节点,容器 click 与 mygoui 同规则;
//   - Text:Onevra Text(字号/粗体/颜色/对齐保留);
//   - Button / PrimaryButton:Onevra Button(Outline/Primary),click 事件回传。
//
// 其余 tag 交给 mygoui 重放(同样已使用 Onevra TextBox/Switch/Checkbox/Tabs 等)。

import (
	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/backend/mygoui"
	"github.com/issueye/ada_t/widget"
)

// renderLobeNode 把 n 渲染为 lobe-mygo 组件;未映射 tag 回退 mygoui 重放。
func renderLobeNode(c *ui.Context, n *widget.Node, slot string, dispatch backend.DispatchFunc, fallback *mygoui.Renderer) ui.Element {
	if n == nil {
		return ui.Element{}
	}
	switch n.Tag {
	case "Column", "Row":
		var el ui.Element
		if n.Tag == "Column" {
			el = ui.Column(c)
		} else {
			el = ui.Row(c)
		}
		el = mygoui.ApplyLayout(el, n.Props)
		el.Children(func() {
			for _, ch := range n.Children {
				renderLobeNode(c, ch, slot, dispatch, fallback)
			}
		})
		// 与 mygoui 一致:只有显式绑定 click 的容器才注册可点击命中。
		if n.Events["click"] != "" && el.Clicked() {
			fireClickLobe(n, slot, dispatch)
		}
		return applySiv(el, n)

	case "Text":
		el := components.Text(c, n.Text()).Element
		if v, ok := pfloat(n.Props, "font-size"); ok {
			el = el.FontSize(float32(v))
		}
		if pbool(n.Props, "bold") {
			el = el.FontWeight(600)
		}
		if v, ok := n.Props["color"].(string); ok {
			el = el.TextColor(mygoui.ParseColor(v))
		}
		if v, ok := n.Props["align"].(string); ok {
			el = el.TextAlign(mygoui.ParseAlign(v))
		}
		el = mygoui.ApplyLayout(el, n.Props)
		return applySiv(el, n)

	case "Button", "PrimaryButton":
		variant := components.ButtonOutline
		if n.Tag == "PrimaryButton" {
			variant = components.ButtonPrimary
		}
		el := components.Button(c, n.Text(), variant)
		el = mygoui.ApplyLayout(el, n.Props)
		if el.Clicked() {
			fireClickLobe(n, slot, dispatch)
		}
		return applySiv(el, n)

	default:
		// 未映射 tag 回退 mygoui(mygoui 自行递归子节点;保留 a-model/事件/布局完整语义)。
		fallback.Render(c, slot, n)
		return ui.Element{}
	}
}

func applySiv(el ui.Element, n *widget.Node) ui.Element {
	if n.ScrollIntoView {
		return el.ScrollIntoView()
	}
	return el
}

func fireClickLobe(n *widget.Node, winID string, fire backend.DispatchFunc) {
	if hid, ok := n.Events["click"]; ok && hid != "" {
		fire(winID, hid, nil)
	}
}

func pfloat(props map[string]any, key string) (float64, bool) {
	v, ok := props[key]
	if !ok {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}

func pbool(props map[string]any, key string) bool {
	v, ok := props[key].(bool)
	return ok && v
}
