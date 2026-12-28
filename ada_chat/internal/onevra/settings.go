package onevra

import (
	"strings"

	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"

	"github.com/Cyenoch/mygoicons/lucide"
)

// SettingsItem 是一个设置项:标题/说明 + 控件(Build 或 Content)。
type SettingsItem struct {
	ID          string
	Title       string
	Description string
	Keywords    []string
	Stacked     bool
	Build       func(c *mui.Context)
	Content     func(c *mui.Context)
}

// SettingsGroup 是一组设置项。
type SettingsGroup struct {
	ID    string
	Title string
	Items []SettingsItem
}

// SettingsCategory 是一个设置分类(左栏导航)。
type SettingsCategory struct {
	ID          string
	Title       string
	Section     string
	Icon        *mui.SVG
	Description string
	Groups      []SettingsGroup
}

// SettingsState 是设置页状态(当前分类 + 搜索词,双向同步)。
type SettingsState struct {
	Category string
	Query    string
}

// SettingsOptions 是设置页文案与窄屏口径。
type SettingsOptions struct {
	Narrow            bool
	Title             string
	SearchLabel       string
	SearchPlaceholder string
	CategoryLabel     string
	ResultsTitle      string
	EmptyText         string
}

// Settings 画设置页:左分类导航 + 搜索,右分组设置项;
// 窄屏时分类横排在顶部。搜索按标题/说明/关键词过滤全部条目。
func Settings(c *mui.Context, state *SettingsState, categories []SettingsCategory, o SettingsOptions) mui.Element {
	tk := theme.TokensOf(c)
	if state.Category == "" && len(categories) > 0 {
		state.Category = categories[0].ID
	}
	query := strings.TrimSpace(state.Query)
	root := mui.Row(c).Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	if o.Narrow {
		root.Column()
	}
	root.Children(func() {
		// 左栏:标题 + 搜索 + 分类。
		nav := mui.Column(c).Gap(4).Padding(12).Shrink(0).
			Background(theme.Mix(tk.BgContainer, tk.Text, 0.035))
		if o.Narrow {
			nav.FillWidth()
		} else {
			nav.Width(220)
		}
		nav.Children(func() {
			if o.Title != "" {
				mui.Text(c, o.Title).FontSize(16).FontWeight(600).TextColor(tk.Text).PaddingX(8)
			}
			search := mui.Row(c).AlignItems(mui.Center).Gap(6).PaddingX(10).Height(32).Radius(6).
				Background(tk.FillSecondary)
			search.Children(func() {
				mui.TextInputBase(c, &state.Query).Grow(1).Basis(0).MinWidth(0).
					Placeholder(o.SearchPlaceholder).Label(o.SearchLabel).
					FontSize(13).TextColor(tk.Text)
			})
			if o.Narrow {
				// 窄屏:分类列表平铺会把内容顶到一屏外,换成一个分类
				// 选择器(旧 Onevra Settings 的窄屏分支):触发器显示当前
				// 分类,点开下拉选其它分类,搜索框与内容区照常。
				label := o.CategoryLabel
				if label == "" {
					label = "设置分类"
				}
				before := state.Category
				sel := Select(c, &state.Category)
				// 分类行+分组标题行一起预估,面板翻转判定才准。
				sel.ExpectItems(len(categories) + 2)
				sel.Trigger.Label(label)
				sel.Trigger.Children(func() {
					for _, cat := range categories {
						if cat.ID != state.Category {
							continue
						}
						if cat.Icon != nil {
							mui.Icon(c, cat.Icon).FontSize(15).TextColor(tk.TextSecondary)
						}
						mui.Text(c, cat.Title).FontSize(13).TextColor(tk.Text).
							SingleLine().Grow(1).Basis(0).MinWidth(0)
					}
					mui.Icon(c, lucide.ChevronDown()).Size(14, 14).TextColor(tk.TextTertiary).Shrink(0)
				})
				sel.Popup(func(panel mui.Element) {
					section := ""
					for _, cat := range categories {
						if cat.Section != section {
							section = cat.Section
							if section != "" {
								mui.Text(c, section).FontSize(11).FontWeight(600).
									TextColor(tk.TextTertiary).PaddingX(8).PaddingY(4)
							}
						}
						item := sel.Item(cat.ID)
						item.Label(cat.Title).Selected(state.Category == cat.ID)
						item.Children(func() {
							if cat.Icon != nil {
								mui.Icon(c, cat.Icon).FontSize(15).TextColor(tk.TextSecondary)
							}
							mui.Text(c, cat.Title).FontSize(13).TextColor(tk.Text).SingleLine()
						})
					}
				})
				if state.Category != before {
					// 与宽屏点分类行一致:切分类清搜索词,回到该分类内容。
					state.Query = ""
				}
			}
			if !o.Narrow {
				section := ""
				for _, cat := range categories {
					if cat.Section != section {
						section = cat.Section
						if section != "" {
							mui.Text(c, section).FontSize(11).FontWeight(600).
								TextColor(tk.TextTertiary).PaddingX(8).PaddingY(4)
						}
					}
					row := mui.Row(c).AlignItems(mui.Center).Gap(8).Height(34).PaddingX(8).Radius(6)
					row.Role(mui.RoleButton).Label(cat.Title).Selected(state.Category == cat.ID && query == "")
					if state.Category == cat.ID && query == "" {
						row.Background(tk.FillSecondary).TextColor(tk.Text)
					} else {
						row.TextColor(tk.TextSecondary)
						if row.Hovered() {
							row.Background(tk.FillQuaternary)
						}
					}
					row.Children(func() {
						if cat.Icon != nil {
							mui.Icon(c, cat.Icon).FontSize(15)
						}
						mui.Text(c, cat.Title).FontSize(13).SingleLine()
					})
					if row.Clicked() {
						state.Category = cat.ID
						state.Query = ""
						c.Invalidate()
					}
				}
			}
		})
		if !o.Narrow {
			mui.Box(c).Width(1).Background(tk.BorderSecondary)
		}
		// 右栏:当前分类或搜索结果。
		body := mui.Scroll(c).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
		body.Children(func() {
			col := mui.Column(c).Gap(4).Padding(20).MaxWidth(760)
			col.Children(func() {
				if query != "" {
					title := o.ResultsTitle
					if title == "" {
						title = "搜索结果"
					}
					mui.Text(c, title).FontSize(16).FontWeight(600).TextColor(tk.Text)
					found := 0
					for _, cat := range categories {
						for _, g := range cat.Groups {
							for _, it := range g.Items {
								if settingsMatch(it, query) {
									found++
									settingsItemRow(c, tk, it)
								}
							}
						}
					}
					if found == 0 {
						empty := o.EmptyText
						if empty == "" {
							empty = "没有找到匹配的设置项"
						}
						mui.Text(c, empty).FontSize(13).TextColor(tk.TextSecondary).PaddingY(24)
					}
					return
				}
				for _, cat := range categories {
					if cat.ID != state.Category {
						continue
					}
					mui.Text(c, cat.Title).FontSize(16).FontWeight(600).TextColor(tk.Text)
					if cat.Description != "" {
						mui.Text(c, cat.Description).FontSize(12).TextColor(tk.TextSecondary)
					}
					for _, g := range cat.Groups {
						if g.Title != "" {
							mui.Text(c, g.Title).FontSize(13).FontWeight(600).
								TextColor(tk.Text).PaddingY(8)
						}
						for _, it := range g.Items {
							settingsItemRow(c, tk, it)
						}
					}
				}
			})
		})
	})
	return root
}

func settingsMatch(it SettingsItem, query string) bool {
	q := strings.ToLower(query)
	if strings.Contains(strings.ToLower(it.Title), q) ||
		strings.Contains(strings.ToLower(it.Description), q) {
		return true
	}
	for _, k := range it.Keywords {
		if strings.Contains(strings.ToLower(k), q) {
			return true
		}
	}
	return false
}

func settingsItemRow(c *mui.Context, tk *theme.Tokens, it SettingsItem) {
	build := it.Build
	if build == nil {
		build = it.Content
	}
	if it.Stacked {
		col := mui.Column(c).Gap(8).PaddingY(12)
		col.Children(func() {
			settingsItemHead(c, tk, it)
			if build != nil {
				build(c)
			}
		})
		mui.Box(c).Height(1).Background(tk.BorderSecondary)
		return
	}
	row := mui.Row(c).AlignItems(mui.Center).Gap(16).PaddingY(12)
	row.Children(func() {
		mui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(func() {
			settingsItemHead(c, tk, it)
		})
		if build != nil {
			build(c)
		}
	})
	mui.Box(c).Height(1).Background(tk.BorderSecondary)
}

func settingsItemHead(c *mui.Context, tk *theme.Tokens, it SettingsItem) {
	if it.Title != "" {
		mui.Text(c, it.Title).FontSize(13).FontWeight(600).TextColor(tk.Text)
	}
	if it.Description != "" {
		mui.Text(c, it.Description).FontSize(12).TextColor(tk.TextSecondary)
	}
}
