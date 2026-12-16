package ui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// —— 设置弹窗 ——
//
// Agent、供应商、常规各自是一个独立弹窗:入口在左下角用户的 Popover 与标题栏齿轮。
// 三者共用同一份表单(u.settings);保存时按 scope 只校验本弹窗负责的字段,
// 避免「供应商填错挡住了 Agent 的保存」。

func (u *UI) agentDialog(c *mui.Context) {
	ok := feedback.Modal(c, &u.agentUp, feedback.ModalProps{
		Title: "Agent", Width: 560, OkText: "保存", CancelText: "取消",
	}, func() { u.agentPane(c) })
	if ok {
		u.savePrefs(c, "agent")
	}
}

func (u *UI) providerDialog(c *mui.Context) {
	ok := feedback.Modal(c, &u.providerUp, feedback.ModalProps{
		Title: "供应商", Width: 880, OkText: "保存", CancelText: "取消",
	}, func() {
		u.providerManager(c)
		u.confirmProviderDelete(c)
		u.confirmModelDelete(c)
	})
	if ok {
		u.saveProviders(c)
	}
}

func (u *UI) settingsDialog(c *mui.Context) {
	ok := feedback.Modal(c, &u.settingsUp, feedback.ModalProps{
		Title: "设置", Width: 920, OkText: "保存", CancelText: "取消",
	}, func() {
		u.generalPane(c)
	})
	if ok {
		u.savePrefs(c, "general")
	}
}

// openAgentSettings / openProviderSettings 把表单重置成已保存的偏好,再打开对应弹窗。
// 三个入口互斥:同一帧里只允许一个 Modal,否则会叠出两层遮罩。
func (u *UI) openAgentSettings() {
	u.settings.ResetTo(u.App.Prefs)
	u.showKey = false
	u.userMenu = false
	u.settingsUp, u.providerUp = false, false
	u.agentUp = true
}

func (u *UI) openProviderSettings() {
	u.settings.ResetTo(u.App.Prefs)
	u.App.Prefs.EnsureProviders()
	u.showKey = false
	u.userMenu = false
	u.settingsUp, u.agentUp = false, false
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
	u.providerErr = ""
	u.modelEditor = false
	u.modelErr = ""
	u.providerUp = true
}

// savePrefs 按 scope 只校验这个弹窗负责的字段,然后写回偏好并落盘。
func (u *UI) savePrefs(c *mui.Context, scope string) {
	v := u.settings.Values
	v.Name = strings.TrimSpace(v.Name)
	v.RuntimePath = strings.TrimSpace(v.RuntimePath)
	v.AgentPreset = strings.TrimSpace(v.AgentPreset)
	v.BotRoot = strings.TrimSpace(v.BotRoot)
	v.HomeRoot = strings.TrimSpace(v.HomeRoot)
	v.Provider = strings.ToLower(strings.TrimSpace(v.Provider))
	v.Endpoint = strings.TrimSpace(v.Endpoint)
	v.Model = strings.TrimSpace(v.Model)
	v.APIKey = strings.TrimSpace(v.APIKey)
	if scope == "agent" && !u.checkAgent(c, &v) {
		return
	}
	if scope == "general" {
		idle, ok := u.checkGeneral(c, &v)
		if !ok {
			return
		}
		v.TurnIdleMinutes = idle
	}
	if scope == "provider" && !u.checkProvider(c, &v) {
		return
	}
	// 设置表单是启动时的快照:供应商/标签可能已在别处改过,以 App 上的为准。
	v.Providers = u.App.Prefs.Providers
	v.ActiveProvider = u.App.Prefs.ActiveProvider
	v.ThinkingTags = u.App.Prefs.ThinkingTags
	v.SyncLegacy()
	u.App.Prefs = v
	u.settings.ResetTo(v)
	u.settingsUp, u.agentUp, u.providerUp = false, false, false
	if err := u.App.SavePrefs(); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "设置已保存", Description: "但写入配置文件失败: " + err.Error(), Type: feedback.ToastError,
		})
		return
	}
	if scope == "general" {
		// 周期/开关保存后立刻重启循环,不必等下次启动;关闭时这里只停旧循环。
		u.App.ReloadSkillAuditLoop(u.App.SkillAuditConfig())
		// leader 监听同样立即重载:新阈值、冷却和配额从下一帧起生效。
		u.App.ReloadTeamWatchLoop(u.App.TeamWatchConfig())
	}
	feedback.ShowToast(c, feedback.ToastProps{Title: "设置已保存", Type: feedback.ToastSuccess})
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
	maxWatch, ok := watchValue(u.teamWatchMaxDraft, "teamwatchmax", "每小时提醒上限", 1, 1000)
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

func (u *UI) checkProvider(c *mui.Context, v *app.Prefs) bool {
	switch v.Provider {
	case "", "openai", "replay":
	default:
		u.fieldError(c, "provider", "未知的供应商")
		return false
	}
	if v.Provider == "openai" && v.Endpoint != "" {
		parsed, err := url.Parse(v.Endpoint)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			u.fieldError(c, "endpoint", "必须是 http(s) 地址")
			return false
		}
	}
	return true
}

// fieldError 把错误挂到表单字段上并重画这一帧:弹窗保持打开,错误显示在字段下。
func (u *UI) fieldError(c *mui.Context, name, msg string) {
	u.settings.SetError(name, msg)
	// 字段可能不在当前这一页:把左栏切到它所在的大项,否则用户看不到错误。
	switch name {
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

func (u *UI) agentPane(c *mui.Context) {
	f := u.settings
	form.View(c, f, form.Props[app.Prefs]{
		Variant: form.Borderless, Layout: form.Vertical, Gap: 8,
	}, func() {
		form.Group(c, f, form.GroupProps{
			Title: "RPC Agent",
			Desc:  "留空时回落到环境变量 ADA_BOT_RUNTIME / ADA_GO_AGENT_PRESET",
			Fixed: true,
		}, func() {
			form.Field(c, f, form.FieldProps{
				Name: "runtime", Label: "Agent 路径",
				Desc:  "ada 可执行文件（或其他 RPC agent）；按 rpc --preset 启动",
				Value: f.Values.RuntimePath,
			}, func() {
				u.settingsPath(c, &f.Values.RuntimePath, "runtime", "Agent 路径", "选择 ada.exe")
			})
			form.Field(c, f, form.FieldProps{
				Name: "preset", Label: "Agent preset",
				Desc:  "RPC 会话装配用的 preset；传给 ada rpc --preset",
				Value: f.Values.AgentPreset,
			}, func() {
				u.settingsPath(c, &f.Values.AgentPreset, "preset", "Agent preset", "选择 rpc preset")
			})
		})
	})
}

// apiKeyInput 默认遮住密钥，并提供临时显示按钮。
func (u *UI) apiKeyInput(c *mui.Context, value *string) {
	mui.Row(c).Gap(4).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			input := field.Input(c, value, field.InputProps{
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
		if action.ActionIcon(c, icon, small(title)).Clicked() {
			u.showKey = !u.showKey
		}
	})
}

// settingsPath 是设置页的一行路径：输入框 + 系统文件选择器。
func (u *UI) settingsPath(c *mui.Context, value *string, kind, label, placeholder string) {
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			field.Input(c, value, field.InputProps{
				Variant: field.InputOutlined, Placeholder: placeholder,
			}).Label(label)
		})
		text := "选择文件"
		if u.pathPicking == kind {
			text = "选择中…"
		}
		if action.Button(c, text, action.ButtonProps{Size: theme.Small}).Clicked() && u.pathPicking == "" {
			u.pickSettingsFile(kind, value)
		}
	})
}

// settingsDirPath 是设置页的一行目录:输入框 + 系统目录选择器。
// 选择器与机器人对话框的「选择目录」是同一个(Dialog.Open 的 Directory 模式)。
func (u *UI) settingsDirPath(c *mui.Context, value *string, kind, label, placeholder string) {
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			field.Input(c, value, field.InputProps{
				Variant: field.InputOutlined, Placeholder: placeholder,
			}).Label(label)
		})
		text := "选择" + label
		if u.pathPicking == kind {
			text = "选择中…"
		}
		if action.Button(c, text, action.ButtonProps{Size: theme.Small}).Clicked() && u.pathPicking == "" {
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
	choice.Switch(c, on, choice.SwitchProps{}).Label(label)
}

func (u *UI) renameDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	ok := feedback.Modal(c, &u.renameUp, feedback.ModalProps{
		Title: "重命名对话", Width: 440, OkText: "重命名",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Text(c, "取一个在列表里好认的名字。").FontSize(13).TextColor(tk.TextSecondary)
			field.Input(c, &u.renameDraft, field.InputProps{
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
	ok := feedback.Modal(c, &u.confirmDel, feedback.ModalProps{
		Title: "删除对话", Width: 440, OkText: "删除", CancelText: "保留",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				display.Avatar(c, s.Title, display.AvatarProps{Size: 26})
				mui.Text(c, s.Title).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
			})
			mui.Text(c, "这条对话的消息会从这个窗口移除。撤销按钮会在提示里保留一会儿。").
				FontSize(13).TextColor(tk.TextTertiary)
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
	ok := feedback.Modal(c, &u.approvalUp, feedback.ModalProps{
		Title: "需要审批", Width: 480, OkText: "允许一次", CancelText: "拒绝",
	}, func() {
		botName := "机器人"
		if b := u.App.BotByID(ap.BotID); b != nil {
			botName = b.Name
		}
		mui.Column(c).Gap(6).Children(func() {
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
