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
			headerIconButton("设置", lucide.Settings, func() { a.screen.Set(int(screenMe)) })
		})
		// 下拉刷新：mygo PullToRefresh（iOS/Android 原生手势指示器），
		// 与「刷新」按钮共用 refreshing 进行中态，防重复触发。
		ui.ScrollView().AlwaysBounce().PullToRefresh(a.refreshing, a.refreshSessionsManual).Style(scrollStyle).Children(func() {
			ui.Column().Style(contentCol).Children(func() {
				a.statusCard()
				a.guideCard()
				a.hintBar()
				ui.Show(func() bool { return strings.TrimSpace(a.errText.Get()) != "" }, func() {
					kit.Alert(a.errText, kit.NoticeOptions{Tone: kit.ErrorTone})
				})
				a.pendingCard()
				ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
					searchField(a.search, "搜索会话", "搜索会话或机器人", "清空搜索")
				})
				a.sessionsSection()
			})
		})
	})
}

func (a *app) statusCard() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text("连接状态").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
				ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.Success))
					ui.Text("已连接").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Success))
				})
			}, func() {
				ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
					ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.Warning))
						ui.Text("连接中").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Warning))
					})
				}, func() {
					ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Size(7, 7), s.Radius(999), s.Background(s.Palette.TextMuted))
						ui.Text("未连接").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
					})
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return a.endpointText() }).
				Style(s.FontSize(15), s.FontWeight(s.Semibold), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0))
			// 中继房间号默认打码，点眼睛才显示（见 maskedRoom）。
			ui.Show(func() bool {
				return a.mode.Get() == modeRelay && strings.TrimSpace(a.room.Get()) != ""
			}, func() { a.roomEyeButton(a.activeBot.Peek()) })
		})
		ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
			ui.Text(a.statusText).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		})
		ui.Show(func() bool { return strings.TrimSpace(a.serverInfo.Get()) != "" }, func() {
			ui.Text(a.serverInfo).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		ui.Row().Style(s.Gap(8), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
				// 已连接时「断开」只是低频辅助操作，不能占据整行最大宽度压过会话内容。
				kit.Button(func() string {
					if a.refreshing.Get() {
						return "刷新中…"
					}
					return "刷新"
				}, kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style:   []s.Attr{s.Grow(1), s.MinHeight(44)},
					Leading: iconLeading(lucide.RefreshCw),
				}}).Disabled(func() bool { return a.refreshing.Get() }).OnClick(a.refreshSessionsManual)
				kit.Button("断开", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style: []s.Attr{s.Shrink(0), s.MinHeight(44), s.Padding(0, 14)},
				}}).OnClick(a.requestDisconnect)
			}, func() {
				ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
					kit.Button("连接中…", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
						Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
					}}).Disabled(true)
				}, func() {
					kit.Button("连接", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
						Style:   primaryStyle(s.Grow(1), s.MinHeight(44)),
						Leading: iconLeading(lucide.Link),
					}}).OnClick(a.connect)
					kit.Button("服务器与令牌", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
						Style: []s.Attr{s.Shrink(0), s.MinHeight(44), s.Padding(0, 12)},
					}}).OnClick(func() { a.screen.Set(int(screenMe)) })
				})
			})
		})
		a.inlineConfirmBar(confirmDisconnect)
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
				ui.Text("处理需要审批的操作或回答 Agent 的提问").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
			ui.Icon(lucide.ChevronRight()).Style(s.Size(16), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		})
	})
}

func (a *app) sessionsSection() {
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { return a.status.Get() != statusConnected }, func() {
			// 上方已有主「连接」按钮与配置入口，这里用紧凑提示代替占半屏的大图标空态。
			ui.Row().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.Align(s.Center), s.Radius(14),
				s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(borderSubtleInk)).Children(func() {
				ui.Icon(lucide.WifiOff()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("尚未连接").Style(s.FontSize(13.5), s.FontWeight(s.Semibold))
					ui.Text("连上电脑客户端后，机器人与历史会话会出现在这里。").
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.4))
				})
			})
		})
		ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
			ui.Column().Style(s.Gap(14), s.Width(s.Fill)).Children(func() {
				// 连接的是客户端；机器人列在客户端下面，会话列在各机器人下面。
				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Width(s.Fill),
					s.Padding(10, 12), s.Radius(14), s.Background(s.Palette.Surface),
					s.BorderWidth(1), s.BorderColor(borderSubtleInk)).Children(func() {
					ui.Box().Style(s.Size(32, 32), s.Radius(10), s.Background(accentSubtle),
						s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
						ui.Icon(lucide.Monitor()).Style(s.Size(17), s.TextColor(s.Palette.Accent))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(func() string { return a.activeProfile().Name }).
							Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.SingleLine(true))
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
					q := strings.ToLower(strings.TrimSpace(a.search.Get()))
					if len(a.clientBots.Get()) == 0 || q == "" || len(a.filtered.Get()) > 0 {
						return false
					}
					// 机器人名命中但名下暂无会话时不报「没有匹配」，
					// 机器人行本身就在下方可见。
					for _, b := range a.clientBots.Get() {
						if strings.Contains(strings.ToLower(strings.TrimSpace(b.Name)), q) {
							return false
						}
					}
					return true
				}, func() {
					kit.EmptyState("没有匹配的会话或机器人", kit.NoticeOptions{Description: "换个关键词试试，或清空搜索。"})
				})
				ui.For(a.clientBots, func(b control.ClientBotInfo) string { return strconv.Itoa(b.ID) },
					func(b control.ClientBotInfo) { a.clientBotSection(b) })
			})
		})
	})
}

// clientBotSection 是一个机器人及其会话目录：新建旁聊只建到该机器人里。
// 头部整行可点，在同机器人下收起/展开会话列表；搜索时强制展开。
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
	expanded := func() bool { return !a.botCollapsed(b.ID) }
	ui.Column().Style(s.Gap(4), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			head := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(48), s.Gap(7), s.Align(s.Center),
				s.Radius(12), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleDisclosure).Expanded(expanded).
				Label(func() string {
					if expanded() {
						return "收起 " + title + " 的会话"
					}
					return "展开 " + title + " 的会话"
				}).
				OnClick(func() { a.toggleBotSessions(b.ID) })
			head.Children(func() {
				// 折叠箭头贴近名称左侧，避免与右侧「+」挤在一起让人分不清职责。
				ui.Icon(func() *ui.SVG {
					if expanded() {
						return lucide.ChevronDown()
					}
					return lucide.ChevronRight()
				}).Style(s.Size(15), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
				ui.Icon(lucide.Bot()).Style(s.Size(18), s.TextColor(s.Palette.Accent), s.Shrink(0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Bold), s.MinWidth(0), s.SingleLine(true))
						ui.Text(func() string {
							n := 0
							for _, item := range a.filtered.Peek() {
								if item.BotID == b.ID {
									n++
								}
							}
							return strconv.Itoa(n) + " 个会话"
						}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
					})
					ui.Text(func() string {
						if !expanded() {
							return sub + " · 已收起"
						}
						return sub
					}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true))
				})
			})
			// 只读总览入口（批 F）：收件箱/恢复/记忆只读投影，页内展开。
			ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Background(s.Transparent), s.Align(s.Center),
				s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("查看 " + title + " 的收件箱、恢复与记忆（只读）").
				OnClick(func() { a.toggleOverview(b.ID) }).Children(func() {
				// 图标下带「记忆」文字（记忆批 D 可发现性）：纯图标看不出
				// 这里能看常驻记忆，触控面保持 ≥44。
				ui.Column().Style(s.Align(s.Center), s.Gap(1)).Children(func() {
					ui.Icon(lucide.Inbox()).Style(s.Size(16), s.TextColor(s.Palette.TextMuted))
					ui.Text("记忆").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
			})
			// 新建会话只显示一个图标按钮，收进机器人行末尾；点开页内
			// 选模式面板（批 F：创建前明示定性固定），不直接建。
			// 进行中换 spinner 且防重复点击（newSession 内同样有闸）。
			ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Background(s.Transparent), s.Align(s.Center),
				s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label(func() string {
				if a.creatingBot.Get() == b.ID {
					return "正在为 " + title + " 新建会话"
				}
				return "和 " + title + " 新建会话（选模式）"
			}).
				OnClick(func() { a.toggleCreatePanel(b.ID) }).Children(func() {
				ui.Show(func() bool { return a.creatingBot.Get() == b.ID }, func() {
					kit.SpinnerWith(kit.Small, "新建中", s.Size(16))
				}, func() {
					ui.Icon(lucide.Plus()).Style(s.Size(18), s.TextColor(s.Palette.Accent))
				})
			})
		})
		a.createModePanel(b, title)
		a.overviewPanel(b, title)
		ui.Show(expanded, func() {
			// 左侧竖向引导线 + 缩进，把「机器人 → 会话」从同级平铺改成可读树形层级。
			ui.Row().Style(s.Gap(10), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				ui.Box().Style(s.Width(2), s.Radius(1), s.Background(s.Palette.Border), s.Shrink(0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
					// 分页渲染：每机器人只渲染前 N 个会话，点「显示更多」扩一页
					// （ui.List 评估见 p1.go 分页说明：嵌套滚动下虚拟化失效）。
					botSessions := ui.NewMemoFunc(func() []control.SessionInfo {
						var out []control.SessionInfo
						for _, item := range a.filtered.Get() {
							if item.BotID == b.ID {
								out = append(out, item)
							}
						}
						return out
					}, nil)
					visible := ui.NewMemoFunc(func() []control.SessionInfo {
						list := botSessions.Get()
						limit := pageLimit(a.sessionLimits.Get(), b.ID, sessionPageSize)
						if len(list) > limit {
							return list[:limit]
						}
						return list
					}, nil)
					ui.For(visible, func(item control.SessionInfo) string { return item.ID }, func(item control.SessionInfo) {
						a.sessionRow(item)
					})
					ui.Show(func() bool {
						return len(botSessions.Get()) > pageLimit(a.sessionLimits.Get(), b.ID, sessionPageSize)
					}, func() {
						kit.Button(func() string {
							rest := len(botSessions.Get()) - pageLimit(a.sessionLimits.Get(), b.ID, sessionPageSize)
							return "显示更多会话（还有 " + strconv.Itoa(rest) + " 个）"
						}, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
							Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.TextColor(s.Palette.Accent)},
						}}).OnClick(func() { growPage(a.sessionLimits, b.ID, sessionPageSize) })
					})
					ui.Show(func() bool { return len(botSessions.Get()) == 0 }, func() {
						ui.Text("暂无会话").Style(s.FontSize(11.5), s.Padding(10, 4), s.TextColor(s.Palette.TextMuted))
					})
				})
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
	unread := func() bool { return a.sessionUnread(item.ID) }
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		// 外层行只承载视觉与长按；「打开会话」与「会话操作」是并列的两个
		// 按钮（嵌套按钮会被无障碍树吞掉内层）。
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(6, 4, 6, 10), s.Gap(4), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderSubtleInk), s.Radius(10),
			s.Hover(s.Background(s.Palette.SurfaceHover))).
			Style(s.Dynamic(func() s.Attr {
				if active() {
					return s.Background(accentSubtle)
				}
				return s.Background(s.Transparent)
			})).
			OnLongPress(func() { a.toggleSessionMenu(item.ID) }).Children(func() {
			main := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Gap(8), s.Align(s.Center),
				s.Radius(10), s.Cursor(s.CursorPointer),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label(func() string {
				if unread() {
					return "打开会话 " + title + "，未读"
				}
				return "打开会话 " + title
			}).AccessSelected(active).
				OnClick(func() { a.openSession(item.ID) }).
				// 长按展开会话菜单（内联展开，不叠弹窗）；右侧「更多」按钮是
				// 同一菜单的可发现入口，读屏/桌面也能用。
				OnLongPress(func() { a.toggleSessionMenu(item.ID) })
			main.Children(func() {
				ui.Show(active, func() {
					ui.Box().Style(s.Width(3), s.Height(24), s.Radius(2), s.Background(s.Palette.Accent), s.Shrink(0))
				})
				// 未读点：新回复未打开时显示，打开会话即清除。
				ui.Show(unread, func() {
					ui.Box().Style(s.Size(8, 8), s.Radius(4), s.Background(s.Palette.Danger), s.Shrink(0))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Show(func() bool { return a.sessionBusy(item.ID) }, func() {
							kit.BadgeWith("生成中", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
						})
						ui.Show(active, func() {
							kit.BadgeWith("正在对话", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
						})
						if item.Kind == "main" {
							kit.BadgeWith("主会话", kit.BadgeOptions{Size: kit.Small, Pill: true})
						} else if item.Kind == "side" {
							kit.BadgeWith("旁聊", kit.BadgeOptions{Size: kit.Small, Pill: true})
						}
						switch item.ExecMode {
						case control.ExecModeRobot, control.ExecModeLegacyQuiet: // ExecMode 单源 seam/control(批 4)
							kit.BadgeWith("机器人", kit.BadgeOptions{Size: kit.Small, Pill: true})
						case control.ExecModeAgent, control.ExecModeLegacyDetail:
							kit.BadgeWith("AGENT", kit.BadgeOptions{Size: kit.Small, Pill: true})
						}
						ui.Show(unread, func() {
							ui.Text("未读").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger))
						})
						if when != "" {
							ui.Text(when).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						}
					})
				})
			})
			ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("会话操作 " + title).
				OnClick(func() { a.toggleSessionMenu(item.ID) }).Children(func() {
				ui.Icon(lucide.Ellipsis()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
			})
		})
		a.sessionMenuPanel(item, title)
	})
}

func (a *app) toggleSessionMenu(id string) {
	if a.sessionMenu.Peek() == id {
		a.sessionMenu.Set("")
		return
	}
	a.sessionMenu.Set(id)
}

// sessionMenuPanel 是长按/「更多」展开的内联会话菜单（弹窗深度 0）。
// 服务端控制协议只有 create/load/list/prompt/inject/history/cancel/close，
// 没有重命名/删除/置顶方法，故菜单只放已有能力：打开、复制标题、
// 标为未读/已读（本机状态）、生成中时停止生成，不做假入口。
func (a *app) sessionMenuPanel(item control.SessionInfo, title string) {
	ui.Show(func() bool { return a.sessionMenu.Get() == item.ID }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(6, 10, 10, 10), s.Gap(2), s.Radius(12),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(borderSubtleInk)).Children(func() {
			menuItem := func(label string, icon func() *ui.SVG, onClick func()) {
				kit.Button(label, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
					Style:   []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.Justify(s.Start)},
					Leading: iconLeading(icon),
				}}).OnClick(onClick)
			}
			menuItem("打开会话", lucide.MessageSquare, func() { a.openSession(item.ID) })
			menuItem("复制标题", lucide.Copy, func() {
				if c := ui.Current(); c != nil {
					c.WriteClipboard(title)
				}
				a.sessionMenu.Set("")
				a.toast("已复制标题")
			})
			ui.Show(func() bool { return a.sessionUnread(item.ID) }, func() {
				menuItem("标为已读", lucide.Check, func() {
					a.setUnread(item.ID, false)
					a.sessionMenu.Set("")
				})
			}, func() {
				menuItem("标为未读", lucide.CircleDot, func() {
					a.setUnread(item.ID, true)
					a.sessionMenu.Set("")
				})
			})
			ui.Show(func() bool { return a.sessionBusy(item.ID) }, func() {
				menuItem("停止生成", lucide.Square, func() {
					a.sessionMenu.Set("")
					a.cancelTurn(a.ensureChat(item.ID, title))
				})
			})
			menuItem("关闭菜单", lucide.X, func() { a.sessionMenu.Set("") })
		})
	})
}

// createModePanel 是「+」展开的选模式新建面板（批 F）：创建前明示
// 落成主会话/旁聊与模式定性固定，点模式即创建（页内展开不弹窗，
// 深度 0）。机器人模式先回复→后台执行→汇报；AGENT 全展开对话。
func (a *app) createModePanel(b control.ClientBotInfo, title string) {
	ui.Show(func() bool { return a.createPanelBot.Get() == b.ID }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(12),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(borderSubtleInk)).Children(func() {
			ui.Text(func() string {
				return a.createKindLabel(b.ID) + " · 选择对话模式"
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold))
			ui.Text("模式在创建时定性，之后固定；想换模式需新建会话。").
				Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.4))
			modeBtn := func(mode, label, desc string) {
				kit.Button(label+" · "+desc, kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
					Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.Justify(s.Start)},
				}}).Disabled(func() bool { return a.creatingBot.Get() != 0 }).
					OnClick(func() {
						a.createPanelBot.Set(0)
						a.newSession(b.ID, mode)
					})
			}
			modeBtn(control.ExecModeRobot, "机器人模式", "先回复，再后台执行，最后汇报")
			modeBtn(control.ExecModeAgent, "AGENT 模式", "全展开对话，过程逐步可见")
			kit.Button("取消", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
				Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44)},
			}}).OnClick(func() { a.createPanelBot.Set(0) })
		})
	})
}

// overviewPanel 是只读总览面板（批 F）：收件箱里程碑、断点恢复
// 状态、四块常驻记忆，只读展示不处置——不标记已读、不改记忆、
// 恢复明示桌面一键恢复（防跨端重复续跑）。页内展开深度 0。
func (a *app) overviewPanel(b control.ClientBotInfo, title string) {
	ui.Show(func() bool { return a.overviewBot.Get() == b.ID }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(12),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(borderSubtleInk)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(title+" · 收件箱/恢复/记忆").Style(s.FontSize(13), s.FontWeight(s.Semibold),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				kit.BadgeWith("只读", kit.BadgeOptions{Size: kit.Small, Pill: true})
			})
			ui.Show(func() bool { return a.overviewBusy.Get() }, func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					kit.SpinnerWith(kit.Small, "加载总览", s.Size(14))
					ui.Text("加载总览…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
			ui.Show(func() bool { return a.overviewStale.Get() }, func() {
				ui.Text("以下为上次总览，可能已陈旧，正在刷新或刷新失败").Style(s.FontSize(11.5), s.TextColor(s.Palette.Warning), s.LineHeight(1.4))
			})
			ui.Show(func() bool { return a.overviewErr.Get() != "" }, func() {
				ui.Text(a.overviewErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.LineHeight(1.4))
			})
			// Show 条件读 overview 信号，回包到达才重建面板体。
			ui.Show(func() bool {
				ov := a.overview.Get()
				return ov != nil && ov.BotID == b.ID
			}, func() {
				ov := a.overview.Peek()
				if ov.Note != "" {
					ui.Text(ov.Note).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.4))
				}
				a.overviewInboxSection(ov)
				a.overviewRecoverySection(ov)
				a.overviewMemorySection(ov)
			})
		})
	})
}

func overviewSectionTitle(text string) {
	ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(s.Semibold))
}

func (a *app) overviewInboxSection(ov *control.OverviewReply) {
	overviewSectionTitle("任务收件箱（未读 " + strconv.Itoa(ov.InboxUnread) +
		" · 待汇报 " + strconv.Itoa(ov.InboxPending) + "）")
	if len(ov.Inbox) == 0 {
		ui.Text("暂无里程碑").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	shown := ov.Inbox
	if len(shown) > 10 {
		shown = shown[:10]
	}
	for _, item := range shown {
		item := item
		line := item.KindLabel + " · " + item.Title
		if item.Reported {
			line += "（已汇报）"
		} else if !item.Read {
			line += "（未读）"
		}
		if item.SessionID != "" {
			kit.Button(line, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
				Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.Justify(s.Start)},
			}}).OnClick(func() { a.openSession(item.SessionID) })
		} else {
			ui.Text(line).Style(s.FontSize(12.5), s.LineHeight(1.4), s.Padding(4, 0))
		}
		if item.Detail != "" {
			ui.Text(item.Detail).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted),
				s.LineHeight(1.4), s.Padding(0, 0, 4, 0))
		}
	}
	if len(ov.Inbox) > len(shown) {
		ui.Text("还有 "+strconv.Itoa(len(ov.Inbox)-len(shown))+" 条在桌面收件箱查看").
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
	}
}

func (a *app) overviewRecoverySection(ov *control.OverviewReply) {
	overviewSectionTitle("断点恢复")
	if len(ov.Recovery) == 0 {
		ui.Text("没有待恢复的中断轮次").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	for _, rec := range ov.Recovery {
		state := "可恢复"
		if rec.State != "recoverable" {
			state = "不可一键恢复"
		}
		title := rec.SessionTitle
		if title == "" {
			title = "未命名对话"
		}
		ui.Text(title+" · "+state).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
		meta := rec.Reason
		if rec.PlanTotal > 0 {
			meta += " 计划 " + strconv.Itoa(rec.PlanDone) + "/" + strconv.Itoa(rec.PlanTotal)
		}
		if rec.WritesDone > 0 {
			meta += " · 已完成写入 " + strconv.Itoa(rec.WritesDone) + "（恢复时跳过）"
		}
		if rec.UnknownWrite {
			meta += " · 有结果未知写入，恢复前先核对"
		}
		if strings.TrimSpace(meta) != "" {
			ui.Text(strings.TrimSpace(meta)).Style(s.FontSize(11.5),
				s.TextColor(s.Palette.TextMuted), s.LineHeight(1.4))
		}
		ui.Text(rec.Action).Style(s.FontSize(11.5), s.TextColor(s.Palette.Warning), s.LineHeight(1.4))
	}
}

func (a *app) overviewMemorySection(ov *control.OverviewReply) {
	overviewSectionTitle("常驻记忆（只读）")
	if len(ov.Memory) == 0 {
		ui.Text("暂无记忆块").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	for _, block := range ov.Memory {
		ui.Text(block.Title+" · "+strconv.Itoa(block.Used)+"/"+strconv.Itoa(block.Cap)+" 字").
			Style(s.FontSize(12.5), s.FontWeight(s.Medium))
		if block.Text != "" {
			ui.Text(block.Text).Style(s.FontSize(12), s.LineHeight(1.45), s.MaxLines(6))
		}
		if len(block.Entries) == 0 && block.Text == "" {
			ui.Text("（空）").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		for _, e := range block.Entries {
			line := "– " + e.Text
			if e.Source != "" {
				line += "（" + e.Source + "）"
			}
			ui.Text(line).Style(s.FontSize(12), s.LineHeight(1.45))
		}
	}
}
