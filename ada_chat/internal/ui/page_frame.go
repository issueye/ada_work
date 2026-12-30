package ui

// page_frame.go 是主区独立页面的统一外框与页头(retained,批 E
// 收尾):主对话、记忆、插件列表、协作页、供应商页与 page.main
// 插件整页共用。去 AI 味口径:主区全幅铺开,不再套圆角卡片外框;
// 与侧栏之间只留一条发丝线,分层靠底色与分隔线。令牌走信号,
// 换肤/明暗只重跑样式绑定;侧栏开合走信号决定左发丝线。

import (
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// pageFrameMount 挂整页外框:填满主区、容器底、裁剪溢出。
func (u *UI) pageFrameMount(tk *ui.Signal[*theme.Tokens], children func()) {
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if u.sidebarOpenSig().Get() {
				attrs = append(attrs,
					s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(children)
}

// pageHeaderSpec 是主区独立页面页头的统一内容:左边标题(可带图标、
// 统计信息和说明按钮),右边动作按钮。固定高度与主对话标题栏对齐。
type pageHeaderSpec struct {
	Icon    *ui.SVG
	Title   string
	Meta    string
	Hint    string
	Actions func()
}

// pageHeaderMount 挂页头(与主对话标题栏同高)。
func (u *UI) pageHeaderMount(tk *ui.Signal[*theme.Tokens], h pageHeaderSpec) {
	ui.Row().Style(
		s.Height(chatHeaderHeight), s.NoShrink(true),
		s.Padding(style.Pad(spaceLG, space2XL, spaceLG, space2XL)),
		s.Gap(spaceLG), s.Align(s.Center),
	).Children(func() {
		if h.Icon != nil {
			ui.Icon(h.Icon).Style(s.Width(16), s.Height(16), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		}
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).
			Children(func() {
				ui.Text(h.Title).Style(s.FontSize(16), s.FontWeight(600), s.SingleLine(true), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				if h.Meta != "" {
					ui.Text(h.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				}
				if h.Hint != "" {
					rkit.HintTip(tk, h.Hint)
				}
			})
		if h.Actions != nil {
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.NoShrink(true)).Children(h.Actions)
		}
	})
}

// pageHeaderRule 是页头下发丝线。
func pageHeaderRule(tk *ui.Signal[*theme.Tokens]) {
	ui.Box().Style(s.Height(1), s.NoShrink(true),
		rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
}

// sidebarOpenSig 是侧栏开合信号(帧同步,retained 壳绑定)。
func (u *UI) sidebarOpenSig() *ui.Signal[bool] {
	if u.sidebarOpenSignal == nil {
		u.sidebarOpenSignal = ui.NewSignal(u.sidebarOpen)
	}
	return u.sidebarOpenSignal
}

// frameTkSig 是窗口令牌信号(帧同步,无桥的 retained 壳绑定)。
func (u *UI) frameTkSig() *ui.Signal[*theme.Tokens] {
	if u.frameTk == nil {
		u.frameTk = ui.NewSignal[*theme.Tokens](theme.Light())
	}
	return u.frameTk
}

// syncFrameSignals 把帧折算的令牌与侧栏开合同步进信号(等值跳过)。
func (u *UI) syncFrameSignals(tk *theme.Tokens) {
	if sig := u.frameTkSig(); sig.Peek() != tk {
		sig.Set(tk)
	}
	if sig := u.sidebarOpenSig(); sig.Peek() != u.sidebarOpen {
		sig.Set(u.sidebarOpen)
	}
}
