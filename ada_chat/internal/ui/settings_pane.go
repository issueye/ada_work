package ui

// 常规设置页:真保留式(批 E 第三轮,见 settings_retained.go)。
//
// 每个分类是左栏一个大项,分类内按分组声明可搜索的设置条目元数据;
// 导航、搜索、行布局与控件都在 retained 视图里,值仍由 App 的
// Prefs 草稿与 form.Form 管理,点标题栏的「返回对话」才统一校验、
// 写盘并应用；设置页内不再另放取消、保存或关闭按钮。

import (
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"reflect"
	"strconv"
	"strings"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/rkit"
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
// 隐藏，Narrow 直接按整窗宽度判断。断点取窄窗设计宽 760(UI v2 批2):
// 旧值 620 小于窗口最小宽 640,分类选择器是死代码;提至 760 后
// 640-760 区间选择器可达,>=760 左栏导航+内容仍放得下。
// 不降 MinWidth 到 560:主窗 640 下限与侧栏图标轨/对话保底口径已定,
// 为设置页单降会让主窗进入未验证的极窄布局。
const settingsWideWidth float32 = 760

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
func (u *UI) discardSettingsDraft(c *hostui.Context) {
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
func (u *UI) settingsPageView(c *hostui.Context, tk *theme.Tokens) {
	// 页内搜索有词时 Esc 先清词；干净状态直接返回；有未保存修改时先确认，
	// 不再让 Esc 静默提交草稿。
	if !u.settingsLeaveConfirm && c.Shortcut(0, ui.KeyEscape) {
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
	u.settingsContentView(c, tk)
}

// settingsLeaveDialog 是「有未保存修改时离开」的确认框。返回键本身已是
// 「保存并返回」；只有点「放弃更改」或按 Esc 才会来到这里，避免静默丢失或
// 静默提交。选择继续编辑时全部草稿保持原样。真保留式壳(批 E 第三轮)。
func (u *UI) settingsLeaveDialog(c *hostui.Context) {
	open := u.settingsPageOpen && u.settingsLeaveConfirm
	if !open {
		u.settingsLeaveConfirm = false
	}
	u.modalPush(c, "settings-leave", &u.settingsLeaveConfirm, modalSpec{
		Title: "放弃未保存的更改？", Width: 440,
		OkText: "放弃更改", CancelText: "继续编辑",
		Body: "当前设置还没有保存。放弃后，本次在各分类里做的修改都会丢失，并恢复为上次保存的设置。",
	}, func() {
		u.modalSnapText("settings-leave",
			func(v *rkit.ModalSnapshot) string { return v.Body },
			fontLabel, func(t *theme.Tokens) style.Color { return t.TextSecondary })
	}, func() {
		u.discardSettingsDraft(c)
		u.finishSettingsExit()
		c.Invalidate()
	}, func() {
		u.settingsLeaveConfirm = false
		c.Invalidate()
	})
}

// settingsCategoriesMeta 声明设置目录元数据,顺序即左栏显示顺序。
// 控件按条目 ID 在 settings_controls_retained.go 分发构建。
func (u *UI) settingsCategoriesMeta() []settingsCatMeta {
	categories := []settingsCatMeta{
		{ID: "profile", Title: "个人资料", Section: "常用", Icon: "profile",
			Description: "你在对话里的显示名称", Groups: []settingsGroupMeta{{ID: "identity", Items: []settingsItemMeta{{
				ID: "name", Title: "显示名称", Description: "显示在你发送的消息旁",
				Keywords: []string{"显示名称", "用户名", "名字", "昵称", "个人资料"},
				Stacked:  true, ErrName: "name",
			}}}}},
		{ID: "agent", Title: "Agent", Section: "常用", Icon: "agent",
			Description: "RPC Agent 的可执行文件与 preset 路径", Groups: []settingsGroupMeta{{ID: "runtime", Items: []settingsItemMeta{
				{ID: "runtime-path", Title: "Agent 路径",
					Description: "ada 可执行文件（或其他 RPC agent）；留空回落到环境变量 ADA_BOT_RUNTIME",
					Keywords:    []string{"Agent 路径", "preset", "runtime", "ada.exe", "RPC", "可执行文件"},
					Stacked:     true, ErrName: "runtime"},
				{ID: "agent-preset", Title: "Agent preset",
					Description: "RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET",
					Keywords:    []string{"Agent preset", "preset", "runtime", "RPC", "装配"},
					Stacked:     true, ErrName: "preset"},
			}}}},
		{ID: "robot", Title: "机器人", Section: "常用", Icon: "robot",
			Description: "数据目录、机器人根目录与无进展中断", Groups: []settingsGroupMeta{{ID: "storage", Items: []settingsItemMeta{
				{ID: "home-root", Title: "数据目录",
					Keywords: []string{"数据目录", "家目录根", "目录", "存储"},
					Stacked:  true, ErrName: "homeroot"},
				{ID: "bot-root", Title: "机器人根目录",
					Description: "新建机器人时按名字建项目目录；留空用配置目录旁的 bots",
					Keywords:    []string{"机器人根目录", "项目目录", "目录", "存储"},
					Stacked:     true, ErrName: "botroot"},
				{ID: "idle-timeout", Title: "无进展中断",
					Description: "多久没有任何进展就中止这一轮（默认 10 分钟，1–60）",
					Keywords:    []string{"无进展中断", "超时", "卡住", "分钟", "timeout"},
					Stacked:     u.standaloneSettings, ErrName: "idle"},
			}}}},
		{ID: "env", Title: "环境", Section: "常用", Icon: "env",
			Description: "检测并固定常用工具的路径", Groups: u.settingsEnvGroupsMeta()},
		{ID: "appearance-input", Title: "外观与输入", Section: "常用", Icon: "appearance-input",
			Description: "深浅色、主色调、界面皮肤与发送方式", Groups: []settingsGroupMeta{{ID: "appearance-input", Items: []settingsItemMeta{
				{ID: "theme", Title: "深浅色", Description: "跟随系统，或固定浅色/深色",
					Keywords: []string{"外观", "深浅色", "跟随系统", "浅色", "深色", "主题色", "明暗"},
					Stacked:  true, ErrName: "theme"},
				{ID: "accent", Title: "主色调", Description: "按钮、开关和选中项的颜色",
					Keywords: []string{"外观", "主题色", "主色调", "强调色", "配色", "颜色", "赤陶", "靛蓝"},
					Stacked:  true, ErrName: "accent"},
				{ID: "skin", Title: "界面皮肤",
					Description: "整套配色、字体气质与圆角；默认中性灰阶，其它皮肤来自 Bowel 的声明式皮肤包，保留作者配色",
					Keywords:    []string{"皮肤", "皮肤包", "skin", "外观", "主题", "Onevra", "Bowel", "荧光屏", "蓝图", "樱", "极光"},
					Stacked:     true, ErrName: "skin"},
				{ID: "enter-to-send", Title: "Enter 发送",
					Description: "关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送",
					Keywords:    []string{"Enter 发送", "Enter", "发送", "换行", "输入"},
					ErrName:     "enter"},
			}}}},
		{ID: "skill-audit", Title: "技能自检", Section: "高级", Icon: "skill-audit",
			Description: "定期盘点回顾生成的技能", Groups: []settingsGroupMeta{{ID: "skill-audit", Items: []settingsItemMeta{
				{ID: "skill-audit-enabled", Title: "定期自检",
					Description: "按周期盘点回顾生成的技能，处理重复与过期",
					Keywords:    []string{"定期自检", "技能", "周期", "自动"},
					ErrName:     "skillaudit"},
				{ID: "skill-audit-hours", Title: "检查周期(小时)",
					Description: "默认 168 小时（7 天），建议不少于 24",
					Keywords:    []string{"检查周期", "小时", "频率", "技能"},
					Stacked:     u.standaloneSettings, ErrName: "skillaudithours"},
				{ID: "skill-audit-dry", Title: "只报告",
					Description: "只写报告，不合并、不归档、不改技能文件",
					Keywords:    []string{"只报告", "不改文件", "技能", "安全"},
					ErrName:     "skillauditdry"},
				{ID: "skill-audit-polish", Title: "合并后润色",
					Description: "用当前模型润色合并后的正文；失败时保留原文",
					Keywords:    []string{"合并后润色", "润色", "模型", "技能"},
					ErrName:     "skillauditpolish"},
				{ID: "skill-audit-run", Title: "手动自检",
					Description: "仅处理回顾生成、未锁定的技能；用户与角色技能只报告",
					Keywords:    []string{"手动自检", "立即自检", "技能"}},
				{ID: "skill-audit-status", Title: "自检状态", Stacked: true,
					Description: "最近一次自检结果与概览",
					Keywords:    []string{"自检完成", "最近一次", "报告", "状态"}},
			}}}},
	}
	if u.hasPluginSlot(plugin.SlotSettingsTab) {
		categories = append(categories, settingsCatMeta{
			ID: "plugin-settings", Title: "插件设置", Section: "高级", Icon: "plugin-settings",
			Description: "插件通过 host.* 服务读取会话与设置；能力白名单由 plugin.json 决定",
			Groups: []settingsGroupMeta{{ID: "plugins", Items: []settingsItemMeta{{
				ID: "plugin-tabs", Title: "扩展设置", Stacked: true,
				Description: "由已安装插件贡献的设置页签",
				Keywords:    []string{"插件", "host", "plugin.json"},
			}}}},
		})
	}
	categories = append(categories, settingsCatMeta{
		ID: "other", Title: "其他", Section: "高级", Icon: "other",
		Description: "重新运行首次设置向导", Groups: u.settingsOtherGroupsMeta(),
	})
	return categories
}

// settingsOtherGroupsMeta 是「其他」:关于（版本核对）+ 重新走首次引导。
func (u *UI) settingsOtherGroupsMeta() []settingsGroupMeta {
	about := func(id, title, desc string) settingsItemMeta {
		return settingsItemMeta{
			ID: id, Title: title, Description: desc,
			Keywords: []string{"版本", "关于", "version", "提交", "构建"},
		}
	}
	aboutItems := []settingsItemMeta{
		about("app-version", "应用版本", "仓库根 VERSION；dev 表示本地调试构建，不是发布版"),
	}
	if u.compReport != nil {
		for _, comp := range u.compReport.Components {
			aboutItems = append(aboutItems, settingsItemMeta{
				ID: "component-" + comp.Name, Title: comp.Label,
				Description: "与桌面提交核对；五件与 plugins/ 应同批换新",
				Keywords:    []string{"版本", "关于", "version", "提交", "构建", comp.Name},
			})
		}
		aboutItems = append(aboutItems,
			about("plugins-count", "plugins 配套", "与 exe 同目录的插件目录计数"))
	} else {
		aboutItems = append(aboutItems,
			about("components-probing", "五件套版本", "逐件 --version 核对提交"))
	}
	aboutItems = append(aboutItems, settingsItemMeta{
		ID: "components-recheck", Title: "重新检测",
		Description: "换新文件后不必重启桌面即可复核五件提交",
		Keywords:    []string{"版本", "检测", "version", "提交"},
	}, settingsItemMeta{
		ID: "builtin-plugin-health", Title: "内置插件装载",
		Keywords: []string{"插件装载", "内置插件", "缺失", "plugins"},
	})
	return []settingsGroupMeta{
		{ID: "about", Title: "关于", Items: aboutItems},
		{ID: "onboarding", Items: []settingsItemMeta{{
			ID: "rerun-onboarding", Title: "设置向导",
			Description: "重新走一遍首次引导：数据目录、机器人根目录、agent 与供应商。",
			Keywords:    []string{"设置向导", "重新运行", "首次引导", "onboarding"},
		}}},
	}
}

// settingsMount 挂常规设置主体:整页底 + 居中限宽的 retained
// 设置面板。宽屏面板居中限宽时左侧留白延伸导航叠层色,与面板
// 内导航拼成同一块连续侧栏;独立窗口面板贴左。
func (u *UI) settingsMount() {
	br := u.settingsBridge()
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Dynamic(func() s.Attr { return s.Background(br.Tk.Get().BgContainer) }),
	).Children(func() {
		ui.Show(func() bool {
			return !u.standaloneSettings && u.winWidthSig().Get() > settingsContentMax
		}, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					t := br.Tk.Get()
					margin := (u.winWidthSig().Get() - settingsContentMax) / 2
					return s.Of(s.Width(margin),
						s.Background(theme.Mix(t.BgContainer, t.Text, 0.035)))
				}))
		})
		align := s.Center
		if u.standaloneSettings {
			align = s.Start
		}
		ui.Column().Style(
			s.Grow(1), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0),
			s.MaxWidth(settingsContentMax), s.AlignSelf(align),
		).Children(func() {
			br.Builds++
			br.view(u)
		})
	})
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
