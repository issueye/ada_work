package ui

import (
	"reflect"
	"slices"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// mergeSettingsPrefs 以「打开设置时的基线」为共同祖先合并三份偏好：
// 草稿相对基线真正改过的常规设置字段才覆盖 current；供应商列表与
// DisabledPlugins/BotTemplates/Onboarded 等由其它入口维护的字段始终取
// current。这样主窗切主题、停用插件或新增模板后，设置窗只改名称再保存也
// 不会用旧快照把这些已落盘的修改覆盖回去。
func mergeSettingsPrefs(baseline, draft, current app.Prefs) app.Prefs {
	out := current
	if draft.Name != baseline.Name {
		out.Name = draft.Name
	}
	if draft.EnterToSend != baseline.EnterToSend {
		out.EnterToSend = draft.EnterToSend
	}
	if draft.Theme != baseline.Theme {
		out.Theme = draft.Theme
	}
	if draft.Accent != baseline.Accent {
		out.Accent = draft.Accent
	}
	if draft.Skin != baseline.Skin {
		out.Skin = draft.Skin
	}
	if draft.RuntimePath != baseline.RuntimePath {
		out.RuntimePath = draft.RuntimePath
	}
	if draft.AgentPreset != baseline.AgentPreset {
		out.AgentPreset = draft.AgentPreset
	}
	if draft.BotRoot != baseline.BotRoot {
		out.BotRoot = draft.BotRoot
	}
	if draft.HomeRoot != baseline.HomeRoot {
		out.HomeRoot = draft.HomeRoot
	}
	if !reflect.DeepEqual(draft.EnvPaths, baseline.EnvPaths) {
		out.EnvPaths = slices.Clone(draft.EnvPaths)
	}
	if draft.TurnIdleMinutes != baseline.TurnIdleMinutes {
		out.TurnIdleMinutes = draft.TurnIdleMinutes
	}
	if draft.SkillAuditOff != baseline.SkillAuditOff {
		out.SkillAuditOff = draft.SkillAuditOff
	}
	if draft.SkillAuditIntervalHours != baseline.SkillAuditIntervalHours {
		out.SkillAuditIntervalHours = draft.SkillAuditIntervalHours
	}
	if draft.SkillAuditDryRun != baseline.SkillAuditDryRun {
		out.SkillAuditDryRun = draft.SkillAuditDryRun
	}
	if draft.SkillAuditPolishOff != baseline.SkillAuditPolishOff {
		out.SkillAuditPolishOff = draft.SkillAuditPolishOff
	}
	if draft.WatchOff != baseline.WatchOff {
		out.WatchOff = draft.WatchOff
	}
	if draft.WatchIdleMinutes != baseline.WatchIdleMinutes {
		out.WatchIdleMinutes = draft.WatchIdleMinutes
	}
	if draft.WatchLongMinutes != baseline.WatchLongMinutes {
		out.WatchLongMinutes = draft.WatchLongMinutes
	}
	if draft.WatchCooldownMinutes != baseline.WatchCooldownMinutes {
		out.WatchCooldownMinutes = draft.WatchCooldownMinutes
	}
	if draft.WatchMaxPerHour != baseline.WatchMaxPerHour {
		out.WatchMaxPerHour = draft.WatchMaxPerHour
	}
	if draft.SemanticIndexModel != baseline.SemanticIndexModel {
		out.SemanticIndexModel = draft.SemanticIndexModel
	}
	// out 从 current 出发，以下字段有意不由常规设置表单覆盖：
	// BotTemplates、DisabledPlugins、Onboarded、Providers、ActiveProvider、
	// ThinkingTags。单个 Provider/Endpoint/Model/APIKey 是其后由
	// SyncLegacy 从当前供应商列表派生的兼容字段，同样不取旧草稿。
	return out
}

// cloneSettingsPrefs 深拷贝偏好中的切片，供三方合并保存不可变基线。
func cloneSettingsPrefs(p app.Prefs) app.Prefs {
	out := p
	out.BotTemplates = slices.Clone(p.BotTemplates)
	out.DisabledPlugins = slices.Clone(p.DisabledPlugins)
	out.DisabledPluginSlots = append([]app.DisabledPluginSlot(nil), p.DisabledPluginSlots...)
	out.EnvPaths = slices.Clone(p.EnvPaths)
	out.Providers = cloneProviders(p.Providers)
	out.ThinkingTags = slices.Clone(p.ThinkingTags)
	return out
}

// syncExternalSettings 在独立设置窗每帧绘制前同步共享偏好的外部变更。
// 目前主窗可直接写 Theme、插件管理可写 DisabledPlugins 等；仅当外观字段
// 被其它窗口改动时才重建表单基线，保留用户已编辑的草稿，并使未编辑的
// Theme 跟随新的已保存值，不再出现「主窗深色、设置窗仍显示浅色」。
func (u *UI) syncExternalSettings() {
	if u == nil || !u.standaloneSettings || u.settings == nil {
		return
	}
	cur, base := u.App.Prefs, u.settingsPrefsBaseline
	// 旧配置可能把空 accent/skin 留给启动时归一；不要仅因展示归一值不同
	// 就误判成外部修改，否则会把表单基线改成未归一原值而产生假 dirty。
	normalized := cur
	normalized.Accent = design.NormalizeAccent(cur.Accent)
	normalized.Skin = design.NormalizeSkin(cur.Skin)
	if normalized.Theme == base.Theme && normalized.Accent == base.Accent && normalized.Skin == base.Skin {
		return
	}
	draft := u.settings.Values
	mergedDraft := mergeSettingsPrefs(base, draft, normalized)
	newBase := mergeSettingsPrefs(base, base, normalized)
	// ResetTo 同时更新 lobe form 的私有基线；随后放回保留用户改动的草稿。
	u.settings.ResetTo(newBase)
	u.settings.Values = mergedDraft
	u.settingsPrefsBaseline = cloneSettingsPrefs(newBase)
}
