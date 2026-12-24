package main

import (
	"fmt"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// capsSearchThreshold 超过这个条目数才显示分类内搜索，避免短列表顶部多出无关输入框。
const capsSearchThreshold = 8

// equalSegmentOverride 让 UIArc 分段控件/Tabs 的每个选项等宽填满容器，并满足 44 DIP 触控高度。
var equalSegmentOverride = kit.Override{Style: []s.Attr{s.Grow(1), s.MinHeight(44), s.Padding(0, 8)}}

// capsScreen 是「能力」Tab：展示 hello 握手带回的工具与插件明细。
func (a *app) capsScreen() {
	ui.Column().Style(screenStyle).Children(func() {
		sub := a.serverInfo.Get()
		if sub == "" {
			sub = "连接后查看已装配的工具与插件"
		}
		pageHeaderWithLead(a.drawerButton, lucide.Sparkles, "Agent 能力", sub, nil)
		toolList := ui.NewMemoFunc(func() []capTool {
			info := a.caps.Get()
			if info == nil {
				return nil
			}
			return filterCapTools(info.Tools, a.capToolSearch.Get())
		}, nil)
		pluginList := ui.NewMemoFunc(func() []capPlugin {
			info := a.caps.Get()
			if info == nil {
				return nil
			}
			return filterCapPlugins(info.Plugins, a.capPluginSearch.Get())
		}, nil)
		ui.ScrollView().Style(scrollStyle).Children(func() {
			ui.Column().Style(contentCol).Children(func() {
				ui.Show(func() bool { return a.caps.Get() != nil }, func() {
					info := a.caps.Get()
					kit.Tabs(a.capsTab, kit.Choices{
						Label: "能力分类",
						Items: []kit.Choice{
							{Label: fmt.Sprintf("工具 %d", len(info.Tools)), Override: equalSegmentOverride},
							{Label: fmt.Sprintf("插件 %d", len(info.Plugins)), Override: equalSegmentOverride},
						},
						Style: []s.Attr{s.Width(s.Fill)},
					})
					ui.Show(func() bool { return a.capsTab.Get() == 0 }, func() {
						if len(info.Tools) == 0 {
							kit.EmptyState("没有工具", kit.NoticeOptions{Description: "服务端没有上报工具明细。"})
							return
						}
						if len(info.Tools) >= capsSearchThreshold {
							kit.SearchInput(a.capToolSearch, kit.InputOptions{
								Label: "搜索工具", Placeholder: "搜索工具名称、说明或来源", ClearLabel: "清空工具搜索",
								Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44)},
							})
						}
						ui.Show(func() bool { return len(toolList.Get()) == 0 }, func() {
							kit.EmptyState("没有匹配的工具", kit.NoticeOptions{Description: "换个关键词，或清空搜索。"})
						})
						// 分页渲染：只渲染前 N 条，避免长列表一次建全部节点。
						visibleTools := ui.NewMemoFunc(func() []capTool {
							list := toolList.Get()
							if limit := a.capToolLimit.Get(); len(list) > limit {
								return list[:limit]
							}
							return list
						}, nil)
						ui.For(visibleTools, func(t capTool) string { return t.Name }, func(t capTool) {
							a.capToolCard(t)
						})
						ui.Show(func() bool { return len(toolList.Get()) > a.capToolLimit.Get() }, func() {
							kit.Button(func() string {
								return fmt.Sprintf("显示更多工具（还有 %d 个）", len(toolList.Get())-a.capToolLimit.Get())
							}, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
								Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.TextColor(s.Palette.Accent)},
							}}).OnClick(func() { a.capToolLimit.Set(a.capToolLimit.Peek() + capsPageSize) })
						})
					})
					ui.Show(func() bool { return a.capsTab.Get() == 1 }, func() {
						if len(info.Plugins) == 0 {
							kit.EmptyState("没有插件", kit.NoticeOptions{Description: "服务端没有上报插件明细。"})
							return
						}
						if len(info.Plugins) >= capsSearchThreshold {
							kit.SearchInput(a.capPluginSearch, kit.InputOptions{
								Label: "搜索插件", Placeholder: "搜索插件名称、说明或能力", ClearLabel: "清空插件搜索",
								Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44)},
							})
						}
						ui.Show(func() bool { return len(pluginList.Get()) == 0 }, func() {
							kit.EmptyState("没有匹配的插件", kit.NoticeOptions{Description: "换个关键词，或清空搜索。"})
						})
						visiblePlugins := ui.NewMemoFunc(func() []capPlugin {
							list := pluginList.Get()
							if limit := a.capPluginLimit.Get(); len(list) > limit {
								return list[:limit]
							}
							return list
						}, nil)
						ui.For(visiblePlugins, func(p capPlugin) string { return p.ID }, func(p capPlugin) {
							a.capPluginCard(p)
						})
						ui.Show(func() bool { return len(pluginList.Get()) > a.capPluginLimit.Get() }, func() {
							kit.Button(func() string {
								return fmt.Sprintf("显示更多插件（还有 %d 个）", len(pluginList.Get())-a.capPluginLimit.Get())
							}, kit.ButtonOptions{Variant: kit.Ghost, Override: kit.Override{
								Style: []s.Attr{s.Width(s.Fill), s.MinHeight(44), s.TextColor(s.Palette.Accent)},
							}}).OnClick(func() { a.capPluginLimit.Set(a.capPluginLimit.Peek() + capsPageSize) })
						})
						ui.Text("这里只读展示 Agent 已装配的能力；启用/停用请到桌面端插件管理。").
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.5))
					})
				})
				ui.Show(func() bool { return a.caps.Get() == nil }, func() {
					kit.EmptyState("尚未连接", kit.NoticeOptions{Description: "回到「对话」连接 ada 后，这里会列出 Agent 已装配的工具与插件。"})
				})
			})
		})
	})
}

func filterCapTools(list []capTool, query string) []capTool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return list
	}
	out := make([]capTool, 0, len(list))
	for _, t := range list {
		hay := strings.ToLower(strings.Join(append([]string{t.Name, t.Summary, t.Source}, t.Tags...), " "))
		if strings.Contains(hay, q) {
			out = append(out, t)
		}
	}
	return out
}

func filterCapPlugins(list []capPlugin, query string) []capPlugin {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return list
	}
	out := make([]capPlugin, 0, len(list))
	for _, p := range list {
		parts := []string{p.Name, p.ID, p.Description, pluginKindLabel(p.Kind)}
		parts = append(parts, p.Tools...)
		parts = append(parts, p.Caps...)
		if strings.Contains(strings.ToLower(strings.Join(parts, " ")), q) {
			out = append(out, p)
		}
	}
	return out
}

func capTag(label string) ui.Element {
	return ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
}

func (a *app) capToolCard(t capTool) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(14, 8), s.Gap(11), s.Align(s.Start),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderSubtleInk)).Children(func() {
		ui.Icon(toolIcon(t.Name)()).Style(s.Size(19), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(t.Name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
				if t.ReadOnly {
					ui.Text("只读").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Success))
				} else {
					ui.Text("需授权").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Warning))
				}
			})
			if t.Summary != "" {
				ui.Text(t.Summary).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text), s.LineHeight(1.5), s.MaxLines(3))
			}
			ui.Row().Style(s.Gap(10), s.Wrap(true), s.Align(s.Center)).Children(func() {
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
	ui.Row().Style(s.Width(s.Fill), s.Padding(14, 8), s.Gap(11), s.Align(s.Start),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(borderSubtleInk)).Children(func() {
		ui.Icon(lucide.Puzzle()).Style(s.Size(19), s.TextColor(s.Palette.TextMuted), s.Shrink(0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(p.Name).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
				if trust := trustLabel(p.Trust); trust != "" {
					ui.Text(trust).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Success))
				}
				ui.Spacer()
				if p.Version != "" {
					ui.Text("v"+p.Version).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			})
			if p.Description != "" {
				ui.Text(p.Description).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text), s.LineHeight(1.5), s.MaxLines(4))
			}
			ui.Row().Style(s.Gap(10), s.Wrap(true), s.Align(s.Center)).Children(func() {
				if meta := pluginMetaText(p); meta != "" {
					capTag(meta)
				}
				for _, c := range p.Caps {
					capTag(c)
				}
			})
		})
	})
}

// pluginMetaText 把「类型」与「工具数」合并成一句，不再拆成两个相邻灰标签。
func pluginMetaText(p capPlugin) string {
	var parts []string
	if p.Kind != "" {
		parts = append(parts, pluginKindLabel(p.Kind))
	}
	if n := len(p.Tools); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个工具", n))
	}
	return strings.Join(parts, " · ")
}

// pluginKindLabel 把服务端上报的插件类型翻成中文；未知类型原样展示。
func pluginKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "tool":
		return "工具插件"
	case "ui":
		return "界面插件"
	case "core":
		return "核心插件"
	case "provider":
		return "服务插件"
	case "seam":
		return "契约插件"
	case "policy":
		return "策略插件"
	default:
		return kind
	}
}
