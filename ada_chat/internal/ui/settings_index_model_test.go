package ui

// 语义索引模型设置开关测试:三方合并只认草稿真改过的开关,
// 没改时不覆盖主窗期间的外部修改。

import (
	"testing"

	"ada_chat/internal/app"
)

func TestMergeSettingsSemanticIndexModel(t *testing.T) {
	baseline := app.Prefs{}
	// 草稿打开开关:合并结果打开。
	draft := app.Prefs{SemanticIndexModel: true}
	if got := mergeSettingsPrefs(baseline, draft, app.Prefs{}); !got.SemanticIndexModel {
		t.Fatal("草稿打开语义索引模型应合并进结果")
	}
	// 草稿没动、主窗期间已打开:保留 current,不被旧草稿关掉。
	current := app.Prefs{SemanticIndexModel: true}
	if got := mergeSettingsPrefs(baseline, app.Prefs{}, current); !got.SemanticIndexModel {
		t.Fatal("草稿未改开关时不应覆盖外部修改")
	}
	// 草稿关掉(基线开着):合并结果关闭。
	baseline.SemanticIndexModel = true
	if got := mergeSettingsPrefs(baseline, app.Prefs{}, current); got.SemanticIndexModel {
		t.Fatal("草稿关闭语义索引模型应合并进结果")
	}
}
