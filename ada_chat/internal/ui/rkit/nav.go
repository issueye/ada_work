package rkit

// nav.go 是 onevra Tabs(下划线/分段)与 hintTip 的 retained 对应件
// (批 E 第二轮)。几何口径同 onevra 原件:页签高 30/横向内边距 12/
// 圆角 6/图标 14/字号 13;悬停与分段底走 PrimaryFillQuaternary 轴
// (背景配色守卫口径,不照抄原件的中性填充)。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
)

// TabItem 是页签条的一项;Value 是回调键,Selected 进快照折算。
type TabItem struct {
	Value    string
	Label    string
	Icon     *ui.SVG
	Selected bool
}

// PageTabs 是页面分区页签条(onevra TabsUnderline 对应件):选中只
// 变字色,未选悬停淡底。items 在绑定里读快照折算,页签进 For 按
// Value 复用,选中变化只重建受影响页签。
func PageTabs(tk *ui.Signal[*theme.Tokens], label string, items func() []TabItem, onPick func(string)) {
	ui.Row().Label(label).Role(ui.RoleTabList).Style(
		s.Align(s.Center), s.Gap(2), s.Wrap(true),
	).Children(func() {
		ui.For(items, func(it TabItem) string { return it.Value }, func(it TabItem) {
			tab(tk, it, false, onPick)
		})
	})
}

// Segmented 是分段选择条(onevra TabsSegmented 对应件):淡底轨道 +
// 选中容器底。用于文档查看方式、主题三选等小集合。
func Segmented(tk *ui.Signal[*theme.Tokens], label string, items func() []TabItem, onPick func(string)) {
	ui.Row().Label(label).Role(ui.RoleTabList).Style(
		s.Align(s.Center), s.Gap(2), s.Radius(8), s.Padding(2), s.NoShrink(true),
		Bg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryFillQuaternary }),
	).Children(func() {
		ui.For(items, func(it TabItem) string { return it.Value }, func(it TabItem) {
			tab(tk, it, true, onPick)
		})
	})
}

func tab(tk *ui.Signal[*theme.Tokens], it TabItem, segmented bool, onPick func(string)) {
	ui.ButtonBase().Label(it.Label).Role(ui.RoleTab).AccessSelected(it.Selected).
		OnClick(func() { onPick(it.Value) }).Style(
		s.Height(30), s.PaddingX(12), s.Radius(6), s.Gap(design.SpaceMD),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			switch {
			case it.Selected && segmented:
				return s.Of(s.Background(t.BgContainer), s.TextColor(t.Text))
			case it.Selected:
				return s.TextColor(t.Text)
			default:
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryFillQuaternary), s.TextColor(t.Text)))
			}
		}),
	).Children(func() {
		if it.Icon != nil {
			ui.Icon(it.Icon).Style(s.Width(14), s.Height(14), s.NoShrink(true))
		}
		ui.Text(it.Label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

// HintTip 是标签旁的说明提示图标(hintTip 对应件):悬停/聚焦经
// tooltip 展示完整说明,不占可见文案行。
func HintTip(tk *ui.Signal[*theme.Tokens], text string) {
	if text == "" {
		return
	}
	ui.ButtonBase().Label("查看说明").Tooltip(text).Style(
		s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.TextColor(t.TextTertiary),
				s.Hover(s.Background(t.PrimaryFillQuaternary), s.TextColor(t.Text)))
		}),
	).Children(func() {
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14), s.NoShrink(true))
	})
}
