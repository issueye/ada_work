package main

import (
	"fmt"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// capsScreen 是「能力」Tab：展示 hello 握手带回的工具与插件明细。
func (a *app) capsScreen() {
	ui.Column().Style(screenStyle).Children(func() {
		ui.Row().Style(headerStyle).Children(func() {
			a.drawerButton()
			ui.Box().Style(s.Size(36, 36), s.Radius(11), s.Background(s.Palette.Accent), s.Align(s.Center),
				s.Justify(s.Center), s.Shrink(0)).Children(func() {
				ui.Icon(lucide.Sparkles()).Style(s.Size(19), s.TextColor(s.Palette.AccentText))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text("Agent 能力").Style(s.FontSize(20), s.FontWeight(s.Bold), s.SingleLine(true))
				ui.Text(func() string {
					if info := a.serverInfo.Get(); info != "" {
						return info
					}
					return "连接后查看已装配的工具与插件"
				}).Style(mutedText, s.SingleLine(true))
			})
		})
		ui.ScrollView().Style(scrollStyle).Children(func() {
			ui.Column().Style(contentCol).Children(func() {
				ui.Show(func() bool { return a.caps.Get() != nil }, func() {
					info := a.caps.Get()
					kit.Tabs(a.capsTab, kit.Choices{
						Label: "能力分类",
						Items: []kit.Choice{
							{Label: fmt.Sprintf("工具 %d", len(info.Tools))},
							{Label: fmt.Sprintf("插件 %d", len(info.Plugins))},
						},
						Style: []s.Attr{s.Width(s.Fill)},
					})
					ui.Show(func() bool { return a.capsTab.Get() == 0 }, func() {
						if len(info.Tools) == 0 {
							kit.EmptyState("没有工具", kit.NoticeOptions{Description: "服务端没有上报工具明细。"})
							return
						}
						ui.Column().Style(s.Gap(9), s.Width(s.Fill)).Children(func() {
							for _, t := range info.Tools {
								a.capToolCard(t)
							}
						})
					})
					ui.Show(func() bool { return a.capsTab.Get() == 1 }, func() {
						if len(info.Plugins) == 0 {
							kit.EmptyState("没有插件", kit.NoticeOptions{Description: "服务端没有上报插件明细。"})
							return
						}
						ui.Column().Style(s.Gap(9), s.Width(s.Fill)).Children(func() {
							for _, p := range info.Plugins {
								a.capPluginCard(p)
							}
						})
						ui.Text("这里只读展示 Agent 已装配的能力；启用/停用请到桌面端插件管理。").
							Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.5))
					})
				})
				ui.Show(func() bool { return a.caps.Get() == nil }, func() {
					kit.EmptyState("尚未连接", kit.NoticeOptions{Description: "回到「对话」连接 ada 后，这里会列出 Agent 已装配的工具与插件。"})
				})
			})
		})
	})
}

func capTag(label string) ui.Element {
	return ui.Box().Style(s.Padding(1, 6), s.Radius(6), s.Background(thinkingBg), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *app) capToolCard(t capTool) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(11, 12), s.Gap(10), s.Align(s.Start),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(14)).Children(func() {
		ui.Box().Style(s.Size(34, 34), s.Radius(10), s.Background(thinkingBg), s.BorderWidth(1),
			s.BorderColor(s.Palette.Border), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
			ui.Icon(toolIcon(t.Name)()).Style(s.Size(15), s.TextColor(s.Palette.TextMuted))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(t.Name).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true))
				if t.ReadOnly {
					kit.BadgeWith("只读", kit.BadgeOptions{Tone: kit.BadgeSuccess, Size: kit.Small, Pill: true})
				} else {
					kit.BadgeWith("需授权", kit.BadgeOptions{Tone: kit.BadgeWarning, Size: kit.Small, Pill: true})
				}
			})
			if t.Summary != "" {
				ui.Text(t.Summary).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45), s.MaxLines(3))
			}
			ui.Row().Style(s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
				if t.Source != "" {
					capTag("来源 " + t.Source)
				}
				if t.TimeoutMs > 0 {
					capTag(fmt.Sprintf("超时 %ds", t.TimeoutMs/1000))
				}
				for _, tag := range t.Tags {
					capTag(tag)
				}
			})
		})
	})
}

func (a *app) capPluginCard(p capPlugin) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(11, 12), s.Gap(10), s.Align(s.Start),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(14)).Children(func() {
		ui.Box().Style(s.Size(34, 34), s.Radius(10), s.Background(successSoftBg), s.BorderWidth(1),
			s.BorderColor(successSoftBorder), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
			ui.Icon(lucide.Puzzle()).Style(s.Size(15), s.TextColor(s.Palette.Success))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(p.Name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true))
				if trust := trustLabel(p.Trust); trust != "" {
					kit.BadgeWith(trust, kit.BadgeOptions{Tone: kit.BadgeSuccess, Size: kit.Small, Pill: true})
				}
				ui.Spacer()
				if p.Version != "" {
					ui.Text("v"+p.Version).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			if p.Description != "" {
				ui.Text(p.Description).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45), s.MaxLines(4))
			}
			ui.Row().Style(s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
				if p.Kind != "" {
					capTag(p.Kind)
				}
				if n := len(p.Tools); n > 0 {
					capTag(fmt.Sprintf("%d 个工具", n))
				}
				for _, c := range p.Caps {
					capTag(c)
				}
			})
		})
	})
}
