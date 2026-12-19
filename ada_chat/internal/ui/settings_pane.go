package ui

// 常规设置页:左边是大项,右边是这一项的明细。
//
// 为什么不再是一条长表单:设置项已经从「名字 + 外观」长到「数据目录、机器人根目录、
// 无进展中断、向导入口」;一列到底时用户要滚很久才能找到一项,也看不清有哪些大项。
// 左栏只负责导航,右栏只渲染当前这一项的字段。

import (
	"fmt"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
	"github.com/issueye/ada_t/plugin"
)

// 设置页的大项(左栏顺序)。
const (
	settingsTabProfile = iota
	settingsTabRobot
	settingsTabEnv
	settingsTabSkillAudit
	settingsTabTeamWatch
	settingsTabInput
	settingsTabOther
	settingsTabPlugins
	settingsTabAgent
)

// settingsNavWidth 是左栏(搜索框 + 分组导航 + 版本号)的宽度。搜索窗口的
// 左栏要容纳搜索框和分组标题,比原先的纯大项列表略宽。
const settingsNavWidth float32 = 176

// settingsPage 是常规设置左栏的一个大项,也是右栏的页面说明:Label 是页面
// 主标题,Desc 是标题下的常驻副标题,Keywords 供「搜索设置」按字段名查找。
type settingsPage struct {
	Key      int
	Group    string
	Label    string
	Desc     string
	Icon     *mui.SVG
	Keywords []string
}

// settingsNav 按左栏的分组顺序返回当前可用的大项;插件页只在有插件贡献
// settings.tab 时出现。每页的 Desc 同时用于右栏标题下方。
func (u *UI) settingsNav() []settingsPage {
	nav := []settingsPage{
		{Key: settingsTabProfile, Group: "常用", Label: "个人资料", Desc: "你在对话里的显示名称", Icon: lucide.User(),
			Keywords: []string{"显示名称", "用户名", "名字"}},
		{Key: settingsTabAgent, Group: "常用", Label: "Agent", Desc: "RPC Agent 的可执行文件与 preset 路径", Icon: lucide.Cpu(),
			Keywords: []string{"Agent 路径", "Agent preset", "preset", "runtime", "ada.exe", "RPC"}},
		{Key: settingsTabRobot, Group: "常用", Label: "机器人", Desc: "数据目录、机器人根目录与无进展中断", Icon: lucide.Bot(),
			Keywords: []string{"数据目录", "家目录根", "机器人根目录", "无进展中断", "超时", "目录"}},
		{Key: settingsTabEnv, Group: "常用", Label: "环境", Desc: "检测并固定常用工具的路径", Icon: lucide.Terminal(),
			Keywords: []string{"检测环境", "命令名", "绝对路径", "PATH", "PowerShell", "Node", "Python"}},
		{Key: settingsTabInput, Group: "常用", Label: "外观与输入", Desc: "深浅色、主色调与发送方式", Icon: lucide.Palette(),
			Keywords: []string{"外观", "深浅色", "跟随系统", "浅色", "深色", "主题色", "主色调", "Enter 发送", "输入"}},
		{Key: settingsTabSkillAudit, Group: "高级", Label: "技能自检", Desc: "定期盘点回顾生成的技能", Icon: lucide.ShieldCheck(),
			Keywords: []string{"定期自检", "检查周期", "只报告", "合并后润色", "技能"}},
		{Key: settingsTabTeamWatch, Group: "高级", Label: "leader 监听", Desc: "无活动、长任务提醒与提醒配额", Icon: lucide.Eye(),
			Keywords: []string{"启用监听", "无活动提醒", "长任务提醒", "同一任务冷却", "每小时提醒上限", "每任务"}},
	}
	if u.hasPluginSlot(plugin.SlotSettingsTab) {
		nav = append(nav, settingsPage{
			Key: settingsTabPlugins, Group: "高级", Label: "插件设置",
			Desc: "插件通过 host.* 服务读取会话与设置；能力白名单由 plugin.json 决定",
			Icon: lucide.Puzzle(), Keywords: []string{"插件", "host", "plugin.json"},
		})
	}
	nav = append(nav, settingsPage{
		Key: settingsTabOther, Group: "高级", Label: "其他", Desc: "重新运行首次设置向导", Icon: lucide.Settings(),
		Keywords: []string{"设置向导", "重新运行", "首次引导"},
	})
	return nav
}

// settingsPageByKey 在导航里按 Key 找页面（显示顺序与常量顺序不完全相同）。
func settingsPageByKey(pages []settingsPage, key int) (settingsPage, bool) {
	for _, p := range pages {
		if p.Key == key {
			return p, true
		}
	}
	return settingsPage{}, false
}

func settingsPageHasKey(pages []settingsPage, key int) bool {
	_, ok := settingsPageByKey(pages, key)
	return ok
}

// filterSettingsPages 按搜索词过滤大项：匹配标题、副标题、分组名或字段关键词。
func filterSettingsPages(pages []settingsPage, query string) []settingsPage {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return pages
	}
	out := make([]settingsPage, 0, len(pages))
	for _, p := range pages {
		hit := strings.Contains(strings.ToLower(p.Label), q) ||
			strings.Contains(strings.ToLower(p.Desc), q) ||
			strings.Contains(strings.ToLower(p.Group), q)
		for _, k := range p.Keywords {
			if hit {
				break
			}
			hit = strings.Contains(strings.ToLower(k), q)
		}
		if hit {
			out = append(out, p)
		}
	}
	return out
}

// settingsPageView 是常规设置占用主区时的整页:和记忆、团队汇总等页面一样用
// pageFrame 外框 + 固定 pageHeader 页头(左侧标题、右侧取消/保存)，下面仍是
// 左导航 + 右明细。它不再是盖住主区的模态弹窗。
func (u *UI) settingsPageView(c *mui.Context, tk *theme.Tokens) {
	// 页内搜索有词时 Esc 先由搜索框清词；没有词时 Esc 和旧弹窗一样退出设置页。
	if strings.TrimSpace(u.settingsQuery) == "" && c.Shortcut(0, mui.KeyEscape) {
		u.settingsPageOpen = false
		c.Invalidate()
		return
	}
	u.pageFrame(c, tk, func() {
		u.pageHeader(c, tk, pageHeaderSpec{
			Title: "设置",
			Actions: func() {
				if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.settingsPageOpen = false
				}
				if kit.Button(c, "保存", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					u.savePrefs(c)
				}
			},
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		u.generalPane(c)
	})
}

// generalPane 画常规设置页的主体:左导航 + 右明细。
func (u *UI) generalPane(c *mui.Context) {
	tk := theme.TokensOf(c)
	f := u.settings
	nav := u.settingsNav()
	page, ok := settingsPageByKey(nav, u.settingsTab)
	if !ok {
		u.settingsTab = nav[0].Key
		page = nav[0]
	}
	visible := filterSettingsPages(nav, u.settingsQuery)
	// 搜索把当前页筛掉时自动跳到第一个结果，右栏不会停在一个已被隐藏的页面。
	if strings.TrimSpace(u.settingsQuery) != "" && len(visible) > 0 && !settingsPageHasKey(visible, u.settingsTab) {
		page = visible[0]
		u.settingsTab = page.Key
	}
	mui.Row(c).AlignItems(mui.Stretch).Grow(1).Basis(0).MinHeight(0).Gap(0).
		Padding(spaceXL, space2XL, space2XL, space2XL).Children(func() {
		// 左栏:搜索框 + 分组导航 + 底部版本号;滚动交给 Sidebar 自己。
		// 右侧留 16px，分格线两边都有同样的留白，不再贴着导航项背景。
		mui.Column(c).Width(settingsNavWidth).Shrink(0).Gap(spaceLG).Padding(0, space2XL, 0, 0).Children(func() {
			u.settingsSidebar(c, tk, visible)
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(0, spaceLG).Children(func() {
				mui.Box(c).Size(spaceMD, spaceMD).Radius(spaceMD / 2).Background(tk.Success)
				mui.Text(c, "A哒 "+app.VersionText()).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
			})
		})
		// 左右栏之间的明显分格线:整列高度、用主边框色,与设置行的细分隔线区分。
		mui.Column(c).Width(1).Shrink(0).Background(tk.Border)
		// 右栏:页面标题 + 副标题 + 只显示当前项的字段;长内容自己滚动。
		mui.Scroll(c).Grow(1).Basis(0).Children(func() {
			mui.Column(c).Padding(0, space2XL, spaceXL, space2XL).Gap(space2XL).Children(func() {
				if len(visible) == 0 {
					u.settingsSearchEmpty(c, tk)
					return
				}
				u.settingsPageHeader(c, tk, page)
				if page.Key == settingsTabPlugins {
					u.pluginSettingsPane(c)
					return
				}
				form.View(c, f, form.Props[app.Prefs]{
					Variant: form.Borderless, Layout: form.Vertical, Gap: 0,
				}, func() {
					switch page.Key {
					case settingsTabProfile:
						u.settingsProfileFields(c, f)
					case settingsTabAgent:
						u.settingsAgentFields(c, f)
					case settingsTabRobot:
						u.settingsRobotFields(c, f)
					case settingsTabEnv:
						u.settingsEnvFields(c, f)
					case settingsTabSkillAudit:
						u.settingsSkillAuditFields(c, f)
					case settingsTabTeamWatch:
						u.settingsTeamWatchFields(c, f)
					case settingsTabInput:
						u.settingsInputFields(c, f)
					default:
						u.settingsOtherFields(c, f)
					}
				})
			})
		})
	})
}

// settingsSidebar 画「搜索设置」与按常用/高级分组的导航。导航项使用
// Onevra Sidebar/SidebarSection/SidebarItem:选中项覆写为主色淡底 + 赤陶图标,
// 与主侧栏同一套背景语言,不再压成中性灰。
func (u *UI) settingsSidebar(c *mui.Context, tk *theme.Tokens, visible []settingsPage) {
	// 与旧 SearchField 一致:有搜索词时 Esc 先清空搜索,再按一次才退出设置页。
	if strings.TrimSpace(u.settingsQuery) != "" && c.Shortcut(0, mui.KeyEscape) {
		u.settingsQuery = ""
		c.Invalidate()
	}
	components.TextBox(c, &u.settingsQuery, components.TextBoxOptions{LeadingIcon: lucide.Search()}).
		Label("搜索设置").Placeholder("搜索设置")
	if len(visible) == 0 {
		mui.Column(c).Gap(spaceSM).Padding(space2XL, spaceLG, 0, spaceLG).Children(func() {
			mui.Icon(c, lucide.SearchX()).FontSize(22).TextColor(tk.TextTertiary)
			mui.Text(c, "没有找到设置项").FontSize(fontLabel).FontWeight(500).TextColor(tk.TextSecondary)
			mui.Text(c, "换个关键词试试").FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		return
	}
	mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		components.Sidebar(c).Children(func() {
			for _, group := range []string{"常用", "高级"} {
				has := false
				for _, p := range visible {
					if p.Group == group {
						has = true
						break
					}
				}
				if !has {
					continue
				}
				components.SidebarSection(c, group, func() {
					for _, p := range visible {
						if p.Group != group {
							continue
						}
						selected := p.Key == u.settingsTab
						item := components.SidebarItem(c, p.Label, p.Icon, selected)
						if selected {
							item.Background(tk.PrimaryBg)
						}
						if item.Clicked() {
							u.settingsTab = p.Key
						}
					}
				})
			}
		})
	})
}

// settingsPageHeader 是右栏顶部的大标题与常驻副标题（参考布局里的「外观」+
// 「皮肤、深浅色和主题色」）。它替代了原先 form.Group 的 18px 标题。
func (u *UI) settingsPageHeader(c *mui.Context, tk *theme.Tokens, p settingsPage) {
	settingsHeading(c, tk, p.Label, p.Desc)
}

// settingsHeading 是常规设置与供应商页共用的右栏标题：22px/700 的页面名
// 加一行常驻说明，让两个主区设置页的层级和留白保持一致。
func settingsHeading(c *mui.Context, tk *theme.Tokens, label, desc string) {
	mui.Column(c).AlignSelf(mui.Stretch).Gap(spaceSM).Children(func() {
		mui.Text(c, label).FontSize(fontPage).FontWeight(700).TextColor(tk.Text)
		if desc != "" {
			mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextSecondary)
		}
	})
}

// settingsSearchEmpty 是搜索没有任何匹配时的右栏空态。
func (u *UI) settingsSearchEmpty(c *mui.Context, tk *theme.Tokens) {
	mui.Column(c).AlignSelf(mui.Stretch).AlignItems(mui.Center).Gap(spaceLG).Padding(space4XL, space2XL).Children(func() {
		mui.Icon(c, lucide.SearchX()).FontSize(28).TextColor(tk.TextTertiary)
		mui.Text(c, "没有找到匹配的设置项").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
		mui.Text(c, "换个关键词试试，例如「外观」「主色调」或「目录」").FontSize(fontCaption).
			TextColor(tk.TextSecondary)
	})
}

// settingsProfileFields 是「个人资料」。
func (u *UI) settingsProfileFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "name", "显示名称", "显示在你发送的消息旁", f.Values.Name, func() {
			stretch(c, func() {
				kit.Input(c, &f.Values.Name, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "你的名字",
				}).Label("显示名称")
			})
		})
	})
}

// settingsAgentFields 是「Agent」:RPC 运行时的可执行文件与 preset。
// 以前它是独立弹窗；合并进常规设置后仍与其它页共用同一份 u.settings 草稿，
// 保存时一起校验、一起落盘。
func (u *UI) settingsAgentFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "runtime", "Agent 路径",
			"ada 可执行文件（或其他 RPC agent）；留空回落到环境变量 ADA_BOT_RUNTIME", f.Values.RuntimePath, func() {
				u.settingsPath(c, &f.Values.RuntimePath, "runtime", "Agent 路径", "选择 ada.exe")
			})
		settingsField(c, f, "preset", "Agent preset",
			"RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET", f.Values.AgentPreset, func() {
				u.settingsPath(c, &f.Values.AgentPreset, "preset", "Agent preset", "选择 rpc preset")
			})
	})
}

// settingsRobotFields 是「机器人」:家目录根、机器人根目录、看门狗阈值。
func (u *UI) settingsRobotFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "homeroot", "数据目录",
			"技能、长期记忆、MCP 与任务清单的根目录；留空用 "+u.App.HomeRoot(), f.Values.HomeRoot, func() {
				u.settingsDirPath(c, &f.Values.HomeRoot, "homeroot", "数据目录", "留空使用 "+u.App.HomeRoot())
			})
		settingsField(c, f, "botroot", "机器人根目录",
			"导入机器人时按名字新建项目目录；留空用配置目录旁的 bots", f.Values.BotRoot, func() {
				u.settingsDirPath(c, &f.Values.BotRoot, "botroot", "机器人根目录", "留空使用默认目录")
			})
		settingsField(c, f, "idle", "无进展中断",
			"多久没有任何进展就中止这一轮（默认 10 分钟，1–60）", u.idleDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.idleDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "10",
					}).Label("无进展中断(分钟)")
				})
			})
	})
}

// settingsSkillAuditFields 是「技能自检」:定期盘点回顾生成的技能,处理重复/过期。
//
// 开关与周期存在偏好里,保存后宿主会按新配置重启扫描循环;「立即自检」不等周期,
// 用当前表单里的设置马上跑一次(失败或关闭都只影响这一次)。
func (u *UI) settingsSkillAuditFields(c *mui.Context, f *form.Form[app.Prefs]) {
	tk := theme.TokensOf(c)
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "skillaudit", "定期自检",
			"按周期盘点回顾生成的技能，处理重复与过期", !f.Values.SkillAuditOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.skillAuditOnDraft, "定期自检") })
			})
		settingsField(c, f, "skillaudithours", "检查周期(小时)",
			"默认 168 小时（7 天），建议不少于 24", u.skillAuditHoursDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.skillAuditHoursDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "168",
					}).Label("检查周期(小时)")
				})
			})
		settingsField(c, f, "skillauditdry", "只报告",
			"只写报告，不合并、不归档、不改技能文件", f.Values.SkillAuditDryRun, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &f.Values.SkillAuditDryRun, "只报告，不动文件") })
			})
		settingsField(c, f, "skillauditpolish", "合并后润色",
			"用当前模型润色合并后的正文；失败时保留原文", !f.Values.SkillAuditPolishOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.skillAuditPolishOnDraft, "合并后润色") })
			})
		settingsActionRow(c, "手动自检",
			"仅处理回顾生成、未锁定的技能；用户与角色技能只报告", func() {
				if u.skillAuditBusy {
					mui.Text(c, "正在自检…").FontSize(fontCaption).TextColor(tk.TextTertiary)
				} else if kit.Button(c, "立即自检", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.runSkillAuditFromSettings(c)
				}
			})
		u.skillAuditNoticeLine(c, tk)
		u.skillAuditSettingsSummary(c, tk)
	})
}

// settingsTeamWatchFields 是「leader 监听」:阈值、冷却和配额可在运行期修改，
// 保存后立即重启后台监听循环。它们仍是条件提醒；这里不把"每 N 分钟"伪装成
// 固定心跳——需要严格周期汇报是另一种能力，不能只改一个阈值就承诺。
func (u *UI) settingsTeamWatchFields(c *mui.Context, f *form.Form[app.Prefs]) {
	tk := theme.TokensOf(c)
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "teamwatchon", "启用监听",
			"关闭后不再扫描和提醒；浮窗显示「已关闭」", !f.Values.TeamWatchOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.teamWatchOnDraft, "启用 leader 后台监听") })
			})
		settingsField(c, f, "teamwatchidle", "无活动提醒(分钟)",
			"无活动多久后提醒 leader（默认 3 分钟，1–1440）", u.teamWatchIdleDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.teamWatchIdleDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "3",
					}).Label("无活动提醒(分钟)")
				})
			})
		settingsField(c, f, "teamwatchlong", "长任务提醒(分钟)",
			"任务运行多久后提醒 leader（默认 20 分钟，1–1440）", u.teamWatchLongDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.teamWatchLongDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "20",
					}).Label("长任务提醒(分钟)")
				})
			})
		settingsField(c, f, "teamwatchcooldown", "同一任务冷却(分钟)",
			"同一任务两次提醒的最小间隔（默认 10 分钟，1–1440）", u.teamWatchCooldownDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.teamWatchCooldownDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "10",
					}).Label("同一任务冷却(分钟)")
				})
			})
		settingsField(c, f, "teamwatchmax", "每任务每小时提醒上限(条)",
			"每个任务每小时最多提醒多少条，各任务独立计算（默认 6，1–1000）", u.teamWatchMaxDraft, func() {
				stretch(c, func() {
					kit.Input(c, &u.teamWatchMaxDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "6",
					}).Label("每任务每小时提醒上限(条)")
				})
			})
		cfg := u.App.TeamWatchConfig()
		mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Padding(spaceMD, 0, 0, 0).Children(func() {
			mui.Text(c, fmt.Sprintf("当前生效：每 %d 秒扫描 · 无活动 %d 分钟 · 长任务 %d 分钟 · 冷却 %d 分钟 · 每任务每小时最多 %d 条",
				int(cfg.Interval/time.Second), int(cfg.IdleAlert/time.Minute), int(cfg.LongAlert/time.Minute),
				int(cfg.Cooldown/time.Minute), cfg.MaxPerHour)).FontSize(fontCaption).TextColor(tk.TextSecondary)
			hintTip(c, tk, "后台每 10 秒扫描运行中的任务；满足条件才提醒 leader。保存后立即重启监听循环，无需重启应用；环境变量显式配置的项仍优先。每小时提醒上限按任务分别计算，多个下属不会共用同一份额度。要近似每 5 分钟提醒一次，可把长任务提醒设为 5、冷却设为 5、每任务每小时上限设为 12；若不想更早收到空闲提醒，可把无活动提醒调大（如 1440）。")
		})
	})
}

// settingsInputFields 是「外观与输入」。
func (u *UI) settingsInputFields(c *mui.Context, f *form.Form[app.Prefs]) {
	tk := theme.TokensOf(c)
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsField(c, f, "theme", "深浅色", "跟随系统，或固定浅色/深色", f.Values.Theme, func() {
			idx := themeSegmentIndex(f.Values.Theme)
			tabs := components.Tabs(c, &idx, components.TabsSegmented, "跟随系统", "浅色", "深色")
			tabs.List.Label("深浅色")
			if tabs.List.Changed() || idx != themeSegmentIndex(f.Values.Theme) {
				f.Values.Theme = themeSegmentValue(idx)
			}
		})
		settingsField(c, f, "accent", "主色调", "按钮、开关和选中项的颜色", f.Values.Accent, func() {
			u.accentPicker(c, tk, f)
		})
		settingsField(c, f, "enter", "Enter 发送", "关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送", f.Values.EnterToSend, func() {
			settingControlEnd(c, func() { choiceSwitch(c, &f.Values.EnterToSend, "Enter 发送") })
		})
	})
}

// themeSegmentIndex/themeSegmentValue 在 Prefs.Theme 的字符串值与分段控件
// 的下标之间转换（0 跟随系统、1 浅色、2 深色）。
func themeSegmentIndex(theme string) int {
	switch theme {
	case "light":
		return 1
	case "dark":
		return 2
	default:
		return 0
	}
}

func themeSegmentValue(index int) string {
	switch index {
	case 1:
		return "light"
	case 2:
		return "dark"
	default:
		return ""
	}
}

// settingsOtherFields 是「其他」:重新走首次引导。
func (u *UI) settingsOtherFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Fixed: true}, func() {
		settingsActionRow(c, "设置向导", "重新走一遍首次引导：数据目录、机器人根目录、agent 与供应商。", func() {
			if kit.Button(c, "重新运行设置向导", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.settingsPageOpen = false
				u.startOnboarding()
			}
		})
	})
}

// accentPicker 是「主色调」色板:七个预设色点,选中项带勾,右侧是当前明暗模式
// 下主色的色值读数。值与 form.Form 绑定,点选只改草稿,按弹窗底部「保存」
// 后才落盘并应用。
func (u *UI) accentPicker(c *mui.Context, tk *theme.Tokens, f *form.Form[app.Prefs]) {
	current := design.NormalizeAccent(f.Values.Accent)
	mui.Row(c).FillWidth().Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Row(c).Gap(spaceXS).AlignItems(mui.Center).Children(func() {
			for _, p := range design.Presets() {
				p := p
				selected := current == p.Key
				bg, fg := design.Swatch(p.Key, tk.Dark)
				b := mui.RadioBase(c.Key("accent-"+p.Key), &f.Values.Accent, p.Key).
					Size(22, 22).Radius(11).Center().Cursor(mui.CursorPointer).Background(bg)
				b.Label(p.Label)
				if b.Hovered() && !selected {
					b.Opacity(0.86)
				}
				if selected {
					b.Children(func() { mui.Icon(c, lucide.Check()).FontSize(12).TextColor(fg) })
				}
				kit.Tooltip(c, b, p.Label, overlay.TooltipProps{})
				// RadioBase 通常自己回写绑定值;显式再写一次,保证版本差异下也立即生效。
				if b.Clicked() {
					f.Values.Accent = p.Key
				}
			}
		})
		mui.Spacer(c)
		mui.Row(c).Height(26).PaddingX(spaceMD).AlignItems(mui.Center).Radius(tk.BorderRadiusSM).
			Border(1, tk.BorderSecondary).Background(tk.BgContainer).Children(func() {
			mui.Text(c, design.AccentHex(current, tk.Dark)).FontSize(fontCaption).TextColor(tk.TextSecondary)
		})
	})
}
