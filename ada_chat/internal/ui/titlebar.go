package ui

import (
	"strconv"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/theme"


	"ada_chat/internal/design"
)

func small(title string) action.ActionIconProps {
	return action.ActionIconProps{Size: theme.Small, Title: title}
}

// openSettings 打开常规设置:先把已保存的偏好放回表单,并关掉其它弹窗/菜单。
func (u *UI) openSettings() {
	u.settingsTab = 0
	u.settingsQuery = ""
	u.settingsEditing = ""
	u.settingsEditErr = ""
	u.resetSettingsDraftValues()
	u.captureSettingsBaseline()
	u.showKey = false
	u.userMenu = false
	// 主区一次只显示一页:从其它整页进入时先收掉它们，应用并退出后回到对话。
	u.closeHostPages()
	u.settingsPageOpen = true
}

// resetSettingsDraftValues 把已保存的偏好重新装进所有设置草稿（form 与
// form 外的辅助状态），不改变当前分类或搜索词，也不写盘。
func (u *UI) resetSettingsDraftValues() {
	// 旧偏好里可能还没有 accent；先归一化再作为表单基线，避免刚打开就被误判
	// 为「有未保存修改」。保存时使用同一个归一化结果。
	saved := u.App.Prefs
	saved.Accent = design.NormalizeAccent(saved.Accent)
	saved.Skin = design.NormalizeSkin(saved.Skin)
	u.settings.ResetTo(saved)
	u.idleDraft = ""
	if m := u.App.Prefs.TurnIdleMinutes; m > 0 {
		u.idleDraft = strconv.Itoa(m)
	}
	u.resetEnvPathDraft()
	u.skillAuditOnDraft = !u.App.Prefs.SkillAuditOff
	u.skillAuditPolishOnDraft = !u.App.Prefs.SkillAuditPolishOff
	u.skillAuditHoursDraft = "168"
	if h := u.App.Prefs.SkillAuditIntervalHours; h > 0 {
		u.skillAuditHoursDraft = strconv.Itoa(h)
	}
}
