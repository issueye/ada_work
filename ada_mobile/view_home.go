package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// homeScreen 是「对话」Tab：状态条 → 待处理提示 → 搜索 → 客户端下的机器人及各自会话目录。
func (a *app) homeScreen() {
	ui.Column().Style(screenStyle).Children(func() {
		pageHeaderWithLead(a.drawerButton, lucide.Bot, "A哒", "你的桌面 Agent，随手可达", func() {
			iconButton("设置", lucide.Settings, func() { a.screen.Set(int(screenMe)) })
		})
		ui.ScrollView().Style(scrollStyle).Children(func() {
			ui.Column().Style(contentCol).Children(func() {
				a.statusCard()
				ui.Show(func() bool { return strings.TrimSpace(a.errText.Get()) != "" }, func() {
					kit.Alert(a.errText, kit.NoticeOptions{Tone: kit.ErrorTone})
				})
				a.pendingCard()
				ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
					kit.SearchInput(a.search, kit.InputOptions{
						Label: "搜索会话", Placeholder: "搜索会话", ClearLabel: "清空搜索",
						Style: []s.Attr{s.Width(s.Fill)},
					})
				})
				a.sessionsSection()
			})
		})
	})
}

func (a *app) statusCard() {
	kit.Card("连接状态", kit.CardOptions{Description: "连接桌面客户端；客户端下的机器人和会话会在下面列出。"}, func() {
		ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
				kit.BadgeWith("已连接", kit.BadgeOptions{Tone: kit.BadgeSuccess, Dot: true, Pill: true})
			}, func() {
				ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
					kit.BadgeWith("连接中", kit.BadgeOptions{Tone: kit.BadgeWarning, Dot: true, Pill: true})
				}, func() {
					kit.BadgeWith("未连接", kit.BadgeOptions{Tone: kit.BadgeNeutral, Dot: true, Pill: true})
				})
			})
			ui.Text(func() string { return a.endpointText() }).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
		})
		ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
			ui.Text(a.statusText).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		})
		ui.Show(func() bool { return strings.TrimSpace(a.serverInfo.Get()) != "" }, func() {
			ui.Text(a.serverInfo).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Direction(s.Horizontal), s.Gap(8), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
				kit.Button("断开", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style: []s.Attr{s.Grow(1)},
				}}).OnClick(a.disconnect)
			}, func() {
				ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
					kit.Button("连接中…", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
						Style: primaryStyle(s.Grow(1)),
					}}).Disabled(true)
				}, func() {
					kit.Button("连接", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
						Style:   primaryStyle(s.Grow(1)),
						Leading: iconLeading(lucide.Link),
					}}).OnClick(a.connect)
				})
			})
			ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
				kit.Button("刷新", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Leading: iconLeading(lucide.RefreshCw),
				}}).OnClick(a.refreshSessions)
			})
		})
	})
}

// pendingCard 在有待确认权限或待回答提问时提示，点击进入对应会话。
func (a *app) pendingCard() {
	ui.Show(func() bool { return a.pendingCount() > 0 }, func() {
		row := ui.Row().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10), s.Align(s.Center), s.Radius(14),
			s.BorderWidth(1), s.Background(warningSoftBg), s.BorderColor(warningSoftBorder), s.Cursor(s.CursorPointer),
			s.Pressed(s.Background(s.Palette.SurfaceHover))).
			Role(ui.RoleButton).Label("处理待确认事项").OnClick(a.openPending)
		row.Children(func() {
			ui.Icon(lucide.ShieldCheck()).Style(s.Size(18), s.TextColor(s.Palette.Warning), s.Shrink(0))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("有 %d 项需要你处理", a.pendingCount()) }).
					Style(s.FontSize(13), s.FontWeight(s.Semibold))
				ui.Text("确认权限或回答 Agent 的提问").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
			ui.Icon(lucide.ChevronRight()).Style(s.Size(16), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
	})
}

func (a *app) sessionsSection() {
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return a.status.Get() != statusConnected }, func() {
			kit.EmptyState("尚未连接", kit.NoticeOptions{Description: "点上方「连接」连到电脑上的客户端。"})
		})
		ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
			ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
				// 连接的是客户端；机器人列在客户端下面，会话列在各机器人下面。
				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(9)).Children(func() {
					ui.Box().Style(s.Size(32, 32), s.Radius(10), s.Background(accentSubtle), s.Align(s.Center),
						s.Justify(s.Center), s.Shrink(0)).Children(func() {
						ui.Icon(lucide.Monitor()).Style(s.Size(17), s.TextColor(s.Palette.Accent))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(func() string { return a.activeProfile().Name }).
							Style(s.FontSize(15), s.FontWeight(s.Bold), s.SingleLine(true))
						ui.Text(func() string {
							return "客户端 · " + strconv.Itoa(len(a.clientBots.Get())) + " 个机器人 · " +
								strconv.Itoa(len(a.sessions.Get())) + " 个会话"
						}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Show(func() bool { return len(a.clientBots.Get()) == 0 }, func() {
					kit.EmptyState("客户端还没有机器人", kit.NoticeOptions{Description: "在桌面端 RPC 连接里选择要开放的机器人。"})
				})
				ui.Show(func() bool {
					return len(a.clientBots.Get()) > 0 && strings.TrimSpace(a.search.Get()) != "" && len(a.filtered.Get()) == 0
				}, func() {
					kit.EmptyState("没有匹配的会话", kit.NoticeOptions{Description: "换个关键词试试，或清空搜索。"})
				})
				ui.For(a.clientBots, func(b control.ClientBotInfo) string { return strconv.Itoa(b.ID) },
					func(b control.ClientBotInfo) { a.clientBotSection(b) })
			})
		})
	})
}

// clientBotSection 是一个机器人及其会话目录：新建对话只建到该机器人里。
func (a *app) clientBotSection(b control.ClientBotInfo) {
	title := strings.TrimSpace(b.Name)
	if title == "" {
		title = "未命名机器人"
	}
	sub := strings.TrimSpace(b.Description)
	if sub == "" {
		sub = strings.TrimSpace(b.Workspace)
	}
	if sub == "" {
		sub = "会话目录"
	}
	ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Size(32, 32), s.Radius(10), s.Background(accentSubtle), s.Align(s.Center),
				s.Justify(s.Center), s.Shrink(0)).Children(func() {
				ui.Icon(lucide.Bot()).Style(s.Size(17), s.TextColor(s.Palette.Accent))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Bold), s.MinWidth(0), s.SingleLine(true))
					kit.BadgeWith(func() string {
						n := 0
						for _, item := range a.filtered.Peek() {
							if item.BotID == b.ID {
								n++
							}
						}
						return strconv.Itoa(n) + " 个会话"
					}, kit.BadgeOptions{Tone: kit.BadgeNeutral, Size: kit.Small, Pill: true})
				})
				ui.Text(sub).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true))
			})
			kit.Button("新建对话", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
				Style:   []s.Attr{s.MinHeight(44), s.Padding(0, 12), s.Radius(12), s.Shrink(0)},
				Leading: iconLeading(lucide.Plus),
			}}).Label("和 " + title + " 新建对话").OnClick(func() { a.newSession(b.ID) })
		})
		ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
			ui.For(a.filtered, func(item control.SessionInfo) string { return item.ID }, func(item control.SessionInfo) {
				if item.BotID == b.ID {
					a.sessionRow(item)
				}
			})
			ui.Show(func() bool {
				for _, item := range a.filtered.Get() {
					if item.BotID == b.ID {
						return false
					}
				}
				return true
			}, func() {
				ui.Text("暂无会话").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

func sessionTitle(s control.SessionInfo) string {
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	return "未命名对话"
}

func (a *app) sessionRow(item control.SessionInfo) {
	title := sessionTitle(item)
	when := formatWhen(sessionWhen(item))
	active := func() bool { return a.activeSession.Get() == item.ID }
	row := ui.Row().Style(s.Width(s.Fill), s.Padding(11, 12), s.Gap(11), s.Align(s.Center),
		s.BorderWidth(1), s.Radius(15), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed))).
		Style(s.Dynamic(func() s.Attr {
			if active() {
				return s.Of(s.Background(accentSubtle), s.BorderColor(accentSoftBorder))
			}
			return s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border))
		})).
		Role(ui.RoleButton).Label("打开会话 " + title).
		OnClick(func() { a.openSession(item.ID) })
	row.Children(func() {
		ui.Box().Style(s.Size(40, 40), s.Radius(12), s.Background(accentSubtle), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
			ui.Icon(lucide.MessageSquare()).Style(s.Size(18), s.TextColor(s.Palette.Accent))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return a.sessionBusy(item.ID) }, func() {
					kit.BadgeWith("生成中", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
				})
				ui.Show(active, func() {
					kit.BadgeWith("正在对话", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
				})
				if when != "" {
					ui.Text(when).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
			})
		})
		ui.Icon(lucide.ChevronRight()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
	})
}
