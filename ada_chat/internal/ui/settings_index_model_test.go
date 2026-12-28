package ui

// 语义索引模型开关已收敛到项目索引面板(index-panel),设置页不再有
// 重复入口:三方合并与独立窗立即生效都不许用设置草稿里的旧值覆盖
// 面板刚拨的开关;机器人设置页只剩数据目录/机器人根目录/无进展中断。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// TestMergeSettingsSemanticIndexModel 守住合并口径:SemanticIndexModel
// 归面板维护,无论草稿相对基线怎么变,合并结果恒取 current。
func TestMergeSettingsSemanticIndexModel(t *testing.T) {
	baseline := app.Prefs{}
	// 草稿里残留打开、current 关着:不许把开关打开。
	draft := app.Prefs{SemanticIndexModel: true}
	if got := mergeSettingsPrefs(baseline, draft, app.Prefs{}); got.SemanticIndexModel {
		t.Fatal("设置草稿不应打开语义索引模型(开关归索引面板)")
	}
	// 面板已打开、草稿是旧的关:保留 current,不被旧草稿关掉。
	current := app.Prefs{SemanticIndexModel: true}
	if got := mergeSettingsPrefs(baseline, app.Prefs{}, current); !got.SemanticIndexModel {
		t.Fatal("草稿旧值不应覆盖面板打开的语义索引模型")
	}
	// 基线开着、草稿关、current 开着:仍取 current。
	baseline.SemanticIndexModel = true
	if got := mergeSettingsPrefs(baseline, app.Prefs{}, current); !got.SemanticIndexModel {
		t.Fatal("合并结果应恒取 current 的语义索引模型开关")
	}
}

// TestSettingsRobotTabHasNoSemanticIndexModel 守住入口收敛:机器人
// 设置页不再出现语义索引模型开关与模型状态行,相邻设置项不受影响。
func TestSettingsRobotTabHasNoSemanticIndexModel(t *testing.T) {
	u, _, _ := settingsApp(t)
	u.settingsTab = settingsTabRobot
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	for _, want := range []string{"数据目录", "机器人根目录", "无进展中断"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("机器人设置页应保留 %q: %v", want, tt.Texts())
		}
	}
	for _, gone := range []string{"语义索引模型", "模型状态"} {
		if tt.HasText(gone) {
			t.Fatalf("机器人设置页不应再有重复入口 %q: %v", gone, tt.Texts())
		}
	}
}

// TestStandaloneFlushKeepsSemanticIndexModel 守住独立设置窗:立即生效
// 字段落盘时,表单里残留的旧 SemanticIndexModel 不覆盖面板的开关。
func TestStandaloneFlushKeepsSemanticIndexModel(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.SemanticIndexModel = true // 面板已打开
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	sv.settings.Values.SemanticIndexModel = false // 设置草稿里的旧值
	sv.settings.Values.EnterToSend = true         // 触发一次立即生效落盘
	tt := hostui.NewTester(sv.Root(), 1060, 900)
	tt.Frame()
	tt.Frame()
	if !a.Prefs.EnterToSend {
		t.Fatal("立即生效字段应照常落盘")
	}
	if !a.Prefs.SemanticIndexModel {
		t.Fatal("独立设置窗不应关掉面板打开的语义索引模型")
	}
}
