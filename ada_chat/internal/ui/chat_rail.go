package ui

// chat_rail.go 是对话区右侧的 40px 细轨(深色设计稿 design-dark-*)。
//
// 右侧浮层入口(任务浮层 chat.overlay.top_right 的开关、能力栏)
// 不再以彩色方块悬在消息区右上角,而是收进一条贴右缘的细轨:
// 发丝分隔线与主区分界,按钮是中性面板钮+灰图标,圆角 6。
// 窄窗不显示细轨,入口回到顶栏(任务文字钮/能力栏图标钮),
// 不挤压正文。浮层卡本身仍由插件槽位渲染,展开时贴细轨左侧。

import (
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

const (
	// chatRailWidth 是细轨宽度:32px 按钮两侧各留 4px。
	chatRailWidth float32 = 40
	// chatRailMinWindow 是显示细轨的最小窗口宽度;低于它正文优先,
	// 入口回顶栏。宽稿 1440 显示、窄稿 760 不显示。
	chatRailMinWindow float32 = 1024
)

// chatRailVisible 报告本帧是否显示右侧细轨:宽窗且有可收纳的
// 入口(能力栏或任务计划)才显示,不留空轨。
func (u *UI) chatRailVisible(c *mui.Context) bool {
	width, _ := c.Size()
	if width < chatRailMinWindow {
		return false
	}
	if u.capsAvailable() {
		return true
	}
	s := u.App.Current()
	return s != nil && s.Todo != nil && len(s.Todo.Steps) > 0
}

// chatRail 画细轨本体:任务浮层与能力栏两个中性面板钮纵向排。
func (u *UI) chatRail(c *mui.Context, tk *theme.Tokens) {
	rail := mui.Column(c).Width(chatRailWidth).Shrink(0).FillHeight().
		AlignItems(mui.Center).Gap(spaceLG).Padding(spaceLG, 0).
		Background(tk.BgContainer).
		BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary)
	rail.Children(func() {
		if s := u.App.Current(); s != nil && s.Todo != nil && len(s.Todo.Steps) > 0 {
			u.chatRailButton(c, tk, lucide.ListTodo(), "任务浮层", u.todoOverlayOpen, func() {
				u.todoOverlayOpen = !u.todoOverlayOpen
			})
		}
		if u.capsAvailable() {
			icon, label := lucide.PanelRightOpen(), "展开能力栏"
			if u.capsOpen {
				icon, label = lucide.PanelRightClose(), "收起能力栏"
			}
			u.chatRailButton(c, tk, icon, label, u.capsOpen, func() {
				u.capsOpen = !u.capsOpen
				u.capsDetail = ""
				u.capsQuery = ""
			})
		}
	})
}

// chatRailButton 是一枚细轨按钮:32×32 中性面板钮,灰图标;
// 展开态底色抬一档、图标提亮,不用强调色块。
func (u *UI) chatRailButton(c *mui.Context, tk *theme.Tokens, icon *mui.SVG,
	label string, active bool, onClick func()) {
	b := mui.ButtonBase(c).Label(label).Size(32, 32).Radius(6).Center().
		Cursor(mui.CursorPointer).Shrink(0)
	bg, fg := tk.BgContainerSecondary, tk.TextSecondary
	if active {
		bg, fg = design.SelectedSurface(tk), tk.Text
	} else if b.Hovered() {
		bg = design.HoverSurface(tk)
	}
	b.Background(bg).Border(1, tk.BorderSecondary)
	b.Children(func() {
		mui.Icon(c, icon).FontSize(16).TextColor(fg)
	})
	kit.Tooltip(c, b, label, overlay.TooltipProps{})
	if b.Clicked() {
		onClick()
		c.Invalidate()
	}
}
