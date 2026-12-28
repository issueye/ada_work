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
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"github.com/Cyenoch/mygoicons/lucide"
	"ada_chat/internal/lobe/theme"
	components "ada_chat/internal/onevra"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
	"ada_chat/internal/ui/rkit"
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
	u.closeHostPages()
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

// renameDialog/deleteDialog/approvalDialog 是 dialogs 批真保留式
// 弹窗(批 E 第三轮):壳走 modalRetained(原生 ui.Dialog),正文
// 绑定壳快照槽位,确认/关闭回调宿主原有动作。

func (u *UI) renameDialog(c *mui.Context) {
	br := u.modalBridge("rename")
	u.modalRetained(c, "rename", &u.renameUp, modalSpec{
		Title: "重命名对话", Width: 440, OkText: "重命名",
	}, func() {
		draft := ui.NewSignal(u.renameDraft)
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
			ui.Text("取一个在列表里好认的名字。").Style(s.FontSize(13),
				rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			rkit.Input(br.Tk, draft, "对话名称", "对话名称", func() {
				u.renameDraft = draft.Peek()
			})
		})
	}, func() {
		title := strings.TrimSpace(u.renameDraft)
		sess := u.App.Current()
		if title == "" || sess == nil {
			return
		}
		u.App.Rename(sess.ID, title)
		u.renameUp = false
		feedback.ShowToast(c, feedback.ToastProps{Title: "对话已重命名", Description: app.Clip(title, 48), Type: feedback.ToastSuccess})
		c.Invalidate()
	}, func() {
		u.renameUp = false
		c.Invalidate()
	})
}

func (u *UI) deleteDialog(c *mui.Context) {
	sess := u.App.SessionByID(u.deleteID)
	if sess == nil {
		sess = u.App.Current()
	}
	if sess == nil {
		u.confirmDel = false
	}
	title := ""
	if sess != nil {
		title = sess.Title
	}
	br := u.modalBridge("delete-session")
	u.modalRetained(c, "delete-session", &u.confirmDel, modalSpec{
		Title: "删除对话", Width: 440, OkText: "删除", CancelText: "保留",
		Body: title,
	}, func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			tonedIconRetained(br.Tk, lucide.MessageSquare(), 26)
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Body
				}
				return ""
			}).Style(s.FontSize(14), s.FontWeight(s.Weight(500)),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.Text }))
			rkit.HintTip(br.Tk, "这条对话的消息会从这个窗口移除。撤销按钮会在提示里保留一会儿。")
		})
	}, func() {
		if sess == nil {
			u.confirmDel, u.deleteID = false, 0
			c.Invalidate()
			return
		}
		at, deleted := u.App.DeleteSession(sess.ID)
		u.confirmDel, u.deleteID = false, 0
		c.Invalidate()
		if !deleted {
			return
		}
		svc := c.Services()
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "对话已删除", Description: app.Clip(sess.Title, 48), Type: feedback.ToastInfo,
			Action: "撤销",
			OnAction: func() {
				u.App.RestoreSession(sess, at)
				svc.Invalidate()
			},
		})
	}, func() {
		u.confirmDel, u.deleteID = false, 0
		c.Invalidate()
	})
}

// approvalDialog 显示 runtime 发来的升级审批请求：允许/拒绝都会把结果回给 runtime，
// 超时未答复时 runtime 自己按拒绝处理（fail-closed）。队列还有
// 下一条时确认/拒绝后下一帧自动再打开,正文经快照更新。
func (u *UI) approvalDialog(c *mui.Context) {
	if len(u.App.Approvals) == 0 {
		u.approvalUp = false
		u.modalRetained(c, "approval", &u.approvalUp,
			modalSpec{Title: "需要审批", Width: 480}, nil, nil, nil)
		return
	}
	ap := u.App.Approvals[0]
	u.approvalUp = true
	botName := "机器人"
	if b := u.App.BotByID(ap.BotID); b != nil {
		botName = b.Name
	}
	detail := botName + " · " + ap.Source
	if ap.Target != "" {
		detail += " · " + ap.Target
	}
	hint := ""
	if ap.Timeout > 0 {
		hint = fmt.Sprintf("超时未答复会按拒绝处理（%s）。", ap.Timeout.Round(time.Second))
	}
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
	u.modalRetained(c, "approval", &u.approvalUp, modalSpec{
		Title: "需要审批", Width: 480, OkText: "允许一次", CancelText: "拒绝",
		Body: ap.Reason, Detail: detail, Hint: hint,
	}, func() {
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
			u.modalSnapText("approval", func(v *rkit.ModalSnapshot) string { return v.Body },
				14, func(t *theme.Tokens) s.Color { return t.Text })
			u.modalSnapText("approval", func(v *rkit.ModalSnapshot) string { return v.Detail },
				12, func(t *theme.Tokens) s.Color { return t.TextTertiary })
			u.modalSnapText("approval", func(v *rkit.ModalSnapshot) string { return v.Hint },
				12, func(t *theme.Tokens) s.Color { return t.TextTertiary })
		})
	}, func() { decide(true) }, func() { decide(false) })
}
