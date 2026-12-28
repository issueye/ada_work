package mui

// popover.go 是锚定浮层的统一几何:下拉/菜单类面板必须贴锚点
// (触发器)定位,不得写死窗口坐标。此前 onevra/field 两处下拉把
// 面板写死 Right(12).Top(48),真机上漂移到窗口右上角与字段脱离
// (截图 image-1556ee39);根因在替代件没用锚点几何,不是坐标系。
// 本文件提供纯几何函数(可单测)+ AnchoredOverlay 原语,所有
// 下拉/弹出菜单共用:下方对齐、空间不足翻上、左右夹进窗口、
// 高度封顶(内容滚动由调用方在面板内放 Scroll)。

// AnchoredOptions 描述锚定面板的尺寸诉求。
type AnchoredOptions struct {
	// Width 是面板宽;0 表示与锚点同宽,<0 表示按内容自适应
	// (用户菜单:宽由内容定,左缘贴锚点并夹进窗口)。
	Width float32
	// MinWidth 是面板最小宽(窄触发器下拉不至于挤成一条)。
	MinWidth float32
	// Height 是面板预估高(翻转判定用);上一帧实测高更大时以
	// 实测为准,预估偏小只影响首帧翻转,下一帧自会校正。
	Height float32
	// MaxHeight 是面板高上限;0 表示只受窗口可用空间限制。
	MaxHeight float32
	// PreferAbove 表示优先在锚点上方展开(侧栏底部用户菜单);
	// 上方放不下且下方更宽敞时仍翻下。
	PreferAbove bool
	// Gap 是面板与锚点的间距;0 取 4。
	Gap float32
	// Margin 是面板与窗口边缘的最小距离;0 取 8。
	Margin float32
}

// PanelGeometry 是 PlaceAnchored 的结果(窗口坐标)。
type PanelGeometry struct {
	Left      float32
	Top       float32
	Width     float32 // <0 表示自适应宽(不写 Width 属性)
	MaxHeight float32
	Above     bool
}

// PlaceAnchored 计算锚定面板几何:左缘与锚点对齐并夹进窗口,
// 优先方向放不下且另一侧更宽敞时翻转,MaxHeight 封顶到所选
// 侧可用空间,面板永不溢出窗口上下左右。
func PlaceAnchored(anchor Rect, winW, winH float32, o AnchoredOptions) PanelGeometry {
	gap := o.Gap
	if gap == 0 {
		gap = 4
	}
	margin := o.Margin
	if margin == 0 {
		margin = 8
	}
	width := o.Width
	if width == 0 {
		width = anchor.W
	}
	if width > 0 {
		if width < o.MinWidth {
			width = o.MinWidth
		}
		if max := winW - 2*margin; width > max {
			width = max
		}
		if width < 0 {
			width = 0
		}
	}
	left := anchor.X
	if left < margin {
		left = margin
	}
	if width > 0 {
		if max := winW - margin - width; left > max {
			left = max
		}
		if left < margin {
			left = margin
		}
	}

	belowTop := anchor.Y + anchor.H + gap
	belowSpace := winH - margin - belowTop
	aboveSpace := anchor.Y - gap - margin
	if belowSpace < 0 {
		belowSpace = 0
	}
	if aboveSpace < 0 {
		aboveSpace = 0
	}
	above := o.PreferAbove
	// 优先侧放不下预估高、且另一侧更宽敞才翻转;两侧都放不下
	// 时选更宽敞的一侧并靠 MaxHeight+滚动收尾。
	if above && o.Height > aboveSpace && belowSpace > aboveSpace {
		above = false
	}
	if !above && o.Height > belowSpace && aboveSpace > belowSpace {
		above = true
	}
	space := belowSpace
	if above {
		space = aboveSpace
	}
	maxH := space
	if o.MaxHeight > 0 && maxH > o.MaxHeight {
		maxH = o.MaxHeight
	}
	top := belowTop
	if above {
		h := o.Height
		if h > maxH {
			h = maxH
		}
		top = anchor.Y - gap - h
		if top < margin {
			top = margin
		}
	}
	return PanelGeometry{Left: left, Top: top, Width: width, MaxHeight: maxH, Above: above}
}

// AnchoredOverlay 在锚点旁画一层锚定面板:全窗遮罩点外关闭、
// Esc 关闭,面板几何每帧按锚点上一帧边界重算——窗口缩放经
// Size 信号触发重跑描述后自动跟随;遮罩盖住下层,展开期间
// 下层滚动不发生,锚点不会在面板脚下移动。锚点未挂载(边界
// 为零,如触发器已被卸载)时直接关闭,不留无主浮层。
// build 收到面板元素与可用最大高:调用方给面板上色/描边,并在
// 内容可能超高时放 Scroll 并以 maxHeight 封顶。面板的定位
// 属性(Absolute/Left/Top/Width/MaxHeight)由本函数在 build
// 之后统一写入,调用方不要再写。
func AnchoredOverlay(c *Context, anchor Element, open *bool, o AnchoredOptions, build func(panel Element, maxHeight float32)) {
	if open == nil || !*open {
		return
	}
	b := anchor.Bounds()
	if b.W <= 0 || b.H <= 0 {
		// 锚点还没挂载或已卸载:关掉,避免面板漂到默认位置。
		*open = false
		c.Invalidate()
		return
	}
	winW, winH := c.Size()
	Overlay(c, func() {
		scrim := Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if scrim.Clicked() {
			*open = false
			c.Invalidate()
		}
		panel := Column(c).ZIndex(10)
		panel.n.role, panel.n.roleSet = RolePopup, true
		// 上一帧实测尺寸:预估高/自适应宽的翻转与夹边以实测校正。
		prev := panel.Bounds()
		opts := o
		if prev.H > opts.Height {
			opts.Height = prev.H
		}
		geo := PlaceAnchored(b, winW, winH, opts)
		if geo.Width < 0 && prev.W > 0 {
			// 自适应宽但已知实测宽:右缘溢出时左移夹进窗口。
			if max := winW - 8 - prev.W; geo.Left > max && max >= 8 {
				geo.Left = max
			}
		}
		if build != nil {
			build(panel, geo.MaxHeight)
		}
		panel.Absolute().Left(geo.Left).Top(geo.Top).MaxHeight(geo.MaxHeight).Clip()
		if geo.Width > 0 {
			panel.Width(geo.Width)
		}
		if c.Shortcut(0, KeyEscape) {
			*open = false
			c.Invalidate()
		}
	})
}
