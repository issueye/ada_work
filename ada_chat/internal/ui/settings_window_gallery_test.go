package ui

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
)

// TestSettingsWindowAllCategoriesRender 渲染独立设置窗口全部分类的 1060×860
// 画面，保证皮肤/主题/输入/Agent/环境等页面都在专属窗口尺寸下可读；设置
// ADA_CHAT_SHOT_DIR 时落盘供人工核对。
func TestSettingsWindowAllCategoriesRender(t *testing.T) {
	_, a, _ := settingsApp(t)
	sv := NewSettingsWindow(a)
	tt := mui.NewTester(sv.Root, 1060, 860)
	for _, tc := range []struct {
		tab  int
		name string
		want string
	}{
		{settingsTabProfile, "profile", "显示名称"},
		{settingsTabAgent, "agent", "Agent 路径"},
		{settingsTabRobot, "robot", "数据目录"},
		{settingsTabEnv, "env", "命令路径"},
		{settingsTabInput, "appearance", "界面皮肤"},
		{settingsTabSkillAudit, "skill-audit", "技能自检"},
		{settingsTabTeamWatch, "team-watch", "leader 监听"},
		{settingsTabOther, "other", "设置向导"},
	} {
		sv.settingsTab = tc.tab
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Fatalf("独立设置窗口 %s 页缺少 %q: %v", tc.name, tc.want, tt.Texts())
		}
		shotSettings(t, tt, "settings-window-"+tc.name+".png")
	}
}
