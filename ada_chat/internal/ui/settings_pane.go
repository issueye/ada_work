package ui

// 常规设置弹窗:左边是大项,右边是这一项的明细。
//
// 为什么不再是一条长表单:设置项已经从「名字 + 外观」长到「数据目录、机器人根目录、
// 无进展中断、向导入口」;一列到底时用户要滚很久才能找到一项,也看不清有哪些大项。
// 左栏只负责导航,右栏只渲染当前这一项的字段。

import (
	"fmt"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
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
)

// settingsNav 返回当前可用的大项;插件页只在有插件贡献 settings.tab 时出现。
func (u *UI) settingsNav() []struct {
	Key   int
	Label string
	Icon  *mui.SVG
} {
	nav := []struct {
		Key   int
		Label string
		Icon  *mui.SVG
	}{
		{settingsTabProfile, "个人资料", lucide.User()},
		{settingsTabRobot, "机器人", lucide.Bot()},
		{settingsTabEnv, "环境", lucide.Terminal()},
		{settingsTabSkillAudit, "技能自检", lucide.ShieldCheck()},
		{settingsTabTeamWatch, "leader 监听", lucide.Eye()},
		{settingsTabInput, "外观与输入", lucide.Palette()},
		{settingsTabOther, "其他", lucide.Settings()},
	}
	if u.hasPluginSlot(plugin.SlotSettingsTab) {
		nav = append(nav, struct {
			Key   int
			Label string
			Icon  *mui.SVG
		}{settingsTabPlugins, "插件设置", lucide.Puzzle()})
	}
	return nav
}

// generalPane 画设置弹窗主体:左导航 + 右明细。
func (u *UI) generalPane(c *mui.Context) {
	tk := theme.TokensOf(c)
	f := u.settings
	nav := u.settingsNav()
	if u.settingsTab >= len(nav) {
		u.settingsTab = 0
	}
	mui.Row(c).AlignItems(mui.Stretch).Height(520).Gap(0).Children(func() {
		// 左栏:大项 + 底部版本号(版本放这里,右栏只放设置项)。
		mui.Column(c).Width(168).Shrink(0).Gap(spaceXS).Padding(0, spaceXL, 0, 0).Children(func() {
			for _, item := range nav {
				u.settingsNavItem(c, tk, item.Key, item.Label, item.Icon)
			}
			mui.Spacer(c)
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(spaceLG, spaceSM, 0, spaceSM).Children(func() {
				mui.Icon(c, lucide.Info()).FontSize(12).TextColor(tk.TextTertiary)
				mui.Text(c, "Ada Chat "+app.VersionText()).FontSize(fontCaption).TextColor(tk.TextTertiary)
			})
		})
		// 分隔线:1px 的列,避免用边框在行布局里错位。
		mui.Column(c).Width(1).Shrink(0).Background(tk.Border)
		// 右栏:只渲染当前项;长内容自己滚动,弹窗高度保持稳定。
		mui.Scroll(c).Grow(1).Basis(0).Children(func() {
			mui.Column(c).Padding(0, space2XL, 0, spaceLG).Gap(spaceLG).Children(func() {
				if u.settingsTab == settingsTabPlugins {
					u.pluginSettingsPane(c)
					return
				}
				form.View(c, f, form.Props[app.Prefs]{
					Variant: form.Borderless, Layout: form.Vertical, Gap: 8,
				}, func() {
					switch u.settingsTab {
					case settingsTabProfile:
						u.settingsProfileFields(c, f)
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

// settingsNavItem 是左栏的一行;选中时加底色、文字提亮。
func (u *UI) settingsNavItem(c *mui.Context, tk *theme.Tokens, key int, label string, icon *mui.SVG) {
	active := u.settingsTab == key
	row := mui.ButtonBase(c).Label(label).Row().Gap(spaceLG).AlignItems(mui.Center).
		Padding(spaceLG, spaceLG).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if active || row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	color := tk.TextSecondary
	if active {
		color = tk.Text
	}
	row.Children(func() {
		mui.Icon(c, icon).FontSize(14).TextColor(color)
		mui.Text(c, label).FontSize(13).TextColor(color)
	})
	if row.Clicked() {
		u.settingsTab = key
	}
}

// settingsProfileFields 是「个人资料」。
func (u *UI) settingsProfileFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Title: "个人资料", Fixed: true}, func() {
		hintField(c, f, "name", "显示名称", "显示在你发送的消息旁", f.Values.Name, func() {
			stretch(c, func() {
				field.Input(c, &f.Values.Name, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "你的名字",
				}).Label("显示名称")
			})
		})
	})
}

// settingsRobotFields 是「机器人」:家目录根、机器人根目录、看门狗阈值。
func (u *UI) settingsRobotFields(c *mui.Context, f *form.Form[app.Prefs]) {
	form.Group(c, f, form.GroupProps{Title: "机器人", Fixed: true}, func() {
		hintField(c, f, "homeroot", "数据目录",
			"技能、长期记忆、MCP、任务清单的家目录根；留空用 "+u.App.HomeRoot(), f.Values.HomeRoot, func() {
				u.settingsDirPath(c, &f.Values.HomeRoot, "homeroot", "数据目录", "留空使用 "+u.App.HomeRoot())
			})
		hintField(c, f, "botroot", "机器人根目录",
			"导入机器人时在它下面按名字新建项目目录；留空用配置目录旁的 bots", f.Values.BotRoot, func() {
				u.settingsDirPath(c, &f.Values.BotRoot, "botroot", "机器人根目录", "留空使用默认目录")
			})
		hintField(c, f, "idle", "无进展中断",
			"机器人多久没有任何进展(事件/工具/审批)就中止这一轮；留空用默认 10 分钟，填 1–60", u.idleDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.idleDraft, field.InputProps{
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
	form.Group(c, f, form.GroupProps{Title: "技能自检", Fixed: true}, func() {
		hintField(c, f, "skillaudit", "定期自检",
			"盘点回顾生成的技能:完全重复的只留一个,近重复保守合并,长期未用的归档", !f.Values.SkillAuditOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.skillAuditOnDraft, "定期自检") })
			})
		hintField(c, f, "skillaudithours", "检查周期(小时)",
			"默认 168(7 天);保存后重启扫描循环生效,日常建议不少于 24", u.skillAuditHoursDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.skillAuditHoursDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "168",
					}).Label("检查周期(小时)")
				})
			})
		hintField(c, f, "skillauditdry", "只报告",
			"打开后只写自检报告,不合并、不归档、不改任何技能文件", f.Values.SkillAuditDryRun, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &f.Values.SkillAuditDryRun, "只报告，不动文件") })
			})
		hintField(c, f, "skillauditpolish", "合并后润色",
			"近重复合并后用当前供应商模型整理正文;失败时自动保留合并原文,只多一次模型调用", !f.Values.SkillAuditPolishOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.skillAuditPolishOnDraft, "合并后润色") })
			})
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			if u.skillAuditBusy {
				mui.Text(c, "正在自检…").FontSize(fontCaption).TextColor(tk.TextTertiary)
			} else if action.Button(c, "立即自检", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.runSkillAuditFromSettings(c)
			}
			hintTip(c, tk, "只处理回顾生成、未锁定、未被用户改过的技能;用户与角色技能只报告。")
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
	form.Group(c, f, form.GroupProps{Title: "leader 监听", Fixed: true}, func() {
		hintField(c, f, "teamwatchon", "启用监听",
			"关闭后不再扫描和提醒；监听浮窗会显示「已关闭」", !f.Values.TeamWatchOff, func() {
				settingControlEnd(c, func() { choiceSwitch(c, &u.teamWatchOnDraft, "启用 leader 后台监听") })
			})
		hintField(c, f, "teamwatchidle", "无活动提醒(分钟)",
			"任务会话连续多久没有新活动就提醒 leader；留空用默认 3，范围 1–1440", u.teamWatchIdleDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.teamWatchIdleDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "3",
					}).Label("无活动提醒(分钟)")
				})
			})
		hintField(c, f, "teamwatchlong", "长任务提醒(分钟)",
			"任务运行满多久提醒 leader；留空用默认 20，范围 1–1440", u.teamWatchLongDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.teamWatchLongDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "20",
					}).Label("长任务提醒(分钟)")
				})
			})
		hintField(c, f, "teamwatchcooldown", "同一任务冷却(分钟)",
			"同一任务两次提醒的最小间隔；留空用默认 10，范围 1–1440", u.teamWatchCooldownDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.teamWatchCooldownDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "10",
					}).Label("同一任务冷却(分钟)")
				})
			})
		hintField(c, f, "teamwatchmax", "每小时提醒上限(条)",
			"同一 leader 每小时最多收到多少条监听提醒；留空用默认 6，范围 1–1000", u.teamWatchMaxDraft, func() {
				stretch(c, func() {
					field.Input(c, &u.teamWatchMaxDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "6",
					}).Label("每小时提醒上限(条)")
				})
			})
		cfg := u.App.TeamWatchConfig()
		mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
			mui.Text(c, fmt.Sprintf("当前生效：每 %d 秒扫描 · 无活动 %d 分钟 · 长任务 %d 分钟 · 冷却 %d 分钟 · 每小时最多 %d 条",
				int(cfg.Interval/time.Second), int(cfg.IdleAlert/time.Minute), int(cfg.LongAlert/time.Minute),
				int(cfg.Cooldown/time.Minute), cfg.MaxPerHour)).FontSize(fontCaption).TextColor(tk.TextSecondary)
			hintTip(c, tk, "后台每 10 秒扫描运行中的任务；满足条件才提醒 leader。保存后立即重启监听循环，无需重启应用；环境变量显式配置的项仍优先。要近似每 5 分钟提醒一次，可把长任务提醒设为 5、冷却设为 5、每小时上限设为 12；若不想更早收到空闲提醒，可把无活动提醒调大（如 1440）。")
		})
	})
}

// settingsInputFields 是「外观与输入」。
func (u *UI) settingsInputFields(c *mui.Context, f *form.Form[app.Prefs]) {
	tk := theme.TokensOf(c)
	form.Group(c, f, form.GroupProps{Title: "外观与输入", Fixed: true}, func() {
		hintField(c, f, "theme", "外观", "跟随系统，或固定浅色/深色", f.Values.Theme, func() {
			field.Select(c, &f.Values.Theme, field.SelectProps{
				Variant: field.InputOutlined,
				Options: []field.SelectOption{
					{Value: "", Label: "跟随系统", Icon: lucide.Monitor()},
					{Value: "light", Label: "浅色", Icon: lucide.Sun()},
					{Value: "dark", Label: "深色", Icon: lucide.Moon()},
				},
			}).Label("外观")
		})
		hintField(c, f, "accent", "主色调", "用于主按钮、开关、选中标记与头像图标；浅色/深色模式会自动选用可读的深浅变体。", f.Values.Accent, func() {
			u.accentPicker(c, tk, f)
		})
		hintField(c, f, "enter", "Enter 发送", "关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送", f.Values.EnterToSend, func() {
			settingControlEnd(c, func() { choiceSwitch(c, &f.Values.EnterToSend, "Enter 发送") })
		})
	})
}

// settingsOtherFields 是「其他」:重新走首次引导。
func (u *UI) settingsOtherFields(c *mui.Context, f *form.Form[app.Prefs]) {
	tk := theme.TokensOf(c)
	form.Group(c, f, form.GroupProps{Title: "其他", Fixed: true}, func() {
		mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
			if action.Button(c, "重新运行设置向导", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.settingsUp = false
				u.startOnboarding()
			}
			hintTip(c, tk, "重新走一遍首次引导：数据目录、机器人根目录、agent 与供应商。")
		})
	})
}

// accentPicker 是「主色调」色板:七个预设色点,选中项带勾;悬停 tooltip 报出名字。
// 值与 form.Form 绑定,点选只改草稿,按弹窗底部「保存」后才落盘并应用。
func (u *UI) accentPicker(c *mui.Context, tk *theme.Tokens, f *form.Form[app.Prefs]) {
	current := design.NormalizeAccent(f.Values.Accent)
	mui.Row(c).FillWidth().Justify(mui.End).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		for _, p := range design.Presets() {
			p := p
			selected := current == p.Key
			bg, fg := design.Swatch(p.Key, tk.Dark)
			b := mui.RadioBase(c.Key("accent-"+p.Key), &f.Values.Accent, p.Key).
				Size(32, 32).Radius(16).Center().Cursor(mui.CursorPointer).Background(bg)
			b.Label(p.Label)
			if b.Hovered() && !selected {
				b.Opacity(0.86)
			}
			if selected {
				b.Children(func() { mui.Icon(c, lucide.Check()).FontSize(16).TextColor(fg) })
			}
			overlay.Tooltip(c, b, p.Label, overlay.TooltipProps{})
			// RadioBase 通常自己回写绑定值;显式再写一次,保证版本差异下也立即生效。
			if b.Clicked() {
				f.Values.Accent = p.Key
			}
		}
		mui.Text(c, design.AccentLabel(current)).FontSize(fontCaption).TextColor(tk.TextSecondary)
	})
}
