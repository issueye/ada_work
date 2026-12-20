package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// 独立设置窗口的单项编辑 ID（与 Onevra SettingsItem.ID 相同）。
const (
	editName            = "name"
	editRuntimePath     = "runtime-path"
	editAgentPreset     = "agent-preset"
	editHomeRoot        = "home-root"
	editBotRoot         = "bot-root"
	editIdleTimeout     = "idle-timeout"
	editEnvPaths        = "env-paths"
	editSkillAuditHours = "skill-audit-hours"
	editTeamWatchIdle   = "team-watch-idle"
	editTeamWatchLong   = "team-watch-long"
	editTeamWatchCool   = "team-watch-cooldown"
	editTeamWatchMax    = "team-watch-max"
)

// editableSetting 画出「修改前只读摘要 / 点击后在设置项内展开编辑器」的
// 通用外壳。独立窗口一次只允许一项处于显式编辑态：其它项的修改按钮禁用，
// 必须先保存或取消；取消不写盘，保存才提交这一项的字段。
func (u *UI) editableSetting(c *mui.Context, tk *theme.Tokens, id, title, summary string, controls func()) {
	if u.settingsEditing != id {
		mui.Row(c).FillWidth().MaxWidth(620).AlignItems(mui.Center).Gap(spaceLG).Children(func() {
			mui.Text(c, summary).FontSize(fontLabel).TextColor(tk.TextSecondary).
				Grow(1).Basis(0).MinWidth(0).SingleLine()
			b := kit.Button(c, "修改", action.ButtonProps{Size: theme.Small})
			b.Label("修改" + title)
			if u.settingsEditing != "" {
				b.Disabled(true).Cursor(mui.CursorNotAllowed)
			}
			if b.Clicked() && u.settingsEditing == "" {
				u.beginSettingsEdit(c, id)
			}
		})
		return
	}
	mui.Column(c).FillWidth().AlignSelf(mui.Start).Gap(spaceMD).Children(func() {
		controls()
		if u.settingsEditErr != "" {
			mui.Text(c, u.settingsEditErr).FontSize(fontCaption).LineHeight(1.5).
				TextColor(tk.Error).Wrap()
		}
		mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
			if kit.Button(c, "保存", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
				u.saveSettingsEdit(c, id)
			}
			if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
				u.cancelSettingsEdit(c, id)
			}
		})
	})
}

func (u *UI) beginSettingsEdit(c *mui.Context, id string) {
	if u.settingsEditing != "" {
		return
	}
	u.settingsEditing = id
	u.settingsEditErr = ""
	u.loadSettingsEditDraft(id)
	if c != nil {
		c.Invalidate()
	}
}

func (u *UI) cancelSettingsEdit(c *mui.Context, id string) {
	if u.settingsEditing != id {
		return
	}
	u.settingsEditing = ""
	u.settingsEditErr = ""
	u.resetStandaloneFormToSaved() // 丢弃未提交文本，恢复已保存值
	u.loadSettingsEditDraft(id)
	u.captureSettingsBaseline()
	if c != nil {
		c.Invalidate()
	}
}

// loadSettingsEditDraft 从已保存的共享偏好装入单项草稿（不改 App、不写盘）。
func (u *UI) loadSettingsEditDraft(id string) {
	cur := u.App.Prefs
	f := u.settings.Values
	switch id {
	case editName:
		f.Name = cur.Name
	case editRuntimePath:
		f.RuntimePath = cur.RuntimePath
	case editAgentPreset:
		f.AgentPreset = cur.AgentPreset
	case editHomeRoot:
		f.HomeRoot = cur.HomeRoot
	case editBotRoot:
		f.BotRoot = cur.BotRoot
	case editIdleTimeout:
		u.idleDraft = ""
		if cur.TurnIdleMinutes > 0 {
			u.idleDraft = strconv.Itoa(cur.TurnIdleMinutes)
		}
	case editEnvPaths:
		u.envPathRows = append([]app.EnvPath(nil), cur.EnvPaths...)
		u.envPathNotice, u.envPathErr = "", ""
	case editSkillAuditHours:
		u.skillAuditHoursDraft = "168"
		if cur.SkillAuditIntervalHours > 0 {
			u.skillAuditHoursDraft = strconv.Itoa(cur.SkillAuditIntervalHours)
		}
		f.SkillAuditIntervalHours = cur.SkillAuditIntervalHours
	case editTeamWatchIdle:
		u.teamWatchIdleDraft = optionalMinutesDraft(cur.TeamWatchIdleMinutes)
		f.TeamWatchIdleMinutes = cur.TeamWatchIdleMinutes
	case editTeamWatchLong:
		u.teamWatchLongDraft = optionalMinutesDraft(cur.TeamWatchLongMinutes)
		f.TeamWatchLongMinutes = cur.TeamWatchLongMinutes
	case editTeamWatchCool:
		u.teamWatchCooldownDraft = optionalMinutesDraft(cur.TeamWatchCooldownMinutes)
		f.TeamWatchCooldownMinutes = cur.TeamWatchCooldownMinutes
	case editTeamWatchMax:
		u.teamWatchMaxDraft = optionalMinutesDraft(cur.TeamWatchMaxPerHour)
		f.TeamWatchMaxPerHour = cur.TeamWatchMaxPerHour
	}
	u.settings.Values = f
}

// settingSummary 是只读态展示的当前已生效值；它与输入草稿完全无关。
func (u *UI) settingSummary(id string) string {
	p := u.App.Prefs
	plain := func(value, fallback string) string {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
		return fallback
	}
	minutes := func(value, def int) string {
		if value <= 0 {
			return fmt.Sprintf("跟随默认（%d 分钟）", def)
		}
		return fmt.Sprintf("%d 分钟", value)
	}
	switch id {
	case editName:
		return plain(p.Name, "未设置")
	case editRuntimePath:
		return plain(p.RuntimePath, "未指定（跟随环境变量或默认）")
	case editAgentPreset:
		return plain(p.AgentPreset, "未指定（跟随环境变量）")
	case editHomeRoot:
		if root := strings.TrimSpace(p.HomeRoot); root != "" {
			return root
		}
		return "跟随默认（" + u.App.HomeRoot() + "）"
	case editBotRoot:
		if root := strings.TrimSpace(p.BotRoot); root != "" {
			return root
		}
		return "跟随默认（" + u.App.BotRootDir() + "）"
	case editIdleTimeout:
		if p.TurnIdleMinutes <= 0 {
			return "跟随默认（10 分钟）"
		}
		return fmt.Sprintf("%d 分钟", p.TurnIdleMinutes)
	case editEnvPaths:
		if len(p.EnvPaths) == 0 {
			return "跟随默认（使用系统 PATH，尚未固定命令路径）"
		}
		var names []string
		for _, item := range p.EnvPaths {
			if cmd := strings.TrimSpace(item.Command); cmd != "" {
				names = append(names, cmd)
				if len(names) == 4 {
					break
				}
			}
		}
		summary := fmt.Sprintf("已配置 %d 项", len(p.EnvPaths))
		if len(names) > 0 {
			summary += "：" + strings.Join(names, "、")
			if len(p.EnvPaths) > len(names) {
				summary += " 等"
			}
		}
		return summary
	case editSkillAuditHours:
		if p.SkillAuditIntervalHours <= 0 {
			return "跟随默认（168 小时）"
		}
		return fmt.Sprintf("%d 小时", p.SkillAuditIntervalHours)
	case editTeamWatchIdle:
		return minutes(p.TeamWatchIdleMinutes, 3)
	case editTeamWatchLong:
		return minutes(p.TeamWatchLongMinutes, 20)
	case editTeamWatchCool:
		return minutes(p.TeamWatchCooldownMinutes, 10)
	case editTeamWatchMax:
		if p.TeamWatchMaxPerHour <= 0 {
			return "跟随默认（6 条）"
		}
		return fmt.Sprintf("%d 条", p.TeamWatchMaxPerHour)
	}
	return ""
}

func normalizeEditPath(raw, kind string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", "路径非法"
	}
	info, err := os.Stat(abs)
	if err != nil {
		if kind == "dir" {
			return "", "目录不存在"
		}
		return "", "文件不存在"
	}
	if kind == "dir" && !info.IsDir() {
		return "", "请选择目录"
	}
	if kind == "file" && info.IsDir() {
		return "", "请选择文件"
	}
	return abs, ""
}

func parseEditMinutes(raw string, lo, hi int, message string) (int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, ""
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		return 0, message
	}
	return n, ""
}

// validateSettingsEdit 只校验当前项；不会因其它设置项里的旧文本或历史配置
// 阻塞这一次明确保存。
func (u *UI) validateSettingsEdit(id string) (app.Prefs, string) {
	next := u.App.Prefs
	f := u.settings.Values
	switch id {
	case editName:
		next.Name = strings.TrimSpace(f.Name)
	case editRuntimePath:
		path, msg := normalizeEditPath(f.RuntimePath, "file")
		if msg != "" {
			return next, msg
		}
		next.RuntimePath = path
	case editAgentPreset:
		raw := strings.TrimSpace(f.AgentPreset)
		if raw == "" && strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME_ARGS")) == "" {
			return next, "RPC 需要 Agent preset 或 ADA_BOT_RUNTIME_ARGS"
		}
		path, msg := normalizeEditPath(raw, "file")
		if msg != "" {
			return next, msg
		}
		next.AgentPreset = path
	case editHomeRoot:
		path, msg := normalizeEditPath(f.HomeRoot, "dir")
		if msg != "" {
			return next, msg
		}
		next.HomeRoot = path
	case editBotRoot:
		path, msg := normalizeEditPath(f.BotRoot, "dir")
		if msg != "" {
			return next, msg
		}
		next.BotRoot = path
	case editIdleTimeout:
		n, msg := parseEditMinutes(u.idleDraft, 1, 60, "填 1–60 的整数，或留空用默认 10 分钟")
		if msg != "" {
			return next, msg
		}
		next.TurnIdleMinutes = n
	case editEnvPaths:
		rows, err := app.ValidateEnvPaths(u.envPathRows)
		if err != nil {
			return next, err.Error()
		}
		next.EnvPaths = rows
	case editSkillAuditHours:
		hours, msg := parseEditMinutes(u.skillAuditHoursDraft, 1, 8760, "填 1–8760 的整数，或留空用默认 168")
		if msg != "" {
			return next, msg
		}
		if hours == 0 {
			hours = 168
		}
		next.SkillAuditIntervalHours = hours
	case editTeamWatchIdle:
		n, msg := parseEditMinutes(u.teamWatchIdleDraft, 1, 1440, "无活动提醒填 1–1440 的整数，或留空用默认")
		if msg != "" {
			return next, msg
		}
		next.TeamWatchIdleMinutes = n
	case editTeamWatchLong:
		n, msg := parseEditMinutes(u.teamWatchLongDraft, 1, 1440, "长任务提醒填 1–1440 的整数，或留空用默认")
		if msg != "" {
			return next, msg
		}
		next.TeamWatchLongMinutes = n
	case editTeamWatchCool:
		n, msg := parseEditMinutes(u.teamWatchCooldownDraft, 1, 1440, "同一任务冷却填 1–1440 的整数，或留空用默认")
		if msg != "" {
			return next, msg
		}
		next.TeamWatchCooldownMinutes = n
	case editTeamWatchMax:
		n, msg := parseEditMinutes(u.teamWatchMaxDraft, 1, 1000, "每任务每小时提醒上限填 1–1000 的整数，或留空用默认")
		if msg != "" {
			return next, msg
		}
		next.TeamWatchMaxPerHour = n
	default:
		return next, "未知的设置项"
	}
	return next, ""
}

func (u *UI) saveSettingsEdit(c *mui.Context, id string) {
	if u.settingsEditing != id {
		return
	}
	next, msg := u.validateSettingsEdit(id)
	if msg != "" {
		u.settingsEditErr = msg
		c.Invalidate()
		return
	}
	if err := u.commitStandalonePrefs(c, next, true); err != nil {
		u.settingsEditErr = "保存失败：" + err.Error()
		c.Invalidate()
		return
	}
	u.settingsEditing = ""
	u.settingsEditErr = ""
	// 展示规范化后的已保存值（去空格/绝对路径/默认值），并让表单回到干净基线。
	u.resetStandaloneFormToSaved()
	u.loadSettingsEditDraft(id)
	u.captureSettingsBaseline()
	c.Invalidate()
}

func (u *UI) resetStandaloneFormToSaved() {
	saved := u.App.Prefs
	saved.Accent = design.NormalizeAccent(saved.Accent)
	saved.Skin = design.NormalizeSkin(saved.Skin)
	u.settings.ResetTo(saved)
	u.syncImmediateDrafts(saved)
}

// commitStandalonePrefs 是独立窗口唯一的写盘入口：候选值来自当前 App.Prefs，
// 只替换本次明确改变的一个/一组立即生效字段。失败恢复内存旧值，成功刷新
// 后台循环、通知主窗并重绘自己的设置窗口。
func (u *UI) commitStandalonePrefs(c *mui.Context, next app.Prefs, explicit bool) error {
	old := u.App.Prefs
	u.App.Prefs = next
	if err := u.App.SavePrefs(); err != nil {
		u.App.Prefs = old
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "保存设置失败", Description: "写入配置文件失败: " + err.Error(), Type: feedback.ToastError,
		})
		return err
	}
	u.settingsPrefsBaseline = cloneSettingsPrefs(next)
	if old.SkillAuditOff != next.SkillAuditOff ||
		old.SkillAuditIntervalHours != next.SkillAuditIntervalHours ||
		old.SkillAuditDryRun != next.SkillAuditDryRun ||
		old.SkillAuditPolishOff != next.SkillAuditPolishOff {
		u.App.ReloadSkillAuditLoop(u.App.SkillAuditConfig())
	}
	if old.TeamWatchOff != next.TeamWatchOff ||
		old.TeamWatchIdleMinutes != next.TeamWatchIdleMinutes ||
		old.TeamWatchLongMinutes != next.TeamWatchLongMinutes ||
		old.TeamWatchCooldownMinutes != next.TeamWatchCooldownMinutes ||
		old.TeamWatchMaxPerHour != next.TeamWatchMaxPerHour {
		u.App.ReloadTeamWatchLoop(u.App.TeamWatchConfig())
	}
	if !explicit && u.settingsLiveApplied != nil {
		u.settingsLiveApplied()
	}
	if explicit && u.settingsApplied != nil {
		u.settingsApplied()
	}
	u.invalidateOwnWindow()
	return nil
}

// syncImmediateDrafts 只回写立即生效字段，不碰正在编辑的单项文本草稿。
func (u *UI) syncImmediateDrafts(p app.Prefs) {
	f := u.settings.Values
	f.Theme = p.Theme
	f.Accent = design.NormalizeAccent(p.Accent)
	f.Skin = design.NormalizeSkin(p.Skin)
	f.EnterToSend = p.EnterToSend
	f.SkillAuditOff = p.SkillAuditOff
	f.SkillAuditDryRun = p.SkillAuditDryRun
	f.SkillAuditPolishOff = p.SkillAuditPolishOff
	f.TeamWatchOff = p.TeamWatchOff
	u.settings.Values = f
	u.skillAuditOnDraft = !p.SkillAuditOff
	u.skillAuditPolishOnDraft = !p.SkillAuditPolishOff
	u.teamWatchOnDraft = !p.TeamWatchOff
}

// flushImmediateSettings 在独立设置帧绘制后提交真正改变的立即生效字段：
// 深浅色/主色/皮肤/Enter 发送/自检与监听的开关。显式编辑中的文本字段不在
// 这里读取，因此未点「保存」的输入绝不会落盘。
func (u *UI) flushImmediateSettings(c *mui.Context) {
	if !u.standaloneSettings || u.settings == nil {
		return
	}
	cur := u.App.Prefs
	next := cur
	f := u.settings.Values
	next.Theme = f.Theme
	if draft := design.NormalizeAccent(f.Accent); draft != design.NormalizeAccent(cur.Accent) {
		next.Accent = draft
	}
	if draft := design.NormalizeSkin(f.Skin); draft != design.NormalizeSkin(cur.Skin) {
		next.Skin = draft
	}
	next.EnterToSend = f.EnterToSend
	next.SkillAuditOff = !u.skillAuditOnDraft
	next.SkillAuditDryRun = f.SkillAuditDryRun
	next.SkillAuditPolishOff = !u.skillAuditPolishOnDraft
	next.TeamWatchOff = !u.teamWatchOnDraft
	if reflect.DeepEqual(next, cur) {
		// 原始偏好可能是旧版的空 skin/未知 accent；草稿展示归一值，
		// 但仅打开窗口不写盘。
		u.syncImmediateDrafts(cur)
		return
	}
	if err := u.commitStandalonePrefs(c, next, false); err != nil {
		u.syncImmediateDrafts(cur) // 写盘失败回滚控件显示，保留用户可见真相
		c.Invalidate()
		return
	}
	u.syncImmediateDrafts(next)
	// 没有显式草稿时把表单基线推进到已保存值；正在编辑单项时只同步立即
	// 生效字段，绝不能 ResetTo 冲掉另一个设置项里尚未保存的输入。
	if u.settingsEditing == "" {
		u.settings.ResetTo(next)
		u.syncImmediateDrafts(next)
		u.captureSettingsBaseline()
	}
}

// settingsEditInput 是独立窗单项编辑器的紧凑数值输入。
func settingsEditInput(c *mui.Context, value *string, label, placeholder string, width float32) mui.Element {
	return kit.Input(c, value, field.InputProps{
		Variant: field.InputOutlined, Placeholder: placeholder,
	}).Label(label).Width(width)
}
