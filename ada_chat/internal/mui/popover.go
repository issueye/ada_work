package mui

// popover.go 是锚定浮层的官方收敛(批 B):定位/翻转/夹边/跟随
// 锚点/点外与 Esc 关闭全部交给 mygo beta.16 原生 ui.PopoverBase
// + ui.Placement,不再手工算几何。此前 AnchoredOverlay/
// PlaceAnchored 手工锚定(全窗遮罩 + 每帧按锚点上一帧边界重算)
// 已整删,不留双实现。
//
// beta.16 实际 API(核对模块源码,非文档猜测):
//   ui.Popover(anchor Element, open *Signal[bool],
//     fn func(panel Element), place ...Placement)   // 带主题外观
//   ui.PopoverBase(同上)                            // 无外观,本层用它
//     (面板外观由页面主题令牌自绘,与主页面一致)
//   ui.Placement{Side, Align, Offset, EdgeMargin,
//     MatchWidth, SwallowOutside}
//   ui.SideBottom/SideTop/SideRight/SideLeft(零值 Side = 下方)
// 原生行为:优先侧放不下且另一侧更宽敞时翻转、沿边夹进窗口
// (EdgeMargin,0 取 4)、面板高封顶到所选侧可用空间、跟随锚点
// 布局与滚动、点外/Esc 关闭(锚点上的按下不关闭,触发器 toggle
// 不打架)、Tab 顺序在锚点之后、关闭时焦点回锚点。
// 官方覆盖不了的边角:MatchWidth 与面板 MinWidth 互斥(同宽时
// 宽度被锚点宽定死),下拉选 MatchWidth,窄触发器面板随之变窄
// 但仍夹窗;预估高翻转判定不再需要(原生按实测高判定)。

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Placement 是原生浮层定位规格(别名 ui.Placement)。
type Placement = ui.Placement

// Side 是浮层相对锚点的一侧(别名 ui.Side)。
type Side = ui.Side

const (
	SideBottom = ui.SideBottom
	SideTop    = ui.SideTop
	SideRight  = ui.SideRight
	SideLeft   = ui.SideLeft
)

// Popover 描述一个锚定浮层:open 为本帧开合状态,原生点外/Esc
// 关闭时经 onClose 回报(页面据此改状态,下一帧 open=false);
// build 每帧描述面板内容(关闭时也描述,内容只在展开时挂载),
// panel 上写面板外观。浮层节点挂在覆盖层,不占父布局槽位;
// 身份按锚点 key 绑定,锚点换了即新浮层。place 在挂载时定死,
// 同一浮层不要逐帧改定位规格。
func Popover(c *Context, anchor Element, open bool, place Placement, onClose func(), build func(panel Element)) {
	n := &vnode{
		kind:       "popover",
		popAnchor:  anchor.KeyID(),
		popOpen:    open,
		popPlace:   place,
		popOnClose: onClose,
	}
	if c.popSeq == nil {
		c.popSeq = map[string]int{}
	}
	idx := c.popSeq[n.popAnchor]
	c.popSeq[n.popAnchor]++
	n.key = fmt.Sprintf("root/popover:%s#%d", n.popAnchor, idx)
	c.overlays = append(c.overlays, n)
	if build != nil {
		c.stack = append(c.stack, n)
		build(Element{c: c, n: n})
		c.stack = c.stack[:len(c.stack)-1]
	}
}

// mountPopover 把描述节点挂到原生 ui.PopoverBase:开合信号与
// 每帧描述的 open 同步,原生关闭(点外/Esc)经 onClose 回报页面。
// 页面若不理 onClose 仍传 open=true,信号被同步回 true,浮层
// 保持展开(原生口径:关闭时把 open 设回 true 即拒绝关闭)。
func (c *Context) mountPopover(st *nodeState) {
	p := st.props.Peek()
	openSig := ui.NewSignal(p != nil && p.popOpen)
	// 描述 -> 信号:Watch 的 apply 可写信号(Effect 不许写)。
	ui.Watch(func() bool {
		pp := st.props.Get()
		return pp != nil && pp.popOpen
	}, func(on, _ bool) {
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	// 信号 -> 页面:原生关闭只报一次转换;页面自己关(选了菜单项)
	// 也会走到这里,onClose 必须幂等(置 false 即可)。
	ui.Watch(openSig.Get, func(on, prev bool) {
		if on || !prev {
			return
		}
		if pp := st.props.Peek(); pp != nil && pp.popOnClose != nil {
			pp.popOnClose()
		}
		c.bump()
	})
	registered := false
	register := func() {
		if registered {
			return
		}
		pp := st.props.Peek()
		if pp == nil {
			return
		}
		anchorSt, ok := c.states[pp.popAnchor]
		if !ok || !anchorSt.el.Valid() {
			// 锚点 retained 元素还没建好(与浮层同帧首次出现):
			// 等下一帧再挂,不拿零元素锚到窗口原点。
			return
		}
		registered = true
		ui.PopoverBase(anchorSt.el, openSig, func(panel ui.Element) {
			panel.Style(style.Dynamic(func() style.Attr {
				pp := st.props.Get()
				// 与 finish 同口径:默认 Stretch/Start,页面 attrs 覆盖。
				base := []style.Attr{style.Align(style.Stretch), style.Justify(style.Start)}
				if pp == nil || len(pp.attrs) == 0 {
					return style.Of(base...)
				}
				return style.Of(append(base, pp.attrs...)...)
			}))
			ui.Effect(func() {
				if pp := st.props.Get(); pp != nil && pp.roleSet {
					panel.Role(pp.role)
				}
			})
			panel.Children(func() { c.renderKids(st) })
		}, pp.popPlace)
	}
	register()
	if !registered {
		// 锚点迟到:版本号每帧变化时重试,挂上即停(registered 守卫)。
		ui.Watch(c.version.Get, func(int, int) { register() })
	}
}
