package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// —— 设置界面 ——
//
// Agent 已并入常规设置(settingsTabAgent);供应商管理是独立的主区 page。
// 两个页面的入口都在左下角用户 Popover;常规设置还可从标题栏齿轮进入。
// 同一帧只保留一个整页,页面保存时写偏好并落盘。

// openProviderSettings 从已保存偏好载入供应商工作列表并打开管理整页；
// 此后页内每次增删改都立即写回并落盘，不再保留整页级提交草稿。
func (u *UI) openProviderSettings() {
	u.settings.ResetTo(u.App.Prefs)
	u.App.Prefs.EnsureProviders()
	u.showKey = false
	u.userMenu = false
	u.settingsPageOpen = false
	u.providerList = cloneProviders(u.App.Prefs.Providers)
	u.providerTags = append([]string(nil), u.App.Prefs.ThinkingTags...)
	u.newTag = ""
	u.providerDeleteUp, u.modelDeleteUp = false, false
	u.modelDeleteIdx = -1
	u.providerActive = u.App.Prefs.ActiveProvider
	u.providerIdx = 0
	for i := range u.providerList {
		if u.providerList[i].ID == u.providerActive {
			u.providerIdx = i
		}
	}
	u.providerTab = 0
	u.providerQuery = ""
	u.providerErr = ""
	u.providerEditor = false
	u.providerEdit = -1
	u.providerDraft = app.Provider{}
	u.providerDraftErr = ""
	u.modelEditor = false
	u.modelErr = ""
	u.memoryPage = false
	u.pluginListPage = false
	u.teamOverviewPage = false
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
	u.providerPageOpen = true
}

// savePrefs 保存常规设置(含 Agent)的草稿:所有字段一起校验,写回偏好并落盘。
// 它是标题栏「返回对话」和 Esc 的统一应用入口；校验失败时保持设置页并定位错误。
func (u *UI) savePrefs(c *mui.Context) {
	// 在规范化之前记录是否真的有改动：只是打开看看再返回不应写盘或报「已保存」。
	dirty := u.settingsDirty()
	v := u.settings.Values
	v.Name = strings.TrimSpace(v.Name)
	v.Accent = design.NormalizeAccent(v.Accent)
	v.Skin = design.NormalizeSkin(v.Skin)
	v.RuntimePath = strings.TrimSpace(v.RuntimePath)
	v.AgentPreset = strings.TrimSpace(v.AgentPreset)
	v.BotRoot = strings.TrimSpace(v.BotRoot)
	v.HomeRoot = strings.TrimSpace(v.HomeRoot)
	v.Provider = strings.ToLower(strings.TrimSpace(v.Provider))
	v.Endpoint = strings.TrimSpace(v.Endpoint)
	v.Model = strings.TrimSpace(v.Model)
	v.APIKey = strings.TrimSpace(v.APIKey)
	if !u.checkAgent(c, &v) {
		return
	}
	idle, ok := u.checkGeneral(c, &v)
	if !ok {
		return
	}
	v.TurnIdleMinutes = idle
	// 独立窗口与主窗共享 App：只把草稿中真正改过的常规字段补丁到当前
	// 偏好上，保留主窗期间写入的主题、供应商、插件停用列表与模板。
	// 不能直接用整份旧表单快照覆盖 App.Prefs。
	current := u.App.Prefs
	v = mergeSettingsPrefs(u.settingsPrefsBaseline, v, current)
	v.SyncLegacy()
	oldPrefs := current
	u.App.Prefs = v
	if err := u.App.SavePrefs(); err != nil {
		// 写盘失败时恢复内存偏好并保持设置页/窗口打开，用户可修正后重试；
		// 不把「已应用」当成「已保存」。
		u.App.Prefs = oldPrefs
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "保存设置失败", Description: "写入配置文件失败: " + err.Error(), Type: feedback.ToastError,
		})
		return
	}
	u.settings.ResetTo(v)
	u.captureSettingsBaseline()
	u.settingsLeaveConfirm = false
	// 周期/开关保存后立刻重启循环,不必等下次启动;关闭时这里只停旧循环。
	u.App.ReloadSkillAuditLoop(u.App.SkillAuditConfig())
	// leader 监听同样立即重载:新阈值、冷却和配额从下一帧起生效。
	u.App.ReloadTeamWatchLoop(u.App.TeamWatchConfig())
	if dirty {
		if u.standaloneSettings && u.settingsApplied != nil {
			u.settingsApplied()
		} else {
			feedback.ShowToast(c, feedback.ToastProps{Title: "设置已保存", Type: feedback.ToastSuccess})
		}
	}
	if u.standaloneSettings {
		u.finishSettingsExit()
		return
	}
	u.settingsPageOpen = false
}

func (u *UI) checkAgent(c *mui.Context, v *app.Prefs) bool {
	if v.AgentPreset == "" && strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME_ARGS")) == "" {
		u.fieldError(c, "preset", "RPC 需要 Agent preset 或 ADA_BOT_RUNTIME_ARGS")
		return false
	}
	if v.RuntimePath != "" {
		abs, err := filepath.Abs(v.RuntimePath)
		if err != nil {
			u.fieldError(c, "runtime", "路径非法")
			return false
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			u.fieldError(c, "runtime", "文件不存在")
			return false
		}
		v.RuntimePath = abs
	}
	if v.AgentPreset != "" {
		abs, err := filepath.Abs(v.AgentPreset)
		if err != nil {
			u.fieldError(c, "preset", "路径非法")
			return false
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			u.fieldError(c, "preset", "文件不存在")
			return false
		}
		v.AgentPreset = abs
	}
	return true
}

// checkGeneral 校验常规设置自己的字段:机器人根目录留空表示跟随默认
// (配置目录旁的 bots/),否则必须是一个已存在的目录——导入时直接在它下面建工作区,
// checkGeneral 校验常规设置自己的字段,并返回解析出的「无进展中断分钟数」。
//
// 三个字段的约束不同:数据目录与机器人根目录留空表示跟随默认,非空必须是已存在的
// 目录;无进展中断留空表示用默认 10 分钟,填了必须是 1..60 的整数(太小会把工具多的
// 长任务误杀,太大等于放羊)。
func (u *UI) checkGeneral(c *mui.Context, v *app.Prefs) (int, bool) {
	u.envPathErr = ""
	// 数据目录(家目录根):它决定技能/记忆/任务落在哪,存一个打错的路径会让机器人「失忆」。
	if v.HomeRoot != "" {
		abs, err := filepath.Abs(v.HomeRoot)
		if err != nil {
			u.fieldError(c, "homeroot", "路径非法")
			return 0, false
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			u.fieldError(c, "homeroot", "目录不存在")
			return 0, false
		}
		v.HomeRoot = abs
	}
	if v.BotRoot != "" {
		abs, err := filepath.Abs(v.BotRoot)
		if err != nil {
			u.fieldError(c, "botroot", "路径非法")
			return 0, false
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			u.fieldError(c, "botroot", "目录不存在")
			return 0, false
		}
		v.BotRoot = abs
	}
	envPaths, err := app.ValidateEnvPaths(u.envPathRows)
	if err != nil {
		u.envPathErr = err.Error()
		u.fieldError(c, "envpaths", err.Error())
		return 0, false
	}
	v.EnvPaths = envPaths
	idle := 0
	if raw := strings.TrimSpace(u.idleDraft); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 60 {
			u.fieldError(c, "idle", "填 1–60 的整数,或留空用默认 10 分钟")
			return 0, false
		}
		idle = n
	}

	hours := 168
	if rawHours := strings.TrimSpace(u.skillAuditHoursDraft); rawHours != "" {
		n, err := strconv.Atoi(rawHours)
		if err != nil || n < 1 || n > 8760 {
			u.fieldError(c, "skillaudithours", "填 1–8760 的整数(小时),或留空用默认 168")
			return 0, false
		}
		hours = n
	}
	v.SkillAuditOff = !u.skillAuditOnDraft
	v.SkillAuditPolishOff = !u.skillAuditPolishOnDraft
	v.SkillAuditIntervalHours = hours
	watchValue := func(raw, field, label string, lo, hi int) (int, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return 0, true
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < lo || n > hi {
			u.fieldError(c, field, label+"填 "+strconv.Itoa(lo)+"–"+strconv.Itoa(hi)+" 的整数，或留空用默认")
			return 0, false
		}
		return n, true
	}
	idleWatch, ok := watchValue(u.teamWatchIdleDraft, "teamwatchidle", "无活动提醒", 1, 1440)
	if !ok {
		return 0, false
	}
	longWatch, ok := watchValue(u.teamWatchLongDraft, "teamwatchlong", "长任务提醒", 1, 1440)
	if !ok {
		return 0, false
	}
	cooldownWatch, ok := watchValue(u.teamWatchCooldownDraft, "teamwatchcooldown", "同一任务冷却", 1, 1440)
	if !ok {
		return 0, false
	}
	maxWatch, ok := watchValue(u.teamWatchMaxDraft, "teamwatchmax", "每任务每小时提醒上限", 1, 1000)
	if !ok {
		return 0, false
	}
	v.TeamWatchOff = !u.teamWatchOnDraft
	v.TeamWatchIdleMinutes = idleWatch
	v.TeamWatchLongMinutes = longWatch
	v.TeamWatchCooldownMinutes = cooldownWatch
	v.TeamWatchMaxPerHour = maxWatch
	return idle, true
}

// fieldError 把错误挂到表单字段上并重画这一帧:弹窗保持打开,错误显示在字段下。
func (u *UI) fieldError(c *mui.Context, name, msg string) {
	u.settings.SetError(name, msg)
	// 搜索结果是跨分类的临时视图;保存失败时退出搜索,确保出错控件可见。
	u.settingsQuery = ""
	// 字段可能不在当前这一页:把左栏切到它所在的大项,否则用户看不到错误。
	switch name {
	case "runtime", "preset":
		u.settingsTab = settingsTabAgent
	case "homeroot", "botroot", "idle":
		u.settingsTab = settingsTabRobot
	case "envpaths":
		u.settingsTab = settingsTabEnv
	case "skillaudithours":
		u.settingsTab = settingsTabSkillAudit
	case "teamwatchidle", "teamwatchlong", "teamwatchcooldown", "teamwatchmax":
		u.settingsTab = settingsTabTeamWatch
	}
	c.Invalidate()
}

// apiKeyInput 默认遮住密钥，并提供临时显示按钮。
func (u *UI) apiKeyInput(c *mui.Context, value *string) {
	mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			input := kit.Input(c, value, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "sk-…",
			}).Label("API Key")
			if !u.showKey {
				input.Password()
			}
		})
		icon, title := lucide.Eye(), "显示 API Key"
		if u.showKey {
			icon, title = lucide.EyeOff(), "隐藏 API Key"
		}
		if kit.ActionIcon(c, icon, small(title)).Clicked() {
			u.showKey = !u.showKey
		}
	})
}

// settingsPath 是设置页的一行路径：输入框 + 系统文件选择器。
func (u *UI) settingsPath(c *mui.Context, value *string, kind, label, placeholder string) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			kit.Input(c, value, field.InputProps{
				Variant: field.InputOutlined, Placeholder: placeholder,
			}).Label(label)
		})
		text := "选择文件"
		if u.pathPicking == kind {
			text = "选择中…"
		}
		if kit.Button(c, text, action.ButtonProps{Size: theme.Small}).Clicked() && u.pathPicking == "" {
			u.pickSettingsFile(kind, value)
		}
	})
}

// settingsDirPath 是设置页的一行目录:输入框 + 系统目录选择器。
// 选择器与机器人对话框的「选择目录」是同一个(Dialog.Open 的 Directory 模式)。
func (u *UI) settingsDirPath(c *mui.Context, value *string, kind, label, placeholder string) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			kit.Input(c, value, field.InputProps{
				Variant: field.InputOutlined, Placeholder: placeholder,
			}).Label(label)
		})
		text := "选择" + label
		if u.pathPicking == kind {
			text = "选择中…"
		}
		if kit.Button(c, text, action.ButtonProps{Size: theme.Small}).Clicked() && u.pathPicking == "" {
			u.pickSettingsDir(kind, value)
		}
	})
}

// pickSettingsDir 在 UI 线程之外弹目录选择框,再把选中的目录写回表单。
// 与 pickSettingsFile 共用 pathPicking:同一时刻只允许一个选择框。
func (u *UI) pickSettingsDir(kind string, dst *string) {
	if u.pathPicking != "" {
		return
	}
	u.pathPicking = kind
	pick := u.pickDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		if u.ownWindowClosed() {
			return // 设置窗已关闭，迟到的选择结果不再改写脱离的视图
		}
		u.pathPicking = ""
		if err == nil && dir != "" {
			*dst = dir
		}
	}
	dispatch := u.dispatch
	if dispatch == nil {
		dir, err := pick()
		apply(dir, err)
		return
	}
	go func() {
		dir, err := pick()
		dispatch(func() { apply(dir, err) })
	}()
}

// pickSettingsFile opens the native file picker off the UI thread and writes
// the chosen path back into the form.
func (u *UI) pickSettingsFile(kind string, dst *string) {
	if u.pathPicking != "" {
		return
	}
	u.pathPicking = kind
	pick := u.pickFile
	if pick == nil {
		pick = pickAgentFile
	}
	apply := func(path string, err error) {
		if u.ownWindowClosed() {
			return
		}
		u.pathPicking = ""
		if err == nil && path != "" {
			*dst = path
		}
	}
	dispatch := u.dispatch
	if dispatch == nil {
		path, err := pick(kind)
		apply(path, err)
		return
	}
	go func() {
		path, err := pick(kind)
		dispatch(func() { apply(path, err) })
	}()
}

func pickAgentFile(kind string) (string, error) {
	var filters []mygo.FileFilter
	switch kind {
	case "runtime":
		if runtime.GOOS == "windows" {
			filters = []mygo.FileFilter{{Name: "可执行文件", Extensions: []string{"exe"}}}
		}
	case "preset":
		filters = []mygo.FileFilter{{Name: "Agent preset", Extensions: []string{"json"}}}
	default:
		if strings.HasPrefix(kind, "envpath-") && runtime.GOOS == "windows" {
			filters = []mygo.FileFilter{{Name: "可执行文件", Extensions: []string{"exe", "cmd", "bat", "com"}}}
		}
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Filters: filters})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// stretch 让控件占满表单的右侧栏：field.Input 和 field.Select 返回的是内部元素，
// 不是包住它的那一行。
func stretch(c *mui.Context, control func()) {
	mui.Column(c).AlignSelf(mui.Stretch).AlignItems(mui.Stretch).Children(control)
}

func choiceSwitch(c *mui.Context, on *bool, label string) {
	components.Switch(c, on, label, components.SwitchOptions{HideLabel: true})
}

func (u *UI) renameDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	ok := kit.Modal(c, &u.renameUp, feedback.ModalProps{
		Title: "重命名对话", Width: 440, OkText: "重命名",
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Text(c, "取一个在列表里好认的名字。").FontSize(13).TextColor(tk.TextSecondary)
			kit.Input(c, &u.renameDraft, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "对话名称",
			}).Label("对话名称")
		})
	})
	if !ok {
		return
	}
	title := strings.TrimSpace(u.renameDraft)
	s := u.App.Current()
	if title == "" || s == nil {
		return
	}
	u.App.Rename(s.ID, title)
	u.renameUp = false
	feedback.ShowToast(c, feedback.ToastProps{Title: "对话已重命名", Description: app.Clip(title, 48), Type: feedback.ToastSuccess})
}

func (u *UI) deleteDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	s := u.App.SessionByID(u.deleteID)
	if s == nil {
		s = u.App.Current()
	}
	if s == nil {
		u.confirmDel = false
		return
	}
	ok := kit.Modal(c, &u.confirmDel, feedback.ModalProps{
		Title: "删除对话", Width: 440, OkText: "删除", CancelText: "保留",
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				tonedIcon(c, tk, lucide.MessageSquare(), 26)
				mui.Text(c, s.Title).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
				hintTip(c, tk, "这条对话的消息会从这个窗口移除。撤销按钮会在提示里保留一会儿。")
			})
		})
	})
	if !ok {
		u.deleteID = 0
		return
	}
	at, deleted := u.App.DeleteSession(s.ID)
	u.confirmDel, u.deleteID = false, 0
	if !deleted {
		return
	}
	svc := c.Services()
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "对话已删除", Description: app.Clip(s.Title, 48), Type: feedback.ToastInfo,
		Action: "撤销",
		OnAction: func() {
			u.App.RestoreSession(s, at)
			svc.Invalidate()
		},
	})
}

// approvalDialog 显示 runtime 发来的升级审批请求：允许/拒绝都会把结果回给 runtime，
// 超时未答复时 runtime 自己按拒绝处理（fail-closed）。
func (u *UI) approvalDialog(c *mui.Context) {
	if len(u.App.Approvals) == 0 {
		u.approvalUp = false
		return
	}
	ap := u.App.Approvals[0]
	tk := theme.TokensOf(c)
	u.approvalUp = true
	ok := kit.Modal(c, &u.approvalUp, feedback.ModalProps{
		Title: "需要审批", Width: 480, OkText: "允许一次", CancelText: "拒绝",
	}, func() {
		botName := "机器人"
		if b := u.App.BotByID(ap.BotID); b != nil {
			botName = b.Name
		}
		mui.Column(c).Gap(spaceMD).Children(func() {
			mui.Text(c, ap.Reason).FontSize(14).TextColor(tk.Text)
			detail := botName + " · " + ap.Source
			if ap.Target != "" {
				detail += " · " + ap.Target
			}
			mui.Text(c, detail).FontSize(12).TextColor(tk.TextTertiary)
			if ap.Timeout > 0 {
				mui.Text(c, fmt.Sprintf("超时未答复会按拒绝处理（%s）。", ap.Timeout.Round(time.Second))).
					FontSize(12).TextColor(tk.TextTertiary)
			}
		})
	})
	decide := func(allow bool) {
		reason := "用户允许"
		if !allow {
			reason = "用户拒绝"
		}
		if err := u.App.DecideApproval(ap.ID, allow, reason); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "审批未送达", Description: err.Error(), Type: feedback.ToastError,
			})
		}
		u.approvalUp = false
		c.Invalidate()
	}
	if ok {
		decide(true)
		return
	}
	// 取消/关闭按钮会把开关置回 false；仍为 true 表示面板还开着。
	if !u.approvalUp {
		decide(false)
	}
}
