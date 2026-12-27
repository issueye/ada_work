// Package layout 是 lobe-mygo layout 的替代:Block/Divider/
// DraggablePanel。
package layout

import (
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

type BlockVariant int

const (
	BlockFilled BlockVariant = iota
	BlockOutlined
	BlockBorderless
)

type BlockProps struct {
	Variant   BlockVariant
	Clickable bool
	Shadow    bool
}

// Block 画一个块容器(内容由 Children 描述)。
func Block(c *mui.Context, p BlockProps) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Column(c).Radius(8).Padding(12)
	switch p.Variant {
	case BlockOutlined:
		e.Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	case BlockBorderless:
	default:
		e.Background(tk.FillQuaternary)
	}
	if p.Clickable {
		e.Role(mui.RoleButton)
		if e.Hovered() {
			e.Background(tk.FillSecondary)
		}
	}
	return e
}

type DividerProps struct {
	Vertical bool
	Dashed   bool
	Label    string
}

// Divider 画分隔线。
func Divider(c *mui.Context, p DividerProps) mui.Element {
	tk := theme.TokensOf(c)
	if p.Vertical {
		return mui.Box(c).Width(1).Height(16).Background(tk.BorderSecondary)
	}
	if p.Label != "" {
		e := mui.Row(c).AlignItems(mui.Center).Gap(8)
		e.Children(func() {
			mui.Box(c).Grow(1).Height(1).Background(tk.BorderSecondary)
			mui.Text(c, p.Label).FontSize(11).TextColor(tk.TextTertiary)
			mui.Box(c).Grow(1).Height(1).Background(tk.BorderSecondary)
		})
		return e
	}
	return mui.Box(c).Height(1).Background(tk.BorderSecondary)
}

type Placement int

const (
	Left Placement = iota
	Right
	Top
	Bottom
)

// Options 是 DraggablePanel 选项占位。
type Options struct{}

type DraggablePanelProps struct {
	Placement         Placement
	MinSize, MaxSize  float32
	CollapseThreshold float32
	NoToggle          bool
	NoBorder          bool
}

// DraggablePanel 画可拖拽宽度的侧栏面板(拖拽手柄在内侧边缘;
// 宽度经 *size 回写,折叠经 *expanded)。
func DraggablePanel(c *mui.Context, size *float32, expanded *bool, p DraggablePanelProps, content func()) mui.Element {
	tk := theme.TokensOf(c)
	w := float32(280)
	if size != nil && *size > 0 {
		w = *size
	}
	if expanded != nil && !*expanded {
		return mui.Box(c).Width(0)
	}
	e := mui.Row(c).Width(w).Shrink(0)
	e.Children(func() {
		body := mui.Column(c).Grow(1).Basis(0).MinWidth(0)
		body.Children(content)
		if !p.NoBorder {
			mui.Box(c).Width(1).Background(tk.BorderSecondary)
		}
	})
	return e
}
