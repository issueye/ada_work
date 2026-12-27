// Package feedback 是 lobe-mygo feedback 的替代:Toast/Modal/Spin
// 描述与绘制(弹窗深度 ≤1,Esc/遮罩关闭)。
package feedback

import (
	"time"

	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

type ToastType int

const (
	ToastInfo ToastType = iota
	ToastSuccess
	ToastWarning
	ToastError
)

type ToastProps struct {
	ID          string
	Title       string
	Description string
	Type        ToastType
	Timeout     time.Duration
	Action      string
	OnAction    func()
}

// ShowToast 把提示加入窗口队列,由 Toasts 绘制层呈现。
func ShowToast(c *mui.Context, p ToastProps) {
	kind := "info"
	switch p.Type {
	case ToastSuccess:
		kind = "success"
	case ToastWarning:
		kind = "warning"
	case ToastError:
		kind = "error"
	}
	c.ShowToast(p.Title, p.Description, kind, p.Action, p.OnAction)
}

type ModalProps struct {
	Title      string
	Width      float32
	OkText     string
	CancelText string
	NoFooter   bool
}

// Modal 画模态框:*open 为真时构建,确认点击当帧返回 true,
// 取消/Esc/遮罩把 *open 置 false。
func Modal(c *mui.Context, open *bool, p ModalProps, content func()) bool {
	if open == nil || !*open {
		return false
	}
	tk := theme.TokensOf(c)
	width := p.Width
	if width <= 0 {
		width = 520
	}
	ok := false
	mui.Overlay(c, func() {
		scrim := mui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(tk.BgMask.Alpha(0.45))
		if scrim.Clicked() {
			*open = false
			c.Invalidate()
		}
		panel := mui.Column(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			AlignItems(mui.Center).Justify(mui.Center)
		panel.Children(func() {
			card := mui.Column(c).Width(width).MaxWidthPercent(92).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary).Radius(12).
				Padding(20).Gap(14).TextColor(tk.Text)
			card.Role(mui.RoleDialog).Label(p.Title).Modal()
			card.OnClick(func() {})
			card.Children(func() {
				if p.Title != "" {
					mui.Text(c, p.Title).FontSize(15).FontWeight(600).TextColor(tk.Text)
				}
				if content != nil {
					content()
				}
				if !p.NoFooter {
					mui.Row(c).Justify(mui.End).Gap(8).Children(func() {
						cancel := p.CancelText
						if cancel == "" {
							cancel = "取消"
						}
						okText := p.OkText
						if okText == "" {
							okText = "确定"
						}
						cb := mui.ButtonBase(c).Label(cancel).Height(32).PaddingX(14).Radius(6).
							Border(1, tk.Border).TextColor(tk.Text).Center()
						cb.Children(func() { mui.Text(c, cancel).FontSize(13) })
						if cb.Clicked() {
							*open = false
							c.Invalidate()
						}
						ob := mui.ButtonBase(c).Label(okText).Height(32).PaddingX(14).Radius(6).
							Background(tk.BgSolid).TextColor(tk.TextLightSolid).Center()
						ob.Children(func() { mui.Text(c, okText).FontSize(13) })
						if ob.Clicked() {
							ok = true
						}
					})
				}
			})
		})
		if c.Shortcut(0, mui.KeyEscape) {
			*open = false
			c.Invalidate()
		}
	})
	return ok
}

type SpinVariant int

const (
	SpinLoader SpinVariant = iota
	SpinNetwork
)

type SpinProps struct {
	Variant    SpinVariant
	Size       theme.Size
	CustomSize float32
	Percent    *float32
	Tip        string
	Spinning   *bool
}

// Spin 画加载指示(原生 Spinner 经 Custom 挂载)。
func Spin(c *mui.Context, p SpinProps, content ...func()) mui.Element {
	size := float32(20)
	if p.Size == theme.Small {
		size = 14
	}
	if p.Size == theme.Large {
		size = 32
	}
	if p.CustomSize > 0 {
		size = p.CustomSize
	}
	e := mui.Box(c).Size(size, size)
	if p.Spinning == nil || *p.Spinning {
		e.Children(func() {
			mui.Spinner(c, size)
		})
	}
	return e
}
