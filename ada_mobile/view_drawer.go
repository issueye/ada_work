package main

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// botDrawer 是左侧抽屉：按项目组归类展示客户端，点击客户端切换连接。
func (a *app) botDrawer() {
	kit.Drawer(a.drawerOpen, kit.ModalOptions{
		Title:       "客户端与项目组",
		Description: "点客户端即可切换连接；项目组用于归类展示本机保存的客户端。",
		Side:        kit.DrawerLeft,
		CloseLabel:  "收起抽屉",
		Close:       kit.Override{Style: []s.Attr{s.Width(44), s.Height(44)}},
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			kit.Button("添加客户端", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style:   primaryStyle(s.Width(s.Fill)),
				Leading: iconLeading(lucide.Plus),
			}}).OnClick(func() { a.openBotEditor("", "") })
			ui.Text(func() string {
				p := a.activeProfile()
				return "当前客户端：" + p.Name
			}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.For(a.directory, func(row dirRow) string { return row.Key }, a.botDirRow)
			})
			ui.Text("客户端与项目组保存在本机 mobile.json；每个客户端对应一条 ada agent 连接配置。").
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
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).
			Role(ui.RoleButton).Selected(active()).
			Label(func() string { return "切换到客户端 " + a.botNameByID(id, "客户端") }).
			OnClick(func() { a.switchBot(id) }).Children(func() {
			ui.Box().Style(s.Size(32, 32), s.Radius(10), s.Background(accentSubtle),
				s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
				ui.Icon(lucide.Bot()).Style(s.Size(16), s.TextColor(s.Palette.Accent))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(func() string { return a.botNameByID(id, "客户端") }).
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
		ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
			s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).
			Label(func() string { return "编辑客户端 " + a.botNameByID(id, "客户端") }).
			OnClick(func() { a.openBotEditor(id, "") }).Children(func() {
			ui.Icon(lucide.Pencil()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// botEditorDialog 是添加/编辑客户端的表单对话框。
func (a *app) botEditorDialog() {
	kit.Dialog(a.botEditorOpen, kit.ModalOptions{
		Title:       "客户端设置",
		Description: "客户端保存为一条 ada agent 连接配置；所属项目组只用于本机归类。",
		CloseLabel:  "关闭客户端设置",
		Close:       kit.Override{Style: []s.Attr{s.Width(44), s.Height(44)}},
		Footer: func() {
			kit.Button("取消", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
				Style: []s.Attr{s.Grow(1)},
			}}).OnClick(a.closeBotEditor)
			kit.Button("保存客户端", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.Grow(1)),
			}}).OnClick(a.saveBotDraft)
		},
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				if a.editingBot != "" {
					return "编辑客户端"
				}
				return "添加客户端"
			}).Style(s.FontSize(14), s.FontWeight(s.Bold))
			ui.Text("客户端名称").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(kit.TextInput(a.botName, kit.InputOptions{
				Label: "客户端名称", Placeholder: "例如：办公室电脑", Style: []s.Attr{s.Width(s.Fill)},
			}))
			ui.Text("连接模式").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			kit.SegmentedControl(a.botMode, kit.Choices{
				Label: "客户端连接模式",
				Items: []kit.Choice{{Label: "局域网直连"}, {Label: "中继配对"}},
				Style: []s.Attr{s.Width(s.Fill)},
			})
			ui.Show(func() bool { return a.botMode.Get() == modeLAN }, func() {
				ui.Text("客户端地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botAddr, kit.InputOptions{
					Label: "客户端地址", Placeholder: "192.168.1.10:17890", Style: []s.Attr{s.Width(s.Fill)},
				}))
			})
			ui.Show(func() bool { return a.botMode.Get() == modeRelay }, func() {
				ui.Text("客户端中继地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botRelayAddr, kit.InputOptions{
					Label: "客户端中继地址", Placeholder: "relay.example.com:17900", Style: []s.Attr{s.Width(s.Fill)},
				}))
				ui.Text("客户端房间号").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
				a.clearBotErrOnEdit(kit.TextInput(a.botRoom, kit.InputOptions{
					Label: "客户端房间号", Placeholder: "例如：办公室-电脑", Style: []s.Attr{s.Width(s.Fill)},
				}))
			})
			ui.Text("客户端令牌").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(kit.PasswordInput(a.botToken, kit.PasswordOptions{
				InputOptions: kit.InputOptions{
					Label: "客户端令牌", Placeholder: "输入令牌", Style: []s.Attr{s.Width(s.Fill)},
				},
				RevealLabel: "显示客户端令牌",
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
					kit.Button("删除客户端", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
						Style: []s.Attr{s.Width(s.Fill), s.TextColor(s.Palette.Danger)},
					}}).OnClick(a.deleteEditingBot)
				}, func() {
					ui.Text("至少保留一个客户端，无法删除").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

// clearBotErrOnEdit 在修改客户端字段时清掉上一次的校验错误。
func (a *app) clearBotErrOnEdit(in *ui.TextInputElement) *ui.TextInputElement {
	return in.OnChange(func() {
		if strings.TrimSpace(a.botErr.Peek()) != "" {
			a.botErr.Set("")
		}
	})
}
