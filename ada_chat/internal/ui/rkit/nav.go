package rkit

// nav.go 是 onevra Tabs(下划线/分段)与 hintTip 的 retained 对应件
// (批 E 第二轮)。几何口径同 onevra 原件:页签高 30/横向内边距 12/
// 圆角 6/图标 14/字号 13;悬停与分段底走中性灰 FillTertiary
// (设计稿 v2,靛蓝不做大面积淡底)。
//
// 页签语义(UI v2 批3 S1-4):RoleTabList+RoleTab+
// AccessSelected/Checked,整条一个 Tab 停靠点(FocusGroup),
// 左右/Home/End 移焦点并同步选中(自动激活,同侧栏模式
// 分段口径:OnKey 先选中再放行给 FocusGroup 移焦点);
// badge 计数进无障碍名文字等价,不只靠视觉小字/色点。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/theme"
)

// TabItem 是页签条的一项;Value 是回调键,Selected 进快照折算。
// Badge 是计数徽标可见文案(如 "2"),BadgeLabel 是它的文字
// 等价(如 "2 个活跃"),拼进页签无障碍名;BadgeLabel 空时
// 用 Badge 原文。
type TabItem struct {
	Value      string
	Label      string
	Icon       *ui.SVG
	Selected   bool
	Badge      string
	BadgeLabel string
}

// ariaLabel 是页签无障碍名:标签 + badge 文字等价。
func (it TabItem) ariaLabel() string {
	badge := it.BadgeLabel
	if badge == "" {
		badge = it.Badge
	}
	if badge == "" {
		return it.Label
	}
	return it.Label + "（" + badge + "）"
}

// PageTabs 是页面分区页签条(onevra TabsUnderline 对应件):选中只
// 变字色,未选悬停淡底。items 在绑定里读快照折算,页签进 For 按
// Value 复用,选中变化只重建受影响页签。
func PageTabs(tk *ui.Signal[*theme.Tokens], label string, items func() []TabItem, onPick func(string)) {
	ui.Row().Label(label).Role(ui.RoleTabList).FocusGroup(ui.Horizontal).Style(
		s.Align(s.Center), s.Gap(2), s.Wrap(true),
	).Children(func() {
		ui.For(items, func(it TabItem) string { return it.Value }, func(it TabItem) {
			tab(tk, it, false, items, onPick)
		})
	})
}

// Segmented 是分段选择条(onevra TabsSegmented 对应件):淡底轨道 +
// 选中容器底。用于文档查看方式、主题三选等小集合。
func Segmented(tk *ui.Signal[*theme.Tokens], label string, items func() []TabItem, onPick func(string)) {
	ui.Row().Label(label).Role(ui.RoleTabList).FocusGroup(ui.Horizontal).Style(
		s.Align(s.Center), s.Gap(2), s.Radius(6), s.Padding(2), s.NoShrink(true),
		Bg(tk, func(t *theme.Tokens) s.Color { return t.FillTertiary }),
	).Children(func() {
		ui.For(items, func(it TabItem) string { return it.Value }, func(it TabItem) {
			tab(tk, it, true, items, onPick)
		})
	})
}

func tab(tk *ui.Signal[*theme.Tokens], it TabItem, segmented bool,
	items func() []TabItem, onPick func(string)) {
	el := FocusRing(ui.ButtonBase().Label(it.ariaLabel()).Role(ui.RoleTab).
		AccessSelected(it.Selected).Checked(it.Selected).
		OnClick(func() { onPick(it.Value) }))
	el.OnKey(func(ev ui.KeyEvent) bool {
		TabKeyPick(ev, items, it.Value, onPick)
		return false // 放行:FocusGroup 把焦点移到目标页签
	})
	el.Style(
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
					s.Hover(s.Background(t.FillTertiary), s.TextColor(t.Text)))
			}
		}),
	).Children(func() {
		if it.Icon != nil {
			ui.Icon(it.Icon).Style(s.Width(14), s.Height(14), s.NoShrink(true))
		}
		ui.Text(it.Label).Style(s.FontSize(13), s.SingleLine(true))
		if it.Badge != "" {
			ui.Text(it.Badge).Style(s.FontSize(12), s.SingleLine(true),
				Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
	})
}

// TabKeyPick 是页签方向键自动激活:左右循环、Home/End 到
// 首尾,选中目标页签;焦点移动归 FocusGroup(调用方 OnKey
// 返回 false 放行)。items 在按键时现读(快照最新序)。
// 返回是否选中了目标(非方向键/单页签返回 false)。
func TabKeyPick(ev ui.KeyEvent, items func() []TabItem,
	current string, onPick func(string)) bool {
	if ev.Mods != 0 {
		return false
	}
	list := ui.Untrack(items)
	if len(list) < 2 {
		return false
	}
	at := -1
	for i, it := range list {
		if it.Value == current {
			at = i
			break
		}
	}
	if at < 0 {
		return false
	}
	to := -1
	switch ev.Key {
	case ui.KeyRight, ui.KeyDown:
		to = (at + 1) % len(list)
	case ui.KeyLeft, ui.KeyUp:
		to = (at - 1 + len(list)) % len(list)
	case ui.KeyHome:
		to = 0
	case ui.KeyEnd:
		to = len(list) - 1
	default:
		return false
	}
	onPick(list[to].Value)
	return true
}

// TabIndexPick 是定序页签(检查器/看板/工作台自绘页签行)
// 的方向键自动激活:按下标循环/Home/End 选中目标下标,
// 焦点移动归所在行 FocusGroup。返回是否选中了目标。
func TabIndexPick(ev ui.KeyEvent, count, current int,
	onPick func(int)) bool {
	if ev.Mods != 0 || count < 2 || current < 0 || current >= count {
		return false
	}
	to := -1
	switch ev.Key {
	case ui.KeyRight, ui.KeyDown:
		to = (current + 1) % count
	case ui.KeyLeft, ui.KeyUp:
		to = (current - 1 + count) % count
	case ui.KeyHome:
		to = 0
	case ui.KeyEnd:
		to = count - 1
	default:
		return false
	}
	onPick(to)
	return true
}

// HintTip 是标签旁的说明提示图标(hintTip 对应件):悬停/聚焦经
// tooltip 展示完整说明,不占可见文案行。
func HintTip(tk *ui.Signal[*theme.Tokens], text string) {
	if text == "" {
		return
	}
	FocusRing(ui.ButtonBase().Label("查看说明").Tooltip(text)).Style(
		s.Width(28), s.Height(28), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.TextColor(t.TextTertiary),
				s.Hover(s.Background(t.FillTertiary), s.TextColor(t.Text)))
		}),
	).Children(func() {
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14), s.NoShrink(true))
	})
}
