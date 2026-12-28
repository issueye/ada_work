// Package rkit 是 kit/onevra 原子控件的真保留式对应件(批 E)。
//
// 批 D 试点结论:保留式单页行数变长的主因是 kit 组件没有 retained
// 对应件、每页自绘按钮/标签。本包把按钮、标签、返回键、图标键、
// 输入框、胶囊筛选、卡片与桥(快照+令牌信号)收成共享件,逐页重写
// 只写页面结构与快照折算。几何/颜色口径与 kit/onevra 原件一致
// (按钮高 28/圆角 6、标签高 20/字号 11、输入高 32),悬停/按下走
// s.Hover/s.Pressed 状态属性,不轮询。
//
// 主题:所有件收令牌信号,样式经 s.Dynamic 读它;换肤/明暗只重跑
// 样式绑定,不重建元素(不用 s.Palette 近似,皮肤包令牌不在其中)。
package rkit

import (
	"reflect"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/theme"
)

// Bridge 是 宿主帧与 retained 子树之间的桥:快照信号 + 令牌信号 +
// 计数器。宿主数据不是信号源,宿主每帧把页面要读的全部数据折算成
// 不可变快照 Push 过来;与上一份 DeepEqual 时不下发,子树零重跑。
// 动作回调宿主原有方法,写完靠 Invalidate 触发下一帧快照推送——
// 单向数据流,不双写(配方见 docs/mygo-retained-rewrite-recipe.md)。
type Bridge[S any] struct {
	Snap *ui.Signal[*S]
	Tk   *ui.Signal[*theme.Tokens]
	// Builds 是 retained 视图函数运行次数,Pushes/Skips 是快照
	// 下发/等值跳过次数。只在 UI 线程写,测试读。
	Builds int
	Pushes int
	Skips  int
}

// NewBridge 建一座桥(挂宿主 UI 字段,跨开合保留信号)。
func NewBridge[S any]() *Bridge[S] {
	return &Bridge[S]{
		Snap: ui.NewSignalFunc[*S](nil, func(a, b *S) bool {
			return reflect.DeepEqual(a, b)
		}),
		Tk: ui.NewSignalFunc[*theme.Tokens](theme.Light(), func(a, b *theme.Tokens) bool {
			return reflect.DeepEqual(a, b)
		}),
	}
}

// Push 下发一帧快照与令牌;等值跳过。返回是否下发了新快照。
func (b *Bridge[S]) Push(snap *S, tk *theme.Tokens) bool {
	if !reflect.DeepEqual(b.Tk.Peek(), tk) {
		b.Tk.Set(tk)
	}
	if reflect.DeepEqual(b.Snap.Peek(), snap) {
		b.Skips++
		return false
	}
	b.Pushes++
	b.Snap.Set(snap)
	return true
}

// Bg/Fg 是令牌颜色绑定:颜色选择函数在绑定内求值,不在视图主体
// 里读信号。
func Bg(tk *ui.Signal[*theme.Tokens], pick func(*theme.Tokens) s.Color) s.Attr {
	return s.Dynamic(func() s.Attr { return s.Background(pick(tk.Get())) })
}

func Fg(tk *ui.Signal[*theme.Tokens], pick func(*theme.Tokens) s.Color) s.Attr {
	return s.Dynamic(func() s.Attr { return s.TextColor(pick(tk.Get())) })
}

// Card 是整页列表的统一卡片面:容器底+发丝边+圆角 6,无阴影。
// focused 时强调淡底+主色描边(从别处定位进入的行)。
func Card(tk *ui.Signal[*theme.Tokens], focused bool, gap float32, children func()) {
	ui.Column().Style(
		s.Gap(gap), s.Padding(style.Pad(design.SpaceXL, design.Space2XL)),
		s.Radius(design.RadiusCard), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			bg, border := t.BgContainer, t.BorderSecondary
			if focused {
				bg, border = t.PrimaryBg, t.PrimaryText
			}
			return s.Of(s.Background(bg),
				s.BorderWidth(style.Pad(1)), s.BorderColor(border), s.BorderStyle(s.Solid))
		}),
	).Children(children)
}

// Divider 是 1px 发丝分隔线。
func Divider(tk *ui.Signal[*theme.Tokens]) {
	ui.Box().Style(s.Height(1), s.NoShrink(true), Bg(tk, func(t *theme.Tokens) s.Color {
		return t.BorderSecondary
	}))
}

// BtnVariant 是按钮语义:描边次操作/实心主操作/无底安静操作。
type BtnVariant int

const (
	BtnOutline BtnVariant = iota
	BtnPrimary
	BtnGhost
	// BtnDanger 是危险确认实心键(kit dangerPrimaryButton 口径):
	// 语义危险色填充,深色下改深色字保持高对比。
	BtnDanger
)

// Button 是 kit.Button(Small) 的 retained 对应件。
func Button(tk *ui.Signal[*theme.Tokens], label string, variant BtnVariant, onClick func()) {
	ButtonState(tk, label, variant, false, onClick)
}

// ButtonState 的 selected 只用于筛选/三态胶囊的选中态(主色实心
// 与 BtnPrimary 同外观,但语义是「当前选中」不是「主操作」)。
func ButtonState(tk *ui.Signal[*theme.Tokens], label string, variant BtnVariant, selected bool, onClick func()) {
	if selected {
		variant = BtnPrimary
	}
	ButtonEx(tk, label, label, variant, false, onClick)
}

// ButtonEx 是 Button 的全参数形态:可见文案与无障碍名可分开
// (如「修改」键读屏念「修改Agent 路径」),disabled 时不可点
// 且呈禁用态(独立设置窗单项编辑互斥口径)。
func ButtonEx(tk *ui.Signal[*theme.Tokens], label, aria string, variant BtnVariant, disabled bool, onClick func()) {
	el := ui.ButtonBase().Label(aria).Disabled(disabled)
	if !disabled {
		el.OnClick(onClick)
	}
	cursor := s.Cursor(s.CursorPointer)
	if disabled {
		cursor = s.Cursor(s.CursorNotAllowed)
	}
	el.Style(
		s.Height(28), s.PaddingX(10), s.Gap(4), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		cursor,
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if disabled {
				return s.Of(s.Cursor(s.CursorNotAllowed),
					s.TextColor(t.TextTertiary),
					s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
					s.BorderStyle(s.Solid))
			}
			switch variant {
			case BtnPrimary:
				// BgSolid 明暗反转(明色近黑/暗色近白),前景用
				// BgContainer 跟着反转;TextLightSolid 恒白在深色
				// 下白字压浅底不可读(composer 发送键同口径)。
				return s.Of(
					s.Background(t.BgSolid), s.TextColor(t.BgContainer),
					s.Hover(s.Background(t.BgSolidHover)),
					s.Pressed(s.Background(t.BgSolidActive)),
				)
			case BtnDanger:
				fg := s.RGB(255, 255, 255)
				if t.Dark {
					fg = s.Hex("#291B14")
				}
				return s.Of(
					s.Background(t.Error), s.TextColor(fg),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.Error),
					s.BorderStyle(s.Solid),
					s.Hover(s.Background(t.ErrorHover), s.BorderColor(t.ErrorHover)),
					s.Pressed(s.Background(t.ErrorActive), s.BorderColor(t.ErrorActive)),
				)
			case BtnGhost:
				return s.Of(
					s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryFillQuaternary), s.TextColor(t.Text)),
				)
			default:
				return s.Of(
					s.Background(t.BgLayout), s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
					s.BorderStyle(s.Solid),
					s.Hover(s.Background(t.PrimaryFillQuaternary)),
				)
			}
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

// BackButton 是整页页头的「返回对话」键(主色淡底+描边,口径同
// kit.BackButton)。
func BackButton(tk *ui.Signal[*theme.Tokens], label string, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Height(28), s.PaddingX(design.Space10), s.Gap(design.SpaceMD), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Radius(t.BorderRadius),
				s.Background(t.PrimaryBg),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.PrimaryBorder),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(t.PrimaryBgHover), s.BorderColor(t.PrimaryBorderHover)),
				s.Pressed(s.Background(t.PrimaryBgHover), s.BorderColor(t.PrimaryBorderHover)),
			)
		}),
	).Children(func() {
		ui.Icon(lucide.ArrowLeft()).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
		ui.Text(label).Style(s.FontSize(design.FontLabel), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
	})
}

// IconButton 是 32×32 图标动作键(kit.ActionIcon 小尺寸同命中区);
// danger 时悬停亮危险色。label 是无障碍名兼 tooltip。
func IconButton(tk *ui.Signal[*theme.Tokens], icon *ui.SVG, label string, danger bool, onClick func()) {
	IconButtonEl(tk, icon, label, danger, onClick)
}

// IconButtonEl 同 IconButton,但返回元素供 Popover 锚定(菜单触发钮)。
func IconButtonEl(tk *ui.Signal[*theme.Tokens], icon *ui.SVG, label string, danger bool, onClick func()) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).OnClick(onClick).Style(
		s.Width(32), s.Height(32), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if danger {
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.ErrorBg), s.TextColor(t.Error)))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(t.PrimaryFillQuaternary), s.TextColor(t.Text)))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true))
	})
}

// TagTone 是标签语义色调。
type TagTone int

const (
	TagNeutral TagTone = iota
	TagAccent
	TagDanger
	TagWarning
	TagSuccess
)

// Tag 是 kit.Tag 的 retained 对应件(onevra Badge 几何/色口径)。
// 悬停/标签底走 PrimaryFillQuaternary/PrimaryBg 轴,不用中性填充族
// (背景配色守卫口径)。
func Tag(tk *ui.Signal[*theme.Tokens], label string, tone TagTone) {
	ui.Row().Style(
		s.Align(s.Center), s.Gap(4), s.PaddingX(6), s.Height(20), s.Radius(4),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg, bg := t.TextSecondary, t.PrimaryFillQuaternary
			switch tone {
			case TagDanger:
				fg, bg = t.ErrorText, t.ErrorBg
			case TagWarning:
				fg, bg = t.WarningText, t.WarningBg
			case TagSuccess:
				fg, bg = t.SuccessText, t.SuccessBg
			case TagAccent:
				fg, bg = t.InfoText, t.InfoBg
			}
			return s.Of(s.Background(bg), s.TextColor(fg))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.SingleLine(true))
	})
}

// Capsule 是筛选胶囊的一项。
type Capsule struct {
	Value    string
	Label    string
	Selected bool
}

// Capsules 是胶囊筛选行:胶囊进 For,计数/选中变化只重建对应胶囊;
// 窄窗自动换行。items 在绑定里读快照信号折算。
func Capsules(tk *ui.Signal[*theme.Tokens], items func() []Capsule, onPick func(string)) {
	ui.Row().Style(s.Gap(design.SpaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
		ui.For(items, func(c Capsule) string { return c.Value }, func(c Capsule) {
			ButtonState(tk, c.Label, BtnOutline, c.Selected, func() { onPick(c.Value) })
		})
	})
}
