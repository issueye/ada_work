package ui

// 窄窗图标轨:窗口窄于 sidebarRailBreakpoint 时侧栏收成约 56px
// 图标轨(新建/机器人/搜索/收件箱/插件/用户图标化,选中条保留),
// 主区不被完整侧栏挤叠;宽窗恢复完整侧栏。轨上每个图标的可达性
// 标签与宽侧栏同名,tooltip 说明动作;搜索走轨右侧单层浮层,
// 用户菜单与宽侧栏共用同一 Popover 内容。

import (
	"strconv"

	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// sidebarRail 画窄窗图标轨。侧栏被标题栏开关收起时整轨隐藏,
// 与宽侧栏的收起语义一致。
func (u *UI) sidebarRail(c *mui.Context) {
	if !u.sidebarOpen {
		mui.Box(c).Width(0).Shrink(0)
		return
	}
	tk := theme.TokensOf(c)
	activeBot := 0
	if s := u.App.Current(); s != nil {
		activeBot = s.BotID
	}
	mui.Column(c).Width(sidebarRailWidth).Shrink(0).FillHeight().
		PaddingY(spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		mui.Image(c, AppLogo()).Size(22, 22).Radius(6).Shrink(0).Label("A哒 Logo")
		mui.Box(c).Height(1).Width(32).Shrink(0).Background(tk.BorderSecondary)
		// 新建:模式跟随宽侧栏 switch 的当前选择,标签明示定性。
		u.railButton(c, tk, lucide.Plus(), u.createButtonLabel(), false, func() {
			u.openBotDialog()
		})
		// 机器人图标列:选中机器人灰底+左侧 2px 靛蓝条,状态点在右上。
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
				for _, b := range u.App.Bots {
					if b == nil {
						continue
					}
					u.railBotButton(c, tk, b, activeBot == b.ID)
				}
				u.railButton(c, tk, lucide.Search(), "搜索对话", u.railSearch, func() {
					u.railSearch = !u.railSearch
					if u.railSearch {
						u.focusSearch = true
					}
					c.Invalidate()
				})
			})
		})
		u.railInboxButton(c, tk)
		u.railButton(c, tk, lucide.Database(), "记忆", u.memoryPage, func() {
			u.openMemoryPage()
		})
		u.railButton(c, tk, lucide.Puzzle(), "插件", u.pluginTrayUp, func() {
			u.pluginTrayUp = !u.pluginTrayUp
		})
		u.railUserButton(c, tk)
	})
	if u.railSearch {
		u.railSearchOverlay(c, tk)
	}
}

// railButton 是图标轨的一枚图标按钮:40x36 命中面居中,选中/悬停
// 一档灰底,圆角 6。
func (u *UI) railButton(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, label string, active bool, onClick func()) mui.Element {
	b := mui.ButtonBase(c).Label(label).Width(sidebarRailWidth).Height(38).Shrink(0).
		Row().AlignItems(mui.Center).Justify(mui.Center).Cursor(mui.CursorPointer)
	b.Children(func() {
		inner := mui.Row(c).Size(40, 34).Radius(6).AlignItems(mui.Center).Justify(mui.Center)
		switch {
		case active:
			inner.Background(design.SelectedSurface(tk))
		case b.Hovered():
			inner.Background(design.HoverSurface(tk))
		}
		inner.Children(func() {
			col := tk.TextSecondary
			if active {
				col = tk.Text
			}
			mui.Icon(c, icon).FontSize(17).TextColor(col)
		})
	})
	kit.Tooltip(c, b, label, overlay.TooltipProps{})
	if b.Clicked() {
		onClick()
	}
	return b
}

// railBotButton 是图标轨的机器人按钮:身份图标+状态点,右键菜单
// 与宽侧栏机器人行共用。
func (u *UI) railBotButton(c *mui.Context, tk *theme.Tokens, b *app.Bot, active bool) {
	btn := mui.ButtonBase(c).Label(b.Name).Width(sidebarRailWidth).Height(38).Shrink(0).
		Row().AlignItems(mui.Center).Justify(mui.Center).Cursor(mui.CursorPointer)
	btn.Children(func() {
		if active {
			mui.Box(c).Absolute().Left(0).Top(5).Bottom(5).Width(2).Radius(1).
				Background(tk.Primary)
		}
		inner := mui.Box(c).Size(40, 34).Radius(6)
		switch {
		case active:
			inner.Background(design.SelectedSurface(tk))
		case btn.Hovered():
			inner.Background(design.HoverSurface(tk))
		}
		inner.Children(func() {
			mui.Row(c).Fill().AlignItems(mui.Center).Justify(mui.Center).Children(func() {
				botAvatar(c, b.Icon, b.Color, 20)
			})
			mui.Box(c).Absolute().Right(5).Top(4).Size(6, 6).Radius(3).
				Background(botStateColor(tk, b.State))
		})
	})
	kit.Tooltip(c, btn, b.Name+" · "+botStateLabel(b.State), overlay.TooltipProps{})
	u.botContextMenu(c, btn, b)
	if btn.Clicked() {
		u.collabPage = false
		u.settingsPageOpen = false
		u.providerPageOpen = false
		u.App.OpenBotChat(b.ID)
	}
}

// railInboxButton 是图标轨的收件箱按钮:图标+未读徽标(右上叠放)。
func (u *UI) railInboxButton(c *mui.Context, tk *theme.Tokens) {
	unread := u.App.InboxUnread()
	label := "任务收件箱"
	if unread > 0 {
		label += "（" + strconv.Itoa(unread) + " 条未读）"
	}
	b := mui.ButtonBase(c).Label("任务收件箱").Width(sidebarRailWidth).Height(38).Shrink(0).
		Row().AlignItems(mui.Center).Justify(mui.Center).Cursor(mui.CursorPointer)
	b.Children(func() {
		inner := mui.Box(c).Size(40, 34).Radius(6)
		switch {
		case u.inboxUp:
			inner.Background(design.SelectedSurface(tk))
		case b.Hovered():
			inner.Background(design.HoverSurface(tk))
		}
		inner.Children(func() {
			mui.Row(c).Fill().AlignItems(mui.Center).Justify(mui.Center).Children(func() {
				mui.Icon(c, lucide.Inbox()).FontSize(17).TextColor(tk.TextSecondary)
			})
			if unread > 0 {
				mui.Box(c).Absolute().Right(0).Top(-4).Children(func() {
					inboxBadge(c, tk, unread)
				})
			}
		})
	})
	kit.Tooltip(c, b, label, overlay.TooltipProps{})
	if b.Clicked() {
		u.inboxUp = true
		u.App.MarkInboxRead()
		c.Invalidate()
	}
}

// railUserButton 是图标轨的用户入口:头像图标,点开与宽侧栏同一
// 用户菜单(供应商/常规设置/日志/记忆/明暗)。
func (u *UI) railUserButton(c *mui.Context, tk *theme.Tokens) {
	b := mui.ButtonBase(c).Label(u.App.UserName()).Width(sidebarRailWidth).Height(38).Shrink(0).
		Row().AlignItems(mui.Center).Justify(mui.Center).Cursor(mui.CursorPointer)
	b.Children(func() {
		inner := mui.Row(c).Size(40, 34).Radius(6).AlignItems(mui.Center).Justify(mui.Center)
		switch {
		case u.userMenu:
			inner.Background(design.SelectedSurface(tk))
		case b.Hovered():
			inner.Background(design.HoverSurface(tk))
		}
		inner.Children(func() { userAvatar(c, tk, 22) })
	})
	kit.Tooltip(c, b, u.App.UserName(), overlay.TooltipProps{})
	if b.Clicked() {
		u.userMenu = !u.userMenu
	}
	u.userMenuPopover(c, tk, b, 224)
}

// railSearchOverlay 是图标轨的搜索浮层:贴轨右侧展开,输入框+
// 会话结果单层,不挤主区;点浮层外或 Esc 关闭,选会话后自动关。
func (u *UI) railSearchOverlay(c *mui.Context, tk *theme.Tokens) {
	mui.Overlay(c, func() {
		scrim := mui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if scrim.Clicked() {
			u.railSearch = false
			c.Invalidate()
		}
		panel := mui.Column(c).Absolute().Left(sidebarRailWidth+8).Top(96).
			Width(280).Height(440).MaxHeightPercent(80).Padding(spaceLG).Gap(spaceLG).Radius(6).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary).
			Shadow(0, 8, 24, 0, mui.Hex("#000000").Alpha(0.18))
		panel.Children(func() {
			input := kit.Input(c, &u.query, field.InputProps{Placeholder: "搜索对话", Prefix: lucide.Search()}).
				Label("搜索对话").FillWidth()
			if u.focusSearch {
				input.Focus()
				u.focusSearch = false
			}
			if input.Focused() && c.Shortcut(0, mui.KeyEscape) {
				u.query = ""
				u.railSearch = false
				c.Invalidate()
			}
			mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
				mui.Column(c).Gap(space2XL).Children(func() {
					u.sessionSections(c)
				})
			})
		})
		if c.Shortcut(0, mui.KeyEscape) {
			u.railSearch = false
			c.Invalidate()
		}
	})
}
