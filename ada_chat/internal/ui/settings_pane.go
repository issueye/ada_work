package ui

// 常规设置页:直接使用 Onevra 的 components.Settings。
//
// 每个分类是左栏一个大项,分类内按分组声明可搜索的设置条目;每条只负责构建
// 控件,标题、说明、行布局、分组分隔线、搜索与窄屏切换都由 Onevra 组件提供。
// 值仍由 App 的 Prefs 草稿与 form.Form 管理,点标题栏的「返回对话」才统一校验、
// 写盘并应用；设置页内不再另放取消、保存或关闭按钮。

import (
	"reflect"
	"strconv"
	"strings"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/form"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
	"github.com/issueye/ada_t/plugin"
)

// 设置页的大项(稳定常量;供内部导航、校验失败时定位字段所在的分类)。
const (
	settingsTabProfile = iota
	settingsTabRobot
	settingsTabEnv
	settingsTabSkillAudit
	settingsTabInput
	settingsTabOther
	settingsTabPlugins
	settingsTabAgent
)

// settingsNavWidth 是机器人编辑弹窗左侧导航的宽度(沿用原设置导航的尺寸)。
const settingsNavWidth float32 = 176

// settingsWideWidth 是设置整页切到窄屏分类选择器的断点。设置页打开时对话侧栏
// 隐藏，Narrow 直接按整窗宽度判断。
const settingsWideWidth float32 = 620

// settingsContentMax 是宽屏下原生 Settings 面板的最大宽度。窄于它时仍铺满
// 整页；更宽的窗口只把面板居中并限制宽度，背景继续由 root 的 Surface 铺满，
// 避免 933px 的行宽让开关、输入值离标签过远，也避免表单控件被无意义拉长。
const settingsContentMax float32 = 1000

// settingsAuxState 是 form.Form 之外、由设置页单独维护的草稿。它们与表单值
// 一起决定「返回」究竟是普通离开还是需要保存。Providers/ActiveProvider 等
// 由供应商页单独维护的字段不在 form 草稿里，因此不会造成假 dirty。
type settingsAuxState struct {
	IdleDraft          string
	EnvPaths           []app.EnvPath
	SkillAuditOn       bool
	SkillAuditPolishOn bool
	SkillAuditHours    string
}

// currentSettingsAux 取当前辅助草稿的副本；EnvPaths 必须复制切片，基线才能
// 在用户增删环境项时保持不变。
func (u *UI) currentSettingsAux() settingsAuxState {
	return settingsAuxState{
		IdleDraft:          u.idleDraft,
		EnvPaths:           append([]app.EnvPath(nil), u.envPathRows...),
		SkillAuditOn:       u.skillAuditOnDraft,
		SkillAuditPolishOn: u.skillAuditPolishOnDraft,
		SkillAuditHours:    u.skillAuditHoursDraft,
	}
}

// captureSettingsBaseline 在打开、成功保存或放弃修改后记录干净基线。
func (u *UI) captureSettingsBaseline() {
	u.settingsAuxBaseline = u.currentSettingsAux()
	u.settingsPrefsBaseline = cloneSettingsPrefs(u.settings.Values)
}

// settingsDirty 报告设置页是否存在任何尚未落盘的改动：既包括 form.Form
// 绑定的主题、名称、开关等，也包括环境路径与超时等独立草稿。
func (u *UI) settingsDirty() bool {
	if u.settings == nil {
		return false
	}
	return u.settings.IsDirty() || !reflect.DeepEqual(u.currentSettingsAux(), u.settingsAuxBaseline)
}

// discardSettingsDraft 把全部草稿恢复到上次保存的偏好，但不离开设置页，
// 让用户可以对照干净状态继续修改。导航分类与搜索词保持不动。
func (u *UI) discardSettingsDraft(c *mui.Context) {
	u.resetSettingsDraftValues()
	u.captureSettingsBaseline()
	u.settingsLeaveConfirm = false
	u.settingsEditing = ""
	u.settingsEditErr = ""
	if c != nil {
		c.Invalidate()
	}
}

// settingsCategoryID 把宿主内部的大项常量映射为 Onevra Settings 的稳定分类 ID。
func settingsCategoryID(tab int) string {
	switch tab {
	case settingsTabAgent:
		return "agent"
	case settingsTabRobot:
		return "robot"
	case settingsTabEnv:
		return "env"
	case settingsTabSkillAudit:
		return "skill-audit"
	case settingsTabInput:
		return "appearance-input"
	case settingsTabOther:
		return "other"
	case settingsTabPlugins:
		return "plugin-settings"
	default:
		return "profile"
	}
}

// settingsTabOfCategory 把 Onevra Settings 回传的分类 ID 还原成宿主大项常量。
func settingsTabOfCategory(id string) (int, bool) {
	switch id {
	case "profile":
		return settingsTabProfile, true
	case "agent":
		return settingsTabAgent, true
	case "robot":
		return settingsTabRobot, true
	case "env":
		return settingsTabEnv, true
	case "skill-audit":
		return settingsTabSkillAudit, true
	case "appearance-input":
		return settingsTabInput, true
	case "other":
		return settingsTabOther, true
	case "plugin-settings":
		return settingsTabPlugins, true
	default:
		return settingsTabProfile, false
	}
}

// settingsPageView 是独占标题栏以下整版的常规设置页:不再套 pageFrame 卡片，
// 也不显示对话侧栏。内部整块交给 Onevra Settings(左栏「设置」标题/搜索/分组导航,
// 右栏当前分类标题、可滚动内容与窄屏分类选择器)。标题栏只保留一个「返回对话」，
// 点击它才统一校验并应用全部草稿；Esc 在无搜索词时走同一个应用并返回的入口。
func (u *UI) settingsPageView(c *mui.Context, tk *theme.Tokens) {
	// 页内搜索有词时 Esc 先清词；干净状态直接返回；有未保存修改时先确认，
	// 不再让 Esc 静默提交草稿。
	if !u.settingsLeaveConfirm && c.Shortcut(0, mui.KeyEscape) {
		switch {
		case strings.TrimSpace(u.settingsQuery) != "":
			// 清词后照常渲染本页:早退一帧会把搜索框卸载再重挂,
			// 焦点随之丢失,下一次 Esc 就无处投递、退不出设置。
			u.settingsQuery = ""
			c.Invalidate()
		case u.standaloneSettings:
			// 独立窗：Esc 先取消正在编辑的单项并丢弃未提交文本；没有编辑时
			// 直接关闭窗口。已经立即生效的设置不回滚，也不存在全局保存。
			if u.settingsEditing != "" {
				u.cancelSettingsEdit(c, u.settingsEditing)
				return
			}
			u.finishSettingsExit()
			c.Invalidate()
			return
		case u.settingsDirty():
			// 同清词:照常渲染设置页,确认框叠在上面;早退会卸载
			// 页内控件丢焦点。弹窗的 Esc 关闭由 Shortcut 消费
			// 语义挡住,不会被打开它的同一次 Esc 顺手关掉。
			u.settingsLeaveConfirm = true
			c.Invalidate()
		default:
			u.finishSettingsExit()
			c.Invalidate()
			return
		}
	}
	u.generalPane(c, tk)
}

// settingsLeaveDialog 是「有未保存修改时离开」的确认框。返回键本身已是
// 「保存并返回」；只有点「放弃更改」或按 Esc 才会来到这里，避免静默丢失或
// 静默提交。选择继续编辑时全部草稿保持原样。
func (u *UI) settingsLeaveDialog(c *mui.Context) {
	if !u.settingsPageOpen || !u.settingsLeaveConfirm {
		return
	}
	ok := kit.Modal(c, &u.settingsLeaveConfirm, feedback.ModalProps{
		Title: "放弃未保存的更改？", Width: 440,
		OkText: "放弃更改", CancelText: "继续编辑",
	}, func() {
		tk := theme.TokensOf(c)
		mui.Text(c, "当前设置还没有保存。放弃后，本次在各分类里做的修改都会丢失，并恢复为上次保存的设置。").
			FontSize(fontLabel).LineHeight(1.55).TextColor(tk.TextSecondary)
	})
	if ok {
		u.discardSettingsDraft(c)
		u.finishSettingsExit()
	}
}

// settingsFieldControl 将单个控件注册到既有表单校验中,但不重复生成 Onevra
// Settings 已经画出的标题与说明。form.Field 默认带 16 DIP 上下内边距,这里收成 0。
func settingsFieldControl(c *mui.Context, f *form.Form[app.Prefs], name string, value any, control func()) {
	form.Field(c, f, form.FieldProps{Name: name, Value: value}, control).PaddingY(0)
}

// settingsCategories 声明设置目录,顺序即左栏显示顺序。搜索、分组与行渲染全部
// 由 components.Settings 完成;这里的 Build 闭包只在条目可见时同步执行。
func (u *UI) settingsCategories(f *form.Form[app.Prefs]) []components.SettingsCategory {
	categories := []components.SettingsCategory{
		{
			ID: "profile", Title: "个人资料", Section: "常用", Icon: lucide.User(),
			Description: "你在对话里的显示名称", Groups: u.settingsProfileGroups(f),
		},
		{
			ID: "agent", Title: "Agent", Section: "常用", Icon: lucide.CPU(),
			Description: "RPC Agent 的可执行文件与 preset 路径", Groups: u.settingsAgentGroups(f),
		},
		{
			ID: "robot", Title: "机器人", Section: "常用", Icon: lucide.Bot(),
			Description: "数据目录、机器人根目录与无进展中断", Groups: u.settingsRobotGroups(f),
		},
		{
			ID: "env", Title: "环境", Section: "常用", Icon: lucide.Terminal(),
			Description: "检测并固定常用工具的路径", Groups: u.settingsEnvGroups(f),
		},
		{
			ID: "appearance-input", Title: "外观与输入", Section: "常用", Icon: lucide.Palette(),
			Description: "深浅色、主色调、界面皮肤与发送方式", Groups: u.settingsInputGroups(f),
		},
		{
			ID: "skill-audit", Title: "技能自检", Section: "高级", Icon: lucide.ShieldCheck(),
			Description: "定期盘点回顾生成的技能", Groups: u.settingsSkillAuditGroups(f),
		},
	}
	if u.hasPluginSlot(plugin.SlotSettingsTab) {
		categories = append(categories, components.SettingsCategory{
			ID: "plugin-settings", Title: "插件设置", Section: "高级", Icon: lucide.Puzzle(),
			Description: "插件通过 host.* 服务读取会话与设置；能力白名单由 plugin.json 决定",
			Groups: []components.SettingsGroup{{ID: "plugins", Items: []components.SettingsItem{{
				ID: "plugin-tabs", Title: "扩展设置", Stacked: true,
				Description: "由已安装插件贡献的设置页签", Keywords: []string{"插件", "host", "plugin.json"},
				Content: func(c *mui.Context) { u.pluginSettingsPane(c) },
			}}}},
		})
	}
	categories = append(categories, components.SettingsCategory{
		ID: "other", Title: "其他", Section: "高级", Icon: lucide.Settings(),
		Description: "重新运行首次设置向导", Groups: u.settingsOtherGroups(f),
	})
	return categories
}

// generalPane 画常规设置主体:整块 Onevra Settings 放进 form.View,保持原有
// form.Form 的字段登记、错误展示与草稿语义。设置页占满窗口宽度，
// 窄屏直接按整窗宽度判断。应用并退出统一走标题栏「返回对话」（或 Esc），
// 设置页内不再重复绘制取消、保存或关闭按钮。
func (u *UI) generalPane(c *mui.Context, tk *theme.Tokens) {
	f := u.settings
	beforeTab, beforeQuery := u.settingsTab, u.settingsQuery
	state := components.SettingsState{
		Category: settingsCategoryID(u.settingsTab),
		Query:    u.settingsQuery,
	}
	width, _ := c.Size()
	narrow := width < settingsWideWidth
	opts := components.SettingsOptions{
		Narrow:            narrow,
		Title:             "设置",
		SearchLabel:       "搜索设置",
		SearchPlaceholder: "搜索设置",
		CategoryLabel:     "设置分类",
		ResultsTitle:      "搜索结果",
		EmptyText:         "没有找到匹配的设置项",
	}
	// 整页宿主提供 Onevra Surface 作为底：左侧原生导航叠层和右侧设置内容
	// 因此共享同一块暖白/暖炭面，一直铺到窗口四边（标题栏以下）。
	root := mui.Column(c).Grow(1).Basis(0).FillWidth().MinWidth(0).MinHeight(0).
		Background(tk.BgContainer)
	root.Children(func() {
		// 宽屏面板居中限宽时，左侧留白并不是无归属的空白条：把原生 Settings
		// 导航的 3.5% 墨色叠层延伸到窗口左缘，与面板内导航拼成同一块连续
		// 暖色侧栏；右侧留白与面板右栏 Surface 同色，天然融为内容底。
		if margin := (float32(width) - settingsContentMax) / 2; margin > 0 && !u.standaloneSettings {
			mui.Box(c).Absolute().Top(0).Left(0).Bottom(0).Width(margin).
				Background(theme.Mix(tk.BgContainer, tk.Text, 0.035))
		}
		panel := form.View(c, f, form.Props[app.Prefs]{
			Variant: form.Borderless, Layout: form.Vertical, Gap: 0,
		}, func() {
			components.Settings(c, &state, u.settingsCategories(f), opts)
		})
		panel.Grow(1).Basis(0).FillWidth().MinWidth(0).MinHeight(0).MaxWidth(settingsContentMax)
		if u.standaloneSettings {
			// 独立窗口把有界面板贴左：原生导航从窗口 x=0 起铺底，不再因居中
			// 在原生导航之外多出一条 23–30px 的空白色带；右侧留白延续内容底。
			panel.AlignSelf(mui.Start)
		} else {
			panel.AlignSelf(mui.Center)
		}
	})
	// Settings 自己维护搜索词与当前分类;同帧写回宿主字段,让保存出错跳页与
	// 直接设置 u.settingsTab 的内部调用继续生效。保存校验若在本帧已把页面
	// 重定向到出错字段所在分类,则保留 fieldError 写入的目标,不被旧 state 覆盖。
	if u.settingsTab == beforeTab && u.settingsQuery == beforeQuery {
		u.settingsQuery = state.Query
		if tab, ok := settingsTabOfCategory(state.Category); ok {
			u.settingsTab = tab
		}
	}
	// 独立设置窗：本帧内控件改动的立即生效字段在这里写盘并应用；显式编辑
	// 项只改自己的草稿，直到该项的「保存」被点击。
	if u.standaloneSettings {
		u.flushImmediateSettings(c)
	}
}

// settingsProfileGroups 是「个人资料」。名称输入框按 Onevra 文档的宽控件建议
// 使用 Stacked,标题与说明在左上方,输入框占满整行。
func (u *UI) settingsProfileGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "identity", Items: []components.SettingsItem{{
		ID: "name", Title: "显示名称", Description: "显示在你发送的消息旁",
		Keywords: []string{"显示名称", "用户名", "名字", "昵称", "个人资料"},
		Stacked:  true,
		Build: func(c *mui.Context) {
			if u.standaloneSettings {
				u.editableSetting(c, theme.TokensOf(c), editName, "显示名称", u.settingSummary(editName), func() {
					mui.Row(c).Width(360).MaxWidthPercent(100).AlignSelf(mui.Start).Children(func() {
						kit.Input(c, &f.Values.Name, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "你的名字",
						}).Label("显示名称").FillWidth()
					})
				})
				return
			}
			settingsFieldControl(c, f, "name", f.Values.Name, func() {
				// form.Field 的竖排容器会把直接子控件横向拉伸；用显式的 360px
				// 行容器承载短文本输入，避免显示名称被拉成整个右栏的长条。
				mui.Row(c).Width(360).AlignSelf(mui.Start).Children(func() {
					kit.Input(c, &f.Values.Name, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "你的名字",
					}).Label("显示名称").FillWidth()
				})
			})
		},
	}}}}
}

// settingsAgentGroups 是「Agent」:RPC 运行时的可执行文件与 preset。
// 路径输入框与文件选择按钮同排,使用 Stacked 占满行宽。
func (u *UI) settingsAgentGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "runtime", Items: []components.SettingsItem{
		{
			ID: "runtime-path", Title: "Agent 路径",
			Description: "ada 可执行文件（或其他 RPC agent）；留空回落到环境变量 ADA_BOT_RUNTIME",
			Keywords:    []string{"Agent 路径", "preset", "runtime", "ada.exe", "RPC", "可执行文件"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editRuntimePath, "Agent 路径", u.settingSummary(editRuntimePath), func() {
						stretch(c, func() {
							u.settingsPath(c, &f.Values.RuntimePath, "runtime", "Agent 路径", "选择 ada.exe")
						})
					})
					return
				}
				settingsFieldControl(c, f, "runtime", f.Values.RuntimePath, func() {
					stretch(c, func() {
						u.settingsPath(c, &f.Values.RuntimePath, "runtime", "Agent 路径", "选择 ada.exe")
					})
				})
			},
		},
		{
			ID: "agent-preset", Title: "Agent preset",
			Description: "RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET",
			Keywords:    []string{"Agent preset", "preset", "runtime", "RPC", "装配"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editAgentPreset, "Agent preset", u.settingSummary(editAgentPreset), func() {
						stretch(c, func() {
							u.settingsPath(c, &f.Values.AgentPreset, "preset", "Agent preset", "选择 rpc preset")
						})
					})
					return
				}
				settingsFieldControl(c, f, "preset", f.Values.AgentPreset, func() {
					stretch(c, func() {
						u.settingsPath(c, &f.Values.AgentPreset, "preset", "Agent preset", "选择 rpc preset")
					})
				})
			},
		},
	}}}
}

// settingsRobotGroups 是「机器人」:家目录根、机器人根目录、无进展中断阈值。
func (u *UI) settingsRobotGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "storage", Items: []components.SettingsItem{
		{
			ID: "home-root", Title: "数据目录",
			Description: "技能、长期记忆、MCP 与任务清单的根目录；留空用 " + u.App.HomeRoot(),
			Keywords:    []string{"数据目录", "家目录根", "目录", "存储"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editHomeRoot, "数据目录", u.settingSummary(editHomeRoot), func() {
						stretch(c, func() {
							u.settingsDirPath(c, &f.Values.HomeRoot, "homeroot", "数据目录", "留空使用 "+u.App.HomeRoot())
						})
					})
					return
				}
				settingsFieldControl(c, f, "homeroot", f.Values.HomeRoot, func() {
					stretch(c, func() {
						u.settingsDirPath(c, &f.Values.HomeRoot, "homeroot", "数据目录", "留空使用 "+u.App.HomeRoot())
					})
				})
			},
		},
		{
			ID: "bot-root", Title: "机器人根目录",
			Description: "新建机器人时按名字建项目目录；留空用配置目录旁的 bots",
			Keywords:    []string{"机器人根目录", "项目目录", "目录", "存储"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editBotRoot, "机器人根目录", u.settingSummary(editBotRoot), func() {
						stretch(c, func() {
							u.settingsDirPath(c, &f.Values.BotRoot, "botroot", "机器人根目录", "留空使用默认目录")
						})
					})
					return
				}
				settingsFieldControl(c, f, "botroot", f.Values.BotRoot, func() {
					stretch(c, func() {
						u.settingsDirPath(c, &f.Values.BotRoot, "botroot", "机器人根目录", "留空使用默认目录")
					})
				})
			},
		},
		{
			ID: "idle-timeout", Title: "无进展中断",
			Description: "多久没有任何进展就中止这一轮（默认 10 分钟，1–60）",
			Keywords:    []string{"无进展中断", "超时", "卡住", "分钟", "timeout"},
			Stacked:     u.standaloneSettings,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editIdleTimeout, "无进展中断", u.settingSummary(editIdleTimeout), func() {
						settingsEditInput(c, &u.idleDraft, "无进展中断(分钟)", "10", 180)
					})
					return
				}
				settingsFieldControl(c, f, "idle", u.idleDraft, func() {
					kit.Input(c, &u.idleDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "10",
					}).Label("无进展中断(分钟)").Width(180)
				})
			},
		},
	}}}
}

// settingsSkillAuditGroups 是「技能自检」:定期盘点回顾生成的技能,处理重复/过期。
func (u *UI) settingsSkillAuditGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "skill-audit", Items: []components.SettingsItem{
		{
			ID: "skill-audit-enabled", Title: "定期自检",
			Description: "按周期盘点回顾生成的技能，处理重复与过期",
			Keywords:    []string{"定期自检", "技能", "周期", "自动"},
			Build: func(c *mui.Context) {
				settingsFieldControl(c, f, "skillaudit", !f.Values.SkillAuditOff, func() {
					choiceSwitch(c, &u.skillAuditOnDraft, "定期自检")
				})
			},
		},
		{
			ID: "skill-audit-hours", Title: "检查周期(小时)",
			Description: "默认 168 小时（7 天），建议不少于 24",
			Keywords:    []string{"检查周期", "小时", "频率", "技能"},
			Stacked:     u.standaloneSettings,
			Build: func(c *mui.Context) {
				if u.standaloneSettings {
					u.editableSetting(c, theme.TokensOf(c), editSkillAuditHours, "检查周期", u.settingSummary(editSkillAuditHours), func() {
						settingsEditInput(c, &u.skillAuditHoursDraft, "检查周期(小时)", "168", 180)
					})
					return
				}
				settingsFieldControl(c, f, "skillaudithours", u.skillAuditHoursDraft, func() {
					kit.Input(c, &u.skillAuditHoursDraft, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "168",
					}).Label("检查周期(小时)").Width(180)
				})
			},
		},
		{
			ID: "skill-audit-dry", Title: "只报告",
			Description: "只写报告，不合并、不归档、不改技能文件",
			Keywords:    []string{"只报告", "不改文件", "技能", "安全"},
			Build: func(c *mui.Context) {
				settingsFieldControl(c, f, "skillauditdry", f.Values.SkillAuditDryRun, func() {
					choiceSwitch(c, &f.Values.SkillAuditDryRun, "只报告，不动文件")
				})
			},
		},
		{
			ID: "skill-audit-polish", Title: "合并后润色",
			Description: "用当前模型润色合并后的正文；失败时保留原文",
			Keywords:    []string{"合并后润色", "润色", "模型", "技能"},
			Build: func(c *mui.Context) {
				settingsFieldControl(c, f, "skillauditpolish", !f.Values.SkillAuditPolishOff, func() {
					choiceSwitch(c, &u.skillAuditPolishOnDraft, "合并后润色")
				})
			},
		},
		{
			ID: "skill-audit-run", Title: "手动自检",
			Description: "仅处理回顾生成、未锁定的技能；用户与角色技能只报告",
			Keywords:    []string{"手动自检", "立即自检", "技能"},
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				if u.skillAuditBusy {
					mui.Text(c, "正在自检…").FontSize(fontCaption).TextColor(tk.TextTertiary)
				} else if kit.Button(c, "立即自检", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.runSkillAuditFromSettings(c)
				}
			},
		},
		{
			ID: "skill-audit-status", Title: "自检状态", Stacked: true,
			Description: "最近一次自检结果与概览",
			Keywords:    []string{"自检完成", "最近一次", "报告", "状态"},
			Content: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				mui.Column(c).FillWidth().Gap(spaceSM).Children(func() {
					u.skillAuditNoticeLine(c, tk)
					u.skillAuditSettingsSummary(c, tk)
				})
			},
		},
	}}}
}

// settingsInputGroups 是「外观与输入」。
func (u *UI) settingsInputGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	return []components.SettingsGroup{{ID: "appearance-input", Items: []components.SettingsItem{
		{
			ID: "theme", Title: "深浅色", Description: "跟随系统，或固定浅色/深色",
			Keywords: []string{"外观", "深浅色", "跟随系统", "浅色", "深色", "主题色", "明暗"},
			Stacked:  true,
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				settingsFieldControl(c, f, "theme", f.Values.Theme, func() {
					if fixed := design.SkinFixedMode(f.Values.Skin); fixed != "" {
						label := "当前皮肤固定为浅色外观"
						if fixed == "dark" {
							label = "当前皮肤固定为暗色外观"
						}
						mui.Text(c, label).FontSize(fontLabel).FontWeight(500).TextColor(tk.Text)
						mui.Text(c, "单色皮肤包自带完整调色板；切回默认或双色皮肤后，可在这里选择跟随系统、浅色或深色。").
							FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
						return
					}
					idx := themeSegmentIndex(f.Values.Theme)
					tabs := components.Tabs(c, &idx, components.TabsSegmented, "跟随系统", "浅色", "深色")
					tabs.List.Label("深浅色")
					if tabs.List.Changed() || idx != themeSegmentIndex(f.Values.Theme) {
						f.Values.Theme = themeSegmentValue(idx)
					}
				})
			},
		},
		{
			ID: "accent", Title: "主色调", Description: "按钮、开关和选中项的颜色",
			Keywords: []string{"外观", "主题色", "主色调", "强调色", "配色", "颜色", "赤陶", "靛蓝"},
			Stacked:  true,
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				settingsFieldControl(c, f, "accent", f.Values.Accent, func() {
					if design.NormalizeSkin(f.Values.Skin) != "onevra" {
						info, _ := design.SkinInfoOf(f.Values.Skin)
						mui.Text(c, "当前使用「"+info.Name+"」自带的强调色；皮肤决定配色时主色调仅在切回默认皮肤后生效。").
							FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
						return
					}
					u.accentPicker(c, tk, f)
				})
			},
		},
		{
			ID: "skin", Title: "界面皮肤",
			Description: "整套配色、字体气质与圆角；默认中性灰阶，其它皮肤来自 Bowel 的声明式皮肤包，保留作者配色",
			Keywords:    []string{"皮肤", "皮肤包", "skin", "外观", "主题", "Onevra", "Bowel", "荧光屏", "蓝图", "樱", "极光"},
			Stacked:     true,
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				settingsFieldControl(c, f, "skin", f.Values.Skin, func() {
					u.skinPicker(c, tk, f)
				})
			},
		},
		{
			ID: "enter-to-send", Title: "Enter 发送",
			Description: "关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送",
			Keywords:    []string{"Enter 发送", "Enter", "发送", "换行", "输入"},
			Build: func(c *mui.Context) {
				settingsFieldControl(c, f, "enter", f.Values.EnterToSend, func() {
					choiceSwitch(c, &f.Values.EnterToSend, "Enter 发送")
				})
			},
		},
	}}}
}

// builtinHealthText 是关于页插件装载健康一行:期望/实际/缺失 id
// 列表/已停用,缺失不再静默。纯函数便于单测。
func builtinHealthText(h plugins.BuiltinHealth) string {
	missing := "无"
	if len(h.Missing) > 0 {
		missing = strings.Join(h.Missing, ", ")
	}
	disabled := "无"
	if len(h.Disabled) > 0 {
		disabled = strings.Join(h.Disabled, ", ")
	}
	return "期望 " + strconv.Itoa(h.Expected) + " · 已装载 " + strconv.Itoa(len(h.Loaded)) +
		" · 缺失: " + missing + " · 已停用: " + disabled
}

// settingsOtherGroups 是「其他」:关于（版本核对）+ 重新走首次引导。
func (u *UI) settingsOtherGroups(f *form.Form[app.Prefs]) []components.SettingsGroup {
	about := func(id, title, desc, value string) components.SettingsItem {
		return components.SettingsItem{
			ID: id, Title: title, Description: desc,
			Keywords: []string{"版本", "关于", "version", "提交", "构建"},
			Build: func(c *mui.Context) {
				tk := theme.TokensOf(c)
				mui.Text(c, value).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
			},
		}
	}
	// 五件套版本检测与 footer 共用一份快照;进关于页时确保已探测。
	u.ensureComponentProbe(false)
	health := plugins.BuiltinHealth{Expected: plugins.ExpectedBuiltinCount()}
	healthDesc := "插件宿主未启动，内置面板未装载"
	if u.Plugins != nil {
		health = u.Plugins.BuiltinHealth()
		healthDesc = "builtinIDs 口径；缺失=目录不存在或装载失败（原因见宿主日志），已停用是用户选择不算缺失"
		if health.Root != "" {
			healthDesc += "。插件根: " + health.Root
		} else {
			healthDesc += "。未找到插件根（需 exe 旁 plugins/ 配套目录）"
		}
	}
	aboutItems := []components.SettingsItem{
		about("app-version", "应用版本", "仓库根 VERSION；dev 表示本地调试构建，不是发布版", app.VersionText()),
	}
	// 五件逐件核对:版本·提交·构建时间 + 状态(同批绿、不一致/缺失/
	// 未报告红)。ada 运行时不在同批时内置插件修复不生效,必须看得见。
	if u.compReport != nil {
		for _, comp := range u.compReport.Components {
			comp := comp
			aboutItems = append(aboutItems, components.SettingsItem{
				ID: "component-" + comp.Name, Title: comp.Label,
				Description: "与桌面提交核对；五件与 plugins/ 应同批换新",
				Keywords:    []string{"版本", "关于", "version", "提交", "构建", comp.Name},
				Build: func(c *mui.Context) {
					tk := theme.TokensOf(c)
					mui.Column(c).Gap(spaceXS).Children(func() {
						// 值可换行、状态不收缩:右栏窄时先保「不一致」三字完整。
						mui.Row(c).Gap(spaceLG).AlignItems(mui.Start).Children(func() {
							mui.Text(c, componentValueText(comp)).FontSize(fontCaption).
								TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
							mui.Text(c, comp.Status.Label()).FontSize(fontCaption).
								TextColor(componentStatusColor(tk, comp.Status)).SingleLine().Shrink(0)
						})
						if comp.Detail != "" || comp.Path != "" {
							detail := comp.Detail
							if comp.Path != "" {
								if detail != "" {
									detail += " · "
								}
								detail += comp.Path
							}
							mui.Text(c, detail).FontSize(11).TextColor(tk.TextTertiary)
						}
					})
				},
			})
		}
		aboutItems = append(aboutItems,
			about("plugins-count", "plugins 配套", "与 exe 同目录的插件目录计数", pluginsCountText(u.compReport)))
	} else {
		aboutItems = append(aboutItems,
			about("components-probing", "五件套版本", "逐件 --version 核对提交", "检测中…"))
	}
	aboutItems = append(aboutItems, components.SettingsItem{
		ID: "components-recheck", Title: "重新检测",
		Description: "换新文件后不必重启桌面即可复核五件提交",
		Keywords:    []string{"版本", "检测", "version", "提交"},
		Build: func(c *mui.Context) {
			label := "重新检测"
			if u.compProbing {
				label = "检测中…"
			}
			if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.compProbing {
				u.ensureComponentProbe(true)
			}
		},
	})
	return []components.SettingsGroup{
		{ID: "about", Title: "关于", Items: append(aboutItems, []components.SettingsItem{
			{
				ID: "builtin-plugin-health", Title: "内置插件装载", Description: healthDesc,
				Keywords: []string{"插件装载", "内置插件", "缺失", "plugins"},
				Build: func(c *mui.Context) {
					tk := theme.TokensOf(c)
					mui.Text(c, builtinHealthText(health)).FontSize(fontCaption).TextColor(tk.TextSecondary)
				},
			},
		}...)},
		{ID: "onboarding", Items: []components.SettingsItem{{
			ID: "rerun-onboarding", Title: "设置向导",
			Description: "重新走一遍首次引导：数据目录、机器人根目录、agent 与供应商。",
			Keywords:    []string{"设置向导", "重新运行", "首次引导", "onboarding"},
			Build: func(c *mui.Context) {
				if kit.Button(c, "重新运行设置向导", action.ButtonProps{Size: theme.Small}).Clicked() {
					if u.standaloneSettings {
						if u.rerunOnboarding == nil {
							// 没有宿主桥接时不把独立窗切成既无设置也无向导的空壳。
							return
						}
						// 主动重跑向导视为放弃设置草稿：先恢复基线使关闭不再被
						// 脏状态拦截，再交主窗进入引导并关闭本设置窗。
						u.discardSettingsDraft(nil)
						u.rerunOnboarding()
						u.finishSettingsExit()
						return
					}
					u.settingsPageOpen = false
					u.startOnboarding()
				}
			},
		}}}}
}

// settingsHeading 是供应商页右栏沿用的页面标题：22px/700 的页面名加一行常驻说明，
// 与常规设置右侧 Onevra Settings 标题保持同一层级。
func settingsHeading(c *mui.Context, tk *theme.Tokens, label, desc string) {
	mui.Column(c).AlignSelf(mui.Stretch).Gap(spaceSM).Children(func() {
		mui.Text(c, label).FontSize(fontPage).FontWeight(700).TextColor(tk.Text)
		if desc != "" {
			mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextSecondary)
		}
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

// accentPicker 是「主色调」色板:七个预设色点,选中项带勾,右侧是当前明暗模式
// 下主色的色值读数。独立窗点选即立即写盘应用；旧内嵌页仍只改草稿待保存。
func (u *UI) accentPicker(c *mui.Context, tk *theme.Tokens, f *form.Form[app.Prefs]) {
	current := design.NormalizeAccent(f.Values.Accent)
	mui.Row(c).FillWidth().Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			for _, p := range design.Presets() {
				p := p
				selected := current == p.Key
				bg, fg := design.Swatch(p.Key, tk.Dark)
				b := mui.RadioBase(c.Key("accent-"+p.Key), &f.Values.Accent, p.Key).
					Size(24, 24).Radius(12).Center().Cursor(mui.CursorPointer).Background(bg)
				b.Label(p.Label)
				if b.Hovered() && !selected {
					b.Opacity(0.86)
				}
				if selected {
					b.Children(func() { mui.Icon(c, lucide.Check()).FontSize(12).TextColor(fg) })
				}
				kit.Tooltip(c, b, p.Label, overlay.TooltipProps{})
				if b.Clicked() {
					f.Values.Accent = p.Key
				}
			}
		})
		// 色值与色板是同一语义组：紧邻色板显示，不再被弹性空白推到屏幕最右端。
		mui.Row(c).Height(26).PaddingX(spaceMD).AlignItems(mui.Center).Radius(tk.BorderRadiusSM).
			Border(1, design.ControlBorder(tk)).Background(tk.BgContainer).Children(func() {
			mui.Text(c, design.AccentHex(current, tk.Dark)).FontSize(fontCaption).TextColor(tk.TextSecondary)
		})
		mui.Spacer(c)
	})
}
