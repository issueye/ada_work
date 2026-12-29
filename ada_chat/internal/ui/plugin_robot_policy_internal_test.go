package ui

// 批2 降级明示 UI 回归:三插件整体缺失时插件列表恒有行+横幅逐项
// 点名、footer 警告;只停用 face 时只标 face;全装载不误报。

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func robotPolicyUI(capsPlugins []string) *UI {
	a := &app.App{
		Bots: []*app.Bot{{
			ID: 1, Name: "小张", State: app.BotRunning,
			Caps: &app.Capabilities{Plugins: capsPlugins},
		}},
		Sessions: []*app.Session{{ID: 7, BotID: 1, Kind: app.SessionKindMain}},
		ActiveID: 7,
	}
	return &UI{App: a}
}

func robotPolicyRow(t *testing.T, rows []pluginRow, id string) pluginRow {
	t.Helper()
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("插件列表缺 %s 行(降级时行不能消失)", id)
	return pluginRow{}
}

// 三插件整体缺失(旧 preset/旧 plugins):三行都在、逐项标降级、
// 横幅与 footer 明示。
func TestPluginRowsRobotPolicyAllMissing(t *testing.T) {
	u := robotPolicyUI([]string{"agent-loop"})
	rows, bot, _ := u.pluginRows()
	for _, p := range app.RobotPolicyPlugins {
		r := robotPolicyRow(t, rows, p.ID)
		if !r.RobotPolicyMissing || !strings.Contains(r.RobotPolicyNote, p.Loss) {
			t.Fatalf("%s 应标降级并写失去什么:%+v", p.ID, r)
		}
		if badges := pluginRowBadges(r, true); !containsString(badges, "机器人模式降级") {
			t.Fatalf("%s 应带降级徽标:%v", p.ID, badges)
		}
		// 缺失且无覆盖:不给设机器人覆盖(防写不存在 id 进停用集)。
		if overrideApplicable(r) {
			t.Fatalf("%s 缺失时不应可设覆盖", p.ID)
		}
	}
	snap := u.pluginListSnapshotOf(rows, bot)
	for _, want := range []string{"机器人模式降级", "robot-dispatch", "robot-tool-face", "completion-audit", "tool-discipline", "turn-budget", "plan", "validation-guide", "tool-exposure"} {
		if !strings.Contains(snap.RobotPolicyNotice, want) {
			t.Fatalf("降级横幅缺 %q:%s", want, snap.RobotPolicyNotice)
		}
	}
	if warn := u.footerWarning(); !strings.Contains(warn, "机器人模式降级") {
		t.Fatalf("footer 应警告降级:%q", warn)
	}
	if issues := u.robotPolicyIssues(); len(issues) != 1 ||
		!strings.Contains(issues[0], "失去主轮工具面收窄") {
		t.Fatalf("版本弹窗明细应逐项点名:%v", issues)
	}
}

// 只停用 face:只标 face 降级,其余两行正常、覆盖入口照常。
func TestPluginRowsRobotPolicyOnlyFaceMissing(t *testing.T) {
	u := robotPolicyUI([]string{"agent-loop", app.RobotDispatchPluginID, app.CompletionAuditPluginID, app.ToolDisciplinePluginID, app.TurnBudgetPluginID, app.PlanPluginID, app.ValidationGuidePluginID, app.ToolExposurePluginID})
	rows, bot, _ := u.pluginRows()
	face := robotPolicyRow(t, rows, app.RobotToolFacePluginID)
	if !face.RobotPolicyMissing {
		t.Fatalf("face 应标降级:%+v", face)
	}
	for _, id := range []string{app.RobotDispatchPluginID, app.CompletionAuditPluginID} {
		r := robotPolicyRow(t, rows, id)
		if r.RobotPolicyMissing || r.RobotPolicyNote != "" {
			t.Fatalf("%s 在场不应标降级:%+v", id, r)
		}
		if !overrideApplicable(r) {
			t.Fatalf("%s 在场应可设覆盖", id)
		}
	}
	snap := u.pluginListSnapshotOf(rows, bot)
	if !strings.Contains(snap.RobotPolicyNotice, "robot-tool-face") ||
		strings.Contains(snap.RobotPolicyNotice, "robot-dispatch（") {
		t.Fatalf("横幅应只点名 face:%s", snap.RobotPolicyNotice)
	}
}

// 全装载:三行正常、无横幅、footer 不误报。
func TestPluginRowsRobotPolicyAllPresent(t *testing.T) {
	u := robotPolicyUI([]string{
		app.RobotDispatchPluginID, app.RobotToolFacePluginID, app.CompletionAuditPluginID, app.ToolDisciplinePluginID, app.TurnBudgetPluginID, app.PlanPluginID, app.ValidationGuidePluginID, app.ToolExposurePluginID,
	})
	rows, bot, _ := u.pluginRows()
	for _, p := range app.RobotPolicyPlugins {
		r := robotPolicyRow(t, rows, p.ID)
		if r.RobotPolicyMissing || r.RobotPolicyNote != "" {
			t.Fatalf("%s 全装载不应标降级:%+v", p.ID, r)
		}
	}
	if snap := u.pluginListSnapshotOf(rows, bot); snap.RobotPolicyNotice != "" {
		t.Fatalf("全装载不应有横幅:%s", snap.RobotPolicyNotice)
	}
	if warn := u.footerWarning(); strings.Contains(warn, "降级") {
		t.Fatalf("全装载 footer 不应警告降级:%q", warn)
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// TestPluginRowsDisabledBotPluginSource 回归(批3):全局停用的机器人
// 插件停用后重启不在 caps 里,行来源/等级不能误标桌面/未知,且可
// 单机器人重开;认不出的停用 id 来源保持未知不猜桌面。
func TestPluginRowsDisabledBotPluginSource(t *testing.T) {
	u := robotPolicyUI([]string{"agent-loop", app.RobotToolFacePluginID, app.CompletionAuditPluginID})
	u.App.Prefs.DisabledPlugins = []string{
		app.RobotDispatchPluginID, app.IndexHelperPluginID, "unknown-xyz",
	}
	rows, _, _ := u.pluginRows()
	dispatch := robotPolicyRow(t, rows, app.RobotDispatchPluginID)
	if dispatch.Source != SourceBot || dispatch.Level != levelBuiltin || dispatch.Enabled {
		t.Fatalf("停用的 dispatch 应标机器人/内置/全局关:%+v", dispatch)
	}
	if !overrideApplicable(dispatch) {
		t.Fatal("全局停用的 dispatch 应可单机器人重开")
	}
	index := robotPolicyRow(t, rows, app.IndexHelperPluginID)
	if index.Source != SourceBot || index.Level != levelGlobal || !overrideApplicable(index) {
		t.Fatalf("停用的 index-helper 应标机器人/全局且可覆盖:%+v", index)
	}
	unknown := robotPolicyRow(t, rows, "unknown-xyz")
	if unknown.Source != 0 || unknown.Level != levelUnknown {
		t.Fatalf("认不出的停用 id 来源/等级应保持未知:%+v", unknown)
	}
}
