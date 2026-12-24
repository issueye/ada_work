package main

import (
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// meScreen 是「我的」Tab：连接配置、外观、启动命令与关于。
func (a *app) meScreen() {
	ui.Column().Style(screenStyle).Children(func() {
		pageHeaderWithLead(a.drawerButton, lucide.UserRound, "我的", "连接、外观与关于", nil)
		ui.ScrollView().Style(scrollStyle).Children(func() {
			ui.Column().Style(contentCol).Children(func() {
				settingsSection("连接", "连接桌面客户端，查看客户端下的机器人与会话。", func() {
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
						ui.Show(func() bool {
							return a.mode.Get() == modeRelay && strings.TrimSpace(a.room.Get()) != ""
						}, func() { a.roomEyeButton(a.activeBot.Peek()) })
					})
					ui.Show(func() bool { return a.status.Get() == statusConnecting }, func() {
						ui.Text(a.statusText).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
					ui.Text("连接模式").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
					kit.SegmentedControl(a.mode, kit.Choices{
						Label: "连接模式",
						Items: []kit.Choice{
							{Label: "局域网", Override: equalSegmentOverride},
							{Label: "中继", Override: equalSegmentOverride},
						},
						Style: []s.Attr{s.Width(s.Fill)},
					})
					ui.Show(func() bool { return a.mode.Get() == modeLAN }, func() {
						ui.Text("服务器地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
						a.clearErrorOnEdit(urlKeyboard(kit.TextInput(a.addr, kit.InputOptions{
							Label: "服务器地址", Placeholder: "192.168.1.10:17890",
							Style: []s.Attr{s.Width(s.Fill)},
						})))
					})
					ui.Show(func() bool { return a.mode.Get() == modeRelay }, func() {
						ui.Text("中继地址").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
						a.clearErrorOnEdit(urlKeyboard(kit.TextInput(a.relayAddr, kit.InputOptions{
							Label: "中继地址", Placeholder: "relay.example.com:17900",
							Style: []s.Attr{s.Width(s.Fill)},
						})))
						ui.Text("房间号").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
						// 房间号是配对凭据：默认打码，点眼睛才显示。
						a.clearErrorOnEdit(plainKeyboard(kit.PasswordInput(a.room, kit.PasswordOptions{
							InputOptions: kit.InputOptions{
								Label: "房间号", Placeholder: "例如：办公室-电脑",
								Style: []s.Attr{s.Width(s.Fill)},
							},
							RevealLabel: "显示房间号输入",
							Reveal:      kit.Override{Style: passwordRevealStyle},
						})))
						ui.Text("中继需与电脑端填同一地址、房间号与令牌，无需同一局域网。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
					})
					ui.Text("访问令牌").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
					a.clearErrorOnEdit(kit.PasswordInput(a.token, kit.PasswordOptions{
						InputOptions: kit.InputOptions{
							Label: "访问令牌", Placeholder: "输入令牌",
							Style: []s.Attr{s.Width(s.Fill)},
						},
						RevealLabel: "显示令牌",
						Reveal:      kit.Override{Style: passwordRevealStyle},
					}))
					ui.Show(func() bool { return a.mode.Get() == modeRelay }, func() {
						ui.Text("令牌同时用于中继校验与 RPC 握手，需与电脑端一致。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
					}, func() {
						ui.Text("与桌面端「RPC 连接」里设置的访问令牌一致。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
					})
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						kit.Button(func() string {
							if a.saving.Get() {
								return "保存中…"
							}
							return "保存并连接"
						}, kit.ButtonOptions{Variant: kit.Primary, Override: kit.Override{
							Style:   primaryStyle(s.Grow(1), s.MinHeight(46)),
							Leading: iconLeading(lucide.Link),
						}}).Disabled(func() bool { return a.saving.Get() }).OnClick(a.saveAndConnect)
						ui.Show(func() bool { return a.status.Get() == statusConnected }, func() {
							kit.Button("断开连接", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
								Style: []s.Attr{s.Shrink(0), s.MinHeight(46), s.Padding(0, 16)},
							}}).OnClick(a.requestDisconnect)
						})
					})
					a.inlineConfirmBar(confirmDisconnect, confirmSaveConnect)
					ui.Show(func() bool { return strings.TrimSpace(a.errText.Get()) != "" }, func() {
						kit.Alert(a.errText, kit.NoticeOptions{Tone: kit.ErrorTone})
					})
				})
				kit.Separator()
				settingsSection("外观", "", a.appearanceToggleRow)
				kit.Separator()
				settingsSection("电脑端连接指引", "在桌面端「插件 → RPC 连接」开启聚合客户端出口。", func() {
					kit.Surface(func() {
						ui.Text(func() string { return a.startupCommands() }).
							Style(s.FontSize(11.5), s.LineHeight(1.55), s.TextColor(s.Palette.TextMuted))
					}, s.Padding(12), s.Width(s.Fill))
					ui.Row().Style(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center)).Children(func() {
						kit.Button("复制说明", kit.ButtonOptions{Variant: kit.Secondary, Override: kit.Override{
							Style:   []s.Attr{s.MinHeight(44), s.Padding(0, 14)},
							Leading: iconLeading(lucide.Copy),
						}}).OnClick(a.copyStartCommand)
						ui.Text(func() string {
							if a.copiedCmd.Get() {
								return "已复制"
							}
							return ""
						}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent))
					})
					ui.Show(func() bool { return a.mode.Get() == modeRelay }, func() {
						ui.Text("中继服务可部署在有公网 IP 的机器；非本机监听必须带 -token。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
					}, func() {
						ui.Text("Android 模拟器访问宿主机可用 10.0.2.2:17890。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
					})
				})
				kit.Separator()
				settingsSection("关于", "", func() {
					a.kvRow("客户端版本", "A哒移动端 "+appVersion)
					a.kvRow("控制协议", "ada RPC v1")
					a.kvRowFunc("服务端", func() string {
						if info := strings.TrimSpace(a.serverInfo.Get()); info != "" {
							return info
						}
						return "未连接"
					})
				})
				kit.Separator()
				a.ttsSettingsSection()
			})
		})
	})
}

var passwordRevealStyle = []s.Attr{s.Width(44), s.Height(44), s.MinHeight(44), s.Padding(0), s.Shrink(0)}

// appearanceToggleRow 是外观三态选择：跟随系统 / 浅色 / 深色，三项等宽、
// 每项 ≥44 高、RoleRadio + Checked 语义；点选立即生效并落盘（setThemeMode）。
func (a *app) appearanceToggleRow() {
	options := []struct {
		mode  int
		label string
		icon  func() *ui.SVG
	}{
		{themeSystem, "跟随系统", lucide.Smartphone},
		{themeLight, "浅色", lucide.Sun},
		{themeDark, "深色", lucide.Moon},
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("外观").Style(s.FontSize(13.5), s.FontWeight(s.Semibold))
				ui.Text(func() string {
					switch a.themeMode.Get() {
					case themeLight:
						return "始终浅色，立即生效"
					case themeDark:
						return "始终深色，立即生效"
					default:
						if a.appearance.Dark.Get() {
							return "跟随系统 · 当前深色"
						}
						return "跟随系统 · 当前浅色"
					}
				}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(4), s.Radius(14),
			s.Background(surfaceMutedFill)).Children(func() {
			for _, opt := range options {
				opt := opt
				selected := func() bool { return a.themeMode.Get() == opt.mode }
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Gap(5), s.Align(s.Center),
					s.Justify(s.Center), s.Radius(11), s.Cursor(s.CursorPointer),
					s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Style(s.Dynamic(func() s.Attr {
						t := kit.CurrentTokens()()
						if selected() {
							return s.Of(s.Background(t.SurfaceRaised), s.TextColor(t.Foreground))
						}
						return s.Of(s.Background(s.Transparent), s.TextColor(t.TextMuted))
					})).
					Role(ui.RoleRadio).Label("外观 " + opt.label).Checked(selected).
					OnClick(func() { a.setThemeMode(opt.mode) }).Children(func() {
					ui.Icon(opt.icon()).Style(s.Size(15), s.Shrink(0))
					ui.Text(opt.label).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.SingleLine(true))
				})
			}
		})
	})
}

// settingsSection 是「我的」页的简洁分组：标题 + 说明 + 内容，不用整块描边卡片。
func settingsSection(title, desc string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Column().Style(s.Gap(3), s.Width(s.Fill)).Children(func() {
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold))
			if strings.TrimSpace(desc) != "" {
				ui.Text(desc).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45))
			}
		})
		body()
	})
}

func (a *app) kvRow(label, value string) {
	ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.Padding(6, 0)).Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.Grow(1))
		ui.Text(value).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.MinWidth(0), s.SingleLine(true))
	})
}

func (a *app) kvRowFunc(label string, value func() string) {
	ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.Padding(6, 0)).Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.Grow(1))
		ui.Text(value).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.MinWidth(0), s.SingleLine(true))
	})
}

// startupCommands 返回当前连接模式对应的桌面端连接指引（「我的」页展示与复制）。
func (a *app) startupCommands() string {
	if a.mode.Get() == modeRelay {
		return "在桌面端打开「RPC 连接」插件 → 中继连接 → 填中继地址、房间号与令牌 → 勾选机器人 → 开启 RPC 连接\n" +
			"中继服务另需运行：ada relay -listen 0.0.0.0:17900 -token 你的令牌"
	}
	return startCommand
}

// clearErrorOnEdit 在用户修改连接字段时清掉上一次的连接/校验错误提示。
func (a *app) clearErrorOnEdit(in *ui.TextInputElement) *ui.TextInputElement {
	return in.OnChange(func() {
		if strings.TrimSpace(a.errText.Peek()) != "" {
			a.errText.Set("")
		}
	})
}
