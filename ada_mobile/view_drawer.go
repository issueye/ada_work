package main

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// botDrawer 是左侧抽屉：按项目组归类展示机器人，点击机器人切换连接。
func (a *app) botDrawer() {
	kit.Drawer(a.drawerOpen, kit.ModalOptions{
		Title:       "机器人与项目组",
		Description: "点机器人即可切换连接；项目组用于归类展示本机保存的机器人。",
		Side:        kit.DrawerLeft,
		CloseLabel:  "收起抽屉",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			kit.Button("添加机器人", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style:   primaryStyle(s.Width(s.Fill)),
				Leading: iconLeading(lucide.Plus),
			}}).OnClick(func() { a.openBotEditor("", "") })
			ui.Text(func() string {
				p := a.activeProfile()
				return "当前机器人：" + p.Name
			}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.For(a.directory, func(row dirRow) string { return row.Key }, a.botDirRow)
			})
			ui.Text("机器人与项目组保存在本机 mobile.json；每个机器人对应一条 ada agent 连接配置。").
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
		})
	})
}

func (a *app) botDirRow(row dirRow) {
	switch row.Kind {
	case dirKindSection:
		ui.Text(row.Title).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
			s.Padding(8, 2, 2, 2))
	case dirKindGroup:
		a.drawerGroupRow(row)
	case dirKindBot:
		a.drawerBotRow(row.BotID)
		a.drawerBotSessions(row.BotID)
	}
}

func (a *app) drawerGroupRow(row dirRow) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(12),
		s.Background(accentSubtle), s.BorderWidth(1), s.BorderColor(accentSoftBorder)).Children(func() {
		ui.Icon(lucide.FolderOpen()).Style(s.Size(16), s.TextColor(s.Palette.Accent), s.Shrink(0))
		ui.Text(row.Title).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		kit.BadgeWith(func() string { return strconv.Itoa(a.groupCount(row.Title)) }, kit.BadgeOptions{
			Tone: kit.BadgeNeutral, Size: kit.Small, Pill: true,
		})
	})
}

func (a *app) drawerBotRow(id string) {
	active := func() bool { return a.activeBot.Get() == id }
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.Align(s.Center), s.Radius(13),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
		Style(s.Dynamic(func() s.Attr {
			if active() {
				return s.Background(accentSubtle)
			}
			return s.Background(s.Palette.Surface)
		})).
		Style(s.Dynamic(func() s.Attr {
			if active() {
				return s.BorderColor(s.Palette.Accent)
			}
			return s.BorderColor(s.Palette.Border)
		})).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).
			Role(ui.RoleButton).
			Label(func() string { return "切换到机器人 " + a.botNameByID(id, "机器人") }).
			OnClick(func() { a.switchBot(id) }).Children(func() {
			ui.Box().Style(s.Size(32, 32), s.Radius(10), s.Background(accentSubtle),
				s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
				ui.Icon(lucide.Bot()).Style(s.Size(16), s.TextColor(s.Palette.Accent))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(func() string { return a.botNameByID(id, "机器人") }).
						Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
					ui.Show(active, func() {
						kit.BadgeWith("当前", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true})
					})
				})
				ui.Text(func() string {
					if p, ok := a.findBot(id); ok {
						return profileEndpoint(p)
					}
					return ""
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true))
			})
		})
		ui.Box().Style(s.Size(30, 30), s.Radius(9), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
			Role(ui.RoleButton).
			Label(func() string { return "编辑机器人 " + a.botNameByID(id, "机器人") }).
			OnClick(func() { a.openBotEditor(id, "") }).Children(func() {
			ui.Icon(lucide.Pencil()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// drawerBotSessions 把机器人的会话目录缩进挂在机器人行下面；点会话会切到
// 对应机器人（若需要）并打开它——历史会话继续对话，正在对话的会话带徽标。
func (a *app) drawerBotSessions(id string) {
	ui.Show(func() bool { return a.botSessionEntryFor(id).Loading }, func() {
		ui.Text("正在加载会话目录…").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(1, 12, 4, 38))
	})
	ui.Show(func() bool {
		e := a.botSessionEntryFor(id)
		return !e.Loading && e.Err != "" && len(e.Sessions) == 0
	}, func() {
		ui.Text("读取会话失败："+a.botSessionEntryFor(id).Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger),
			s.Padding(1, 12, 4, 38), s.LineHeight(1.4))
	})
	ui.Show(func() bool {
		e := a.botSessionEntryFor(id)
		return !e.Loading && e.Err == "" && !e.Loaded
	}, func() {
		ui.Text("连接后查看会话").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(1, 12, 4, 38))
	})
	ui.Show(func() bool {
		e := a.botSessionEntryFor(id)
		return e.Loaded && len(e.Sessions) == 0
	}, func() {
		ui.Text("暂无会话").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(1, 12, 4, 38))
	})
	ui.Show(func() bool { return len(a.botSessionEntryFor(id).Sessions) > 0 }, func() {
		ui.Column().Style(s.Gap(4), s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
			for _, item := range a.botSessionEntryFor(id).Sessions {
				a.drawerSessionRow(id, item)
			}
		})
	})
}

func (a *app) drawerSessionRow(botID string, item control.SessionInfo) {
	title := sessionTitle(item)
	name := a.botNameByID(botID, "机器人")
	active := func() bool {
		return a.activeBot.Get() == botID && a.activeSession.Get() == item.ID
	}
	busy := func() bool { return active() && a.sessionBusy(item.ID) }
	ui.Row().Style(s.Width(s.Fill), s.Padding(7, 9, 7, 34), s.Gap(7), s.Align(s.Center), s.Radius(10),
		s.Cursor(s.CursorPointer), s.BorderWidth(1)).
		Style(s.Dynamic(func() s.Attr {
			if active() {
				return s.Of(s.Background(accentSubtle), s.BorderColor(accentSoftBorder))
			}
			return s.Of(s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border))
		})).
		Role(ui.RoleButton).Label("打开 " + name + " 的会话 " + title).
		OnClick(func() { a.openBotSession(botID, item.ID) }).Children(func() {
		ui.Icon(lucide.MessageSquare()).Style(s.Size(13), s.TextColor(s.Palette.Accent), s.Shrink(0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(active, func() {
					kit.BadgeWith("正在对话", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
				})
				ui.Show(busy, func() {
					kit.BadgeWith("生成中", kit.BadgeOptions{Tone: kit.BadgeInfo, Size: kit.Small, Pill: true, Dot: true})
				})
				if when := formatWhen(sessionWhen(item)); when != "" {
					ui.Text(when).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
			})
		})
	})
}

// botEditorDialog 是添加/编辑机器人的表单对话框。
func (a *app) botEditorDialog() {
	kit.Dialog(a.botEditorOpen, kit.ModalOptions{
		Title:       "机器人设置",
		Description: "机器人保存为一条 ada agent 连接配置；所属项目组只用于本机归类。",
		CloseLabel:  "关闭机器人设置",
		Footer: func() {
			kit.Button("取消", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
				Style: []s.Attr{s.Grow(1)},
			}}).OnClick(a.closeBotEditor)
			kit.Button("保存机器人", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.Grow(1)),
			}}).OnClick(a.saveBotDraft)
		},
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				if a.editingBot != "" {
					return "编辑机器人"
				}
				return "添加机器人"
			}).Style(s.FontSize(14), s.FontWeight(s.Bold))
			ui.Text("机器人名称").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(kit.TextInput(a.botName, kit.InputOptions{
				Label: "机器人名称", Placeholder: "例如：办公室电脑", Style: []s.Attr{s.Width(s.Fill)},
			}))
			ui.Text("连接模式").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.SegmentedControl(a.botMode, kit.Choices{
				Label: "机器人连接模式",
				Items: []kit.Choice{{Label: "局域网直连"}, {Label: "中继配对"}},
				Style: []s.Attr{s.Width(s.Fill)},
			})
			ui.Show(func() bool { return a.botMode.Get() == modeLAN }, func() {
				ui.Text("机器人地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botAddr, kit.InputOptions{
					Label: "机器人地址", Placeholder: "192.168.1.10:17890", Style: []s.Attr{s.Width(s.Fill)},
				}))
			})
			ui.Show(func() bool { return a.botMode.Get() == modeRelay }, func() {
				ui.Text("机器人中继地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botRelayAddr, kit.InputOptions{
					Label: "机器人中继地址", Placeholder: "relay.example.com:17900", Style: []s.Attr{s.Width(s.Fill)},
				}))
				ui.Text("机器人房间号").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botRoom, kit.InputOptions{
					Label: "机器人房间号", Placeholder: "例如：办公室-电脑", Style: []s.Attr{s.Width(s.Fill)},
				}))
			})
			ui.Text("机器人令牌").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(kit.PasswordInput(a.botToken, kit.PasswordOptions{
				InputOptions: kit.InputOptions{
					Label: "机器人令牌", Placeholder: "输入令牌", Style: []s.Attr{s.Width(s.Fill)},
				},
				RevealLabel: "显示机器人令牌",
			}))
			ui.Text("所属项目组").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(kit.TextInput(a.botGroup, kit.InputOptions{
				Label: "所属项目组", Placeholder: "可选；填已有组名或新组名", Style: []s.Attr{s.Width(s.Fill)},
			}))
			ui.Show(func() bool { return strings.TrimSpace(a.botErr.Get()) != "" }, func() {
				kit.Alert(a.botErr, kit.NoticeOptions{Tone: kit.ErrorTone})
			})
			ui.Show(func() bool { return a.editingBot != "" }, func() {
				ui.Show(func() bool { return len(a.bots.Get()) > 1 }, func() {
					kit.Button("删除机器人", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
						Style: []s.Attr{s.Width(s.Fill), s.TextColor(s.Palette.Danger)},
					}}).OnClick(a.deleteEditingBot)
				}, func() {
					ui.Text("至少保留一个机器人，无法删除").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

// clearBotErrOnEdit 在修改机器人字段时清掉上一次的校验错误。
func (a *app) clearBotErrOnEdit(in *ui.TextInputElement) *ui.TextInputElement {
	return in.OnChange(func() {
		if strings.TrimSpace(a.botErr.Peek()) != "" {
			a.botErr.Set("")
		}
	})
}
