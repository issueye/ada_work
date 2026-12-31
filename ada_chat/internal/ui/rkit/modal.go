package rkit

// modal.go 是 kit.Modal/ModalTall 的真保留式对应件(批 E 第三轮):
// 壳走原生 ui.Dialog(open 信号驱动,Esc/遮罩关闭、焦点陷阱、
// 关闭后焦点回原处都归 mygo),面板几何/色口径与 onevra Dialog
// + kit.Modal 一致(宽由调用方、圆角 12、内边距 20、标题行 +
// 关闭键、正文滚动、底部取消/确认)。Height 是高度上限
// (UED 批4 自适应):内容少时面板按内容收缩,不再下半 45%
// 空白;内容多时顶到上限、内部滚动归调用方。窄窗全屏
// (Fullscreen)仍定高贴边。
//
// 开合真相仍在宿主 *bool:宿主帧把开合同步进 open 信号,用户
// Esc/遮罩/取消/关闭键把信号置 false,宿主经 Watch 收 onClose
// 写回 *bool——单向,不双写。确认键只回调 onConfirm,关不关由
// 宿主决定(校验失败保持打开)。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/theme"
)

// ModalSnapshot 是弹窗壳一帧要读的全部数据(宿主折算推送)。
// Body/Detail/Hint/Err 是小确认弹窗的正文槽位,内容绑定读它,
// 弹窗开着时数据变化(审批队列下一条等)直接更新不重建。
type ModalSnapshot struct {
	Title      string
	Width      float32
	Height     float32 // 高度上限(Tall 时为窗体高 80%);0 表示按内容高
	NoFooter   bool
	Bare       bool // 无壳标题行/内边距,正文自带头(任务弹窗)
	Fullscreen bool // 窄窗全屏化:圆角 0
	OkText     string
	CancelText string
	Danger     bool
	Body       string
	Detail     string
	Hint       string
	Err        string
	// CloseLabel 是标题行关闭键的无障碍名/tooltip(空=
	// 「关闭」;审批弹窗用「拒绝并关闭」明示 Esc 语义)。
	CloseLabel string
	// Banner 是面板顶部提示条(审批排队时在当前弹窗内
	// 明示,不让排队审批完全不可见)。
	Banner string
	// BackLabel 是互切来源名(非空时顶部出「‹ 返回<来源>」,
	// 点按/Esc/关闭都回来源弹窗,见宿主 modal_return.go)。
	BackLabel string
}

// Equal 是弹窗壳快照廉价等值(批2:全标量字段,桥等值判定
// 不走 reflect.DeepEqual)。
func (s *ModalSnapshot) Equal(other *ModalSnapshot) bool {
	if s == other {
		return true
	}
	if s == nil || other == nil {
		return false
	}
	return *s == *other
}

// DestructiveLabel 识别确认按钮文案是否属于不可逆/放弃性动作
// (口径同 kit.destructiveConfirmLabel,名单显式,不误染「拒绝」)。
func DestructiveLabel(label string) bool {
	switch label {
	case "删除", "确认移除", "移出", "清空", "放弃更改":
		return true
	}
	return false
}

// Modal 画保留式弹窗壳。snap 读快照信号(绑定内求值);content
// 在每次打开时构建一次;onConfirm 为确认键回调(可为 nil,
// NoFooter 时不用);onBack 为返回键回调(可为 nil,BackLabel
// 非空时才出返回键)。
func Modal(tk *ui.Signal[*theme.Tokens], open *ui.Signal[bool],
	snap func() *ModalSnapshot, content func(), onConfirm, onBack func()) {
	// DialogBase 自绘 backdrop:口径同原生 Dialog(居中+
	// 24 边距+0.4 遮罩),Fullscreen 时边距 0 全屏贴边;
	// 面板零阴影(去 AI 味),不吃原生 dialogStyle 阴影。
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Dynamic(func() s.Attr {
			pad := float32(24)
			if v := snap(); v != nil && v.Fullscreen {
				pad = 0
			}
			return s.Of(s.Align(s.Center), s.Justify(s.Center),
				s.Padding(pad),
				s.Background(s.RGBA(0, 0, 0, 0.4)))
		}))
		panel.Label(func() string {
			if v := snap(); v != nil && v.Title != "" {
				return v.Title
			}
			return "对话框"
		})
		// 初始焦点落面板本身(tabindex=-1,不进 Tab 序):
		// 不落标题行关闭键(键盘用户一开弹窗按 Enter/Space
		// 就关掉),Tab 再进正文首个控件;正文自带 AutoFocus
		// 的字段构建在后,焦点以它为准。
		panel.TabStop(false).AutoFocus(ui.FocusOptions{PreventScroll: true})
		panel.Style(s.Dynamic(func() s.Attr {
			t := tk.Get()
			v := snap()
			width := float32(520)
			if v != nil && v.Width > 0 {
				width = v.Width
			}
			padding, gap, radius := float32(20), float32(14), float32(6)
			if v != nil && v.Bare {
				padding, gap = 0, 0
				if v.Fullscreen {
					radius = 0
				}
			}
			attrs := []s.Attr{
				s.Width(width), s.MaxWidth(s.Percent(100)),
				s.Padding(padding), s.Gap(gap), s.Radius(radius),
				s.Background(t.BgLayout), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
			}
			if v != nil && v.Height > 0 {
				if v.Fullscreen {
					attrs = append(attrs, s.Height(v.Height))
				} else {
					attrs = append(attrs, s.MaxHeight(v.Height))
				}
			}
			return s.Of(attrs...)
		}))
		// 标题行:左侧标题,右侧关闭键(口径同 kit.Modal);
		// Bare 弹窗正文自带头,不画壳标题行。
		ui.Show(func() bool {
			v := snap()
			return v == nil || !v.Bare
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center),
				s.Gap(design.Space2XL), s.NoShrink(true)).Children(func() {
				ui.Text(func() string {
					if v := snap(); v != nil {
						return v.Title
					}
					return ""
				}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.DynamicOn(func() string {
					if v := snap(); v != nil {
						return v.CloseLabel
					}
					return ""
				}, func(label string) {
					if label == "" {
						label = "关闭"
					}
					IconButton(tk, lucide.X(), label, false, func() { open.Set(false) })
				})
			})
		})
		// 返回行(互切来源):Bare 弹窗自带标题行也照常出在
		// 正文上方,来源名随快照变只重建这一行。
		ui.DynamicOn(func() string {
			if v := snap(); v != nil {
				return v.BackLabel
			}
			return ""
		}, func(label string) {
			if label == "" {
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.NoShrink(true),
				s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					if v := snap(); v != nil && v.Bare {
						return s.Margin(style.Pad(8, 12, 0, 12))
					}
					return s.Attr{}
				})).Children(func() {
				Button(tk, "‹ 返回"+label, BtnGhost, func() {
					if onBack != nil {
						onBack()
					}
				})
			})
		})
		// 顶部提示条(审批排队):暖黄底+文字,不靠颜色单独
		// 传达;Bare 弹窗自带头也照常显示在正文上方。
		ui.Show(func() bool {
			v := snap()
			return v != nil && v.Banner != ""
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.NoShrink(true),
				s.Padding(style.Pad(8, 10)), s.Radius(6),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					attrs := []s.Attr{s.Background(t.WarningBg),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.WarningBorder),
						s.BorderStyle(s.Solid)}
					if v := snap(); v != nil && v.Bare {
						// Bare 壳无内边距,横幅自带边距不贴边。
						attrs = append(attrs, s.Margin(style.Pad(10, 12, 0, 12)))
					}
					return s.Of(attrs...)
				})).Children(func() {
				ui.Text(func() string {
					if v := snap(); v != nil {
						return v.Banner
					}
					return ""
				}).Style(s.FontSize(12), s.LineHeight(1.5),
					s.Grow(1), s.MinWidth(0),
					Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		})
		// 正文:有高度上限时正文列可收缩(内容少面板随之
		// 收缩、内容多顶到上限内部滚动归调用方);无上限的
		// 普通弹窗较长内容在面板内滚动,标题与底部操作
		// 始终可见。
		ui.DynamicOn(func() bool {
			v := snap()
			return v != nil && v.Height > 0
		}, func(tall bool) {
			if tall {
				ui.Column().Style(s.Shrink(1), s.MinHeight(0),
					s.Width(s.Fill)).Children(content)
			} else {
				ui.ScrollView().Style(s.Shrink(1), s.MinHeight(0),
					s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(content)
				})
			}
		})
		// 底部操作:文案/危险态变化只重建这一行,不重建正文。
		ui.DynamicOn(func() string {
			v := snap()
			if v == nil || v.NoFooter {
				return ""
			}
			danger := ""
			if v.Danger {
				danger = "!"
			}
			return v.CancelText + "\x00" + v.OkText + danger
		}, func(key string) {
			if key == "" {
				return
			}
			v := snap()
			cancel, confirm := "取消", "确定"
			variant := BtnPrimary
			if v != nil {
				if v.CancelText != "" {
					cancel = v.CancelText
				}
				if v.OkText != "" {
					confirm = v.OkText
				}
				if v.Danger {
					variant = BtnDanger
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End),
				s.Align(s.Center), s.Gap(design.SpaceLG),
				s.NoShrink(true)).Children(func() {
				Button(tk, cancel, BtnOutline, func() { open.Set(false) })
				Button(tk, confirm, variant, func() {
					if onConfirm != nil {
						onConfirm()
					}
				})
			})
		})
	})
}
