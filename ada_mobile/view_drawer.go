package main

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// botDrawer 是左侧抽屉：按分组归类展示客户端，点击客户端切换连接。
// 添加/编辑客户端在抽屉内原地切换为表单视图（带返回），删除确认是表单底部
// 内联展开的危险区——整条流程只有一个覆盖层（抽屉本身），弹窗深度恒为 1。
// 视觉沿用简洁风格：无大色块主按钮、无整卡描边，靠细线/留白与文字层级分区。
func (a *app) botDrawer() {
	safe := ui.Current().SafeArea()
	kit.Drawer(a.drawerOpen, kit.ModalOptions{
		Title:       "客户端与分组",
		Description: "点选客户端切换连接，分组仅本机归类。",
		Side:        kit.DrawerLeft,
		CloseLabel:  "收起抽屉",
		// UIArc 抽屉默认固定 360 DIP，在 390 DIP 手机上几乎占满屏。这里收窄为
		// 84% 宽且不超过 328 DIP，给背景留出可点关闭的遮罩；同时由面板自身
		// 避让系统状态栏/手势条，修复标题与系统头重叠（根视图的 SafeArea
		// padding 不覆盖 Portal 绘制的抽屉层）。
		Style: []s.Attr{
			s.Width(s.Percent(84)), s.MaxWidth(328), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				in := safe.Get()
				return s.Padding(in.Top, in.Right, in.Bottom, in.Left)
			}),
		},
		Close: kit.Override{Style: []s.Attr{s.Width(44), s.Height(44),
			s.Background(s.Transparent), s.BorderColor(s.Transparent),
			s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))}},
	}, func() {
		ui.Show(func() bool { return a.botEditorOpen.Get() }, a.botEditorForm, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				a.inlineConfirmBar(confirmSwitchBot)
				ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { return strconv.Itoa(len(a.bots.Get())) + " 个客户端" }).
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					kit.Button("添加客户端", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
						Style:   []s.Attr{s.MinHeight(44), s.Padding(0, 10), s.Shrink(0), s.TextColor(s.Palette.Accent)},
						Leading: iconLeading(lucide.Plus),
					}}).OnClick(func() { a.openBotEditor("", "") })
				})
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.For(a.directory, func(row dirRow) string { return row.Key }, a.botDirRow)
				})
				ui.Text("保存在本机 mobile.json").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

func (a *app) botDirRow(row dirRow) {
	switch row.Kind {
	case dirKindSection:
		ui.Text(row.Title).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
			s.Padding(12, 4, 2, 4))
	case dirKindGroup:
		a.drawerGroupRow(row)
	case dirKindBot:
		a.drawerBotRow(row.BotID)
	}
}

func (a *app) drawerGroupRow(row dirRow) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 4, 4, 4), s.Gap(7), s.Align(s.Center)).Children(func() {
		ui.Icon(lucide.FolderOpen()).Style(s.Size(14), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		ui.Text(row.Title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Spacer()
		// 计数走绑定函数：分组行按 key 复用只建一次，普通值会在
		// 客户端增删/改分组后冻结在首次渲染的数字上。
		ui.Text(func() string { return strconv.Itoa(a.groupCount(row.Title)) }).
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *app) drawerBotRow(id string) {
	active := func() bool { return a.activeBot.Get() == id }
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 6), s.Gap(4), s.Align(s.Center), s.Radius(12),
		s.Hover(s.Background(s.Palette.SurfaceHover))).
		Style(s.Dynamic(func() s.Attr {
			if active() {
				return s.Background(accentSubtle)
			}
			return s.Background(s.Transparent)
		})).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Pressed(s.Background(s.Palette.SurfacePressed))).
			Role(ui.RoleButton).AccessSelected(active()).
			Label(func() string { return "切换到客户端 " + a.botNameByID(id, "客户端") }).
			OnClick(func() { a.switchBot(id) }).Children(func() {
			ui.Icon(lucide.Bot()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(func() string { return a.botNameByID(id, "客户端") }).
						Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
					ui.Show(active, func() {
						ui.Text("当前").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
					})
				})
				ui.Text(func() string {
					if p, ok := a.findBot(id); ok {
						return profileEndpoint(p, a.roomRevealedFor(id))
					}
					return ""
				}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true))
			})
		})
		ui.Show(func() bool {
			p, ok := a.findBot(id)
			return ok && profileModeName(p.Mode) == modeNameRelay && strings.TrimSpace(p.Room) != ""
		}, func() { a.roomEyeButton(id) })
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

// botEditorForm 是抽屉内原地切换的添加/编辑客户端表单：顶部返回列表，
// 底部保存；删除确认是表单内联展开的危险区。全程不叠任何弹窗。
func (a *app) botEditorForm() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Size(44, 44), s.Radius(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed))).
				Role(ui.RoleButton).Label("返回客户端列表").OnClick(a.closeBotEditor).Children(func() {
				ui.Icon(lucide.ArrowLeft()).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text("客户端设置").Style(s.FontSize(15), s.FontWeight(s.Bold), s.SingleLine(true))
				ui.Text("保存为一条 ada agent 连接配置；分组只用于本机归类。").
					Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.35))
			})
		})
		ui.Text("客户端名称").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		a.clearBotErrOnEdit(kit.TextInput(a.botName, kit.InputOptions{
			Label: "客户端名称", Placeholder: "例如：办公室电脑", Style: []s.Attr{s.Width(s.Fill)},
		}))
		ui.Text("连接模式").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		kit.SegmentedControl(a.botMode, kit.Choices{
			Label: "客户端连接模式",
			Items: []kit.Choice{
				{Label: "局域网直连", Override: equalSegmentOverride},
				{Label: "中继配对", Override: equalSegmentOverride},
			},
			Style: []s.Attr{s.Width(s.Fill)},
		})
		ui.Show(func() bool { return a.botMode.Get() == modeLAN }, func() {
			ui.Text("客户端地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(urlKeyboard(kit.TextInput(a.botAddr, kit.InputOptions{
				Label: "客户端地址", Placeholder: "192.168.1.10:17890", Style: []s.Attr{s.Width(s.Fill)},
			})))
		})
		ui.Show(func() bool { return a.botMode.Get() == modeRelay }, func() {
			ui.Text("客户端中继地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			a.clearBotErrOnEdit(urlKeyboard(kit.TextInput(a.botRelayAddr, kit.InputOptions{
				Label: "客户端中继地址", Placeholder: "relay.example.com:17900", Style: []s.Attr{s.Width(s.Fill)},
			})))
			ui.Text("客户端房间号").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
			// 房间号默认打码，点眼睛才显示（与「我的」页一致）。
			a.clearBotErrOnEdit(plainKeyboard(kit.PasswordInput(a.botRoom, kit.PasswordOptions{
				InputOptions: kit.InputOptions{
					Label: "客户端房间号", Placeholder: "例如：办公室-电脑", Style: []s.Attr{s.Width(s.Fill)},
				},
				RevealLabel: "显示客户端房间号输入",
				Reveal:      kit.Override{Style: passwordRevealStyle},
			})))
		})
		ui.Text("客户端令牌").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		a.clearBotErrOnEdit(kit.PasswordInput(a.botToken, kit.PasswordOptions{
			InputOptions: kit.InputOptions{
				Label: "客户端令牌", Placeholder: "输入令牌", Style: []s.Attr{s.Width(s.Fill)},
			},
			RevealLabel: "显示客户端令牌",
			Reveal:      kit.Override{Style: passwordRevealStyle},
		}))
		ui.Text("所属分组").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
		a.clearBotErrOnEdit(kit.TextInput(a.botGroup, kit.InputOptions{
			Label: "所属分组", Placeholder: "可选；填已有组名或新组名", Style: []s.Attr{s.Width(s.Fill)},
		}))
		ui.Show(func() bool { return strings.TrimSpace(a.botErr.Get()) != "" }, func() {
			kit.Alert(a.botErr, kit.NoticeOptions{Tone: kit.ErrorTone})
		})
		a.inlineConfirmBar(confirmSaveActiveBot)
		ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
			kit.Button("取消", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
				Style: []s.Attr{s.Grow(1), s.MinHeight(44)},
			}}).OnClick(a.closeBotEditor)
			kit.Button(func() string {
				if a.saving.Get() {
					return "保存中…"
				}
				return "保存客户端"
			}, kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
				Style: primaryStyle(s.Grow(1), s.MinHeight(44)),
			}}).Disabled(func() bool { return a.saving.Get() }).OnClick(a.saveBotDraft)
		})
		ui.Show(func() bool { return a.editingBot != "" }, func() {
			kit.Separator()
			ui.Show(func() bool { return len(a.bots.Get()) > 1 }, func() {
				// 删除危险区：点「删除客户端」原地展开确认，不再弹 AlertDialog。
				ui.Show(func() bool { return !a.botDeleteArmed.Get() }, func() {
					kit.Button("删除客户端", kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
						Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.TextColor(s.Palette.Danger)},
					}}).OnClick(func() { a.botDeleteArmed.Set(true) })
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Radius(14), s.BorderWidth(1),
						s.Background(warningSoftBg), s.BorderColor(warningSoftBorder)).Children(func() {
						ui.Text("删除这个客户端？").Style(s.FontSize(13), s.FontWeight(s.Bold))
						ui.Text(func() string {
							return "将从本机移除「" + a.botNameByID(a.editingBot, "该客户端") + "」的连接配置，不影响电脑端机器人。"
						}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
						ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
							kit.Button("保留客户端", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
								Style: []s.Attr{s.Grow(1), s.MinHeight(44)},
							}}).OnClick(func() { a.botDeleteArmed.Set(false) })
							kit.Button("确认删除", kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
								Style: []s.Attr{s.Grow(1), s.MinHeight(44),
									s.Background(s.Palette.Danger), s.TextColor(s.Palette.Background),
									s.Hover(s.Background(s.Palette.Danger), s.TextColor(s.Palette.Background)),
									s.Pressed(s.Opacity(.85))},
							}}).OnClick(a.deleteEditingBot)
						})
					})
				})
			}, func() {
				ui.Text("至少保留一个客户端，无法删除").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// clearBotErrOnEdit 在修改客户端字段时清掉上一次的校验错误，并收起
// 已展开的保存内联确认（字段变了，确认文案的前提可能已变）。
func (a *app) clearBotErrOnEdit(in *ui.TextInputElement) *ui.TextInputElement {
	return in.OnChange(func() {
		if strings.TrimSpace(a.botErr.Peek()) != "" {
			a.botErr.Set("")
		}
		if a.confirmAction.Peek().kind == confirmSaveActiveBot {
			a.confirmAction.Set(confirmRequest{})
		}
	})
}
