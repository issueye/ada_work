package ui

// 插件等级判定/筛选/覆盖三态的纯逻辑门禁(页面呈现另有
// plugin_list_test.go 的整页用例)。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// writePluginManifest 在 dir/<name>/plugin.json 写一份最小清单。
func writePluginManifest(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestScanPluginLevelsConflict 守住扫描冲突裁决与后端一致:项目层
// 不能影子全局,机器人 > 编排 > 全局,项目独有插件正常标注。
func TestScanPluginLevelsConflict(t *testing.T) {
	base := t.TempDir()
	dirs := pluginLevelDirs{
		Global:    filepath.Join(base, "global"),
		Shared:    filepath.Join(base, "shared"),
		Workspace: filepath.Join(base, "ws"),
		Private:   filepath.Join(base, "private"),
	}
	// 同 id 四层都有:机器人胜。
	for _, d := range []string{dirs.Global, dirs.Shared, dirs.Workspace, dirs.Private} {
		writePluginManifest(t, d, "everywhere", `{"id":"everywhere"}`)
	}
	// 项目 + 全局:全局胜(低信任不能影子)。
	writePluginManifest(t, dirs.Workspace, "shadow", `{"id":"shadow"}`)
	writePluginManifest(t, dirs.Global, "shadow", `{"id":"shadow"}`)
	// 编排 + 全局:编排胜。
	writePluginManifest(t, dirs.Shared, "team", `{"id":"team"}`)
	writePluginManifest(t, dirs.Global, "team", `{"id":"team"}`)
	// 只有项目:项目。
	writePluginManifest(t, dirs.Workspace, "proj", `{"id":"proj"}`)
	// kind ui 不进 agent 装配,不标注。
	writePluginManifest(t, dirs.Private, "ui-only", `{"id":"ui-only","kind":"ui"}`)

	got := scanPluginLevels(dirs)
	want := map[string]pluginLevel{
		"everywhere": levelPrivate,
		"shadow":     levelGlobal,
		"team":       levelShared,
		"proj":       levelWorkspace,
	}
	for id, level := range want {
		if got[id] != level {
			t.Fatalf("%s 等级 = %v, want %v(全表 %v)", id, got[id], level, got)
		}
	}
	if _, ok := got["ui-only"]; ok {
		t.Fatal("kind ui 清单不应进等级扫描")
	}
}

// TestScanPluginManifestShapes 守住三种目录形态与坏清单整目录跳过。
func TestScanPluginManifestShapes(t *testing.T) {
	base := t.TempDir()
	// 单插件目录:root 自身有 plugin.json。
	single := filepath.Join(base, "single")
	writePluginManifest(t, base, "single", `{"id":"single-one"}`)
	if ids := scanPluginManifestIDs(single); len(ids) != 1 || ids[0] != "single-one" {
		t.Fatalf("单插件目录扫描 = %v", ids)
	}
	// 分类目录:子目录下再一层。
	cat := filepath.Join(base, "cat")
	writePluginManifest(t, filepath.Join(cat, "tool"), "a", `{"id":"cat-a"}`)
	writePluginManifest(t, filepath.Join(cat, "core"), "b", `{"id":"cat-b"}`)
	if ids := scanPluginManifestIDs(cat); len(ids) != 2 {
		t.Fatalf("分类目录扫描 = %v", ids)
	}
	// 坏清单整目录跳过:好插件也不标注(与后端整目录跳过一致)。
	bad := filepath.Join(base, "bad")
	writePluginManifest(t, bad, "good", `{"id":"good"}`)
	writePluginManifest(t, bad, "broken", `{not json`)
	if ids := scanPluginManifestIDs(bad); ids != nil {
		t.Fatalf("坏清单应整目录跳过,实际 %v", ids)
	}
	// 不存在的目录:空。
	if ids := scanPluginManifestIDs(filepath.Join(base, "nope")); ids != nil {
		t.Fatalf("不存在目录应为空,实际 %v", ids)
	}
}

// TestResolvePluginLevel 守住未命中扫描时的诚实标注:内置 UI 与
// caps 报告的按内置,其余未知;内置不被外部同 id 影子。
func TestResolvePluginLevel(t *testing.T) {
	scanned := map[string]pluginLevel{"ext": levelWorkspace, "todo-panel": levelPrivate, "index-helper": levelPrivate}
	cases := []struct {
		id     string
		source PluginSource
		want   pluginLevel
	}{
		{"ext", SourceBot, levelWorkspace},
		{"todo-panel", SourceDesktop | SourceBot, levelBuiltin},
		{"agent-loop", SourceBot, levelBuiltin},
		{"disk-ui", SourceDesktop, levelUnknown},
		{"ghost", SourceDesktop, levelUnknown},
		{"orphan-override", 0, levelUnknown},
		// index-helper 登记为全局级:扫描命中更高信任层时以扫描为准
		// (上面 scanned 里是机器人层),未命中时按全局标,不落内置兜底。
		{"index-helper", SourceBot, levelPrivate},
	}
	if got := resolvePluginLevel("index-helper", SourceBot, nil); got != levelGlobal {
		t.Fatalf("index-helper 未命中扫描应标全局,实际 %v", got)
	}
	if got := resolvePluginLevel("index-helper", 0, map[string]pluginLevel{"index-helper": levelGlobal}); got != levelGlobal {
		t.Fatalf("index-helper 全局目录命中应标全局,实际 %v", got)
	}
	// index-panel 是内置 UI 但登记为全局级:登记优先于内置标注,
	// 外部同 id 扫描命中也不影子它(内置 UI 的扫描结果不采信)。
	if got := resolvePluginLevel("index-panel", SourceDesktop, nil); got != levelGlobal {
		t.Fatalf("index-panel 应标全局,实际 %v", got)
	}
	if got := resolvePluginLevel("index-panel", SourceDesktop,
		map[string]pluginLevel{"index-panel": levelPrivate}); got != levelGlobal {
		t.Fatalf("index-panel 不应被外部同 id 影子,实际 %v", got)
	}
	for _, tc := range cases {
		if got := resolvePluginLevel(tc.id, tc.source, scanned); got != tc.want {
			t.Fatalf("resolve(%s) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

// TestFilterPluginRows 守住等级筛选与来源列共存(只按等级收窄)。
func TestFilterPluginRows(t *testing.T) {
	rows := []pluginRow{
		{ID: "a", Level: levelBuiltin, Source: SourceBot},
		{ID: "b", Level: levelGlobal, Source: SourceBot},
		{ID: "c", Level: levelPrivate, Source: SourceDesktop | SourceBot},
		{ID: "d", Level: levelUnknown, Source: SourceDesktop},
	}
	if got := filterPluginRows(rows, levelFilterAll); len(got) != 4 {
		t.Fatalf("全部筛选 = %d 行", len(got))
	}
	if got := filterPluginRows(rows, levelFilterPrivate); len(got) != 1 || got[0].ID != "c" {
		t.Fatalf("机器人筛选 = %v", got)
	}
	if got := filterPluginRows(rows, levelFilterWorkspace); len(got) != 0 {
		t.Fatalf("项目筛选应为空,实际 %v", got)
	}
}

// TestOverrideStateAndBadges 守住三态折算与徽标分层标注。
func TestOverrideStateAndBadges(t *testing.T) {
	cases := []struct {
		global   bool
		override app.PluginOverride
		eff      bool
		label    string
	}{
		{true, app.OverrideFollow, true, "跟随全局"},
		{false, app.OverrideFollow, false, "跟随全局"},
		{false, app.OverrideOn, true, "仅此机器人开"},
		{true, app.OverrideOff, false, "仅此机器人关"},
	}
	for _, tc := range cases {
		st := overrideState(tc.global, tc.override)
		if st.EffectiveEnabled != tc.eff || st.label() != tc.label {
			t.Fatalf("overrideState(%v,%v) = %+v label %q", tc.global, tc.override, st, st.label())
		}
	}
	// 全局停用 + 机器人显式开:两个徽标分开出现,不压成一个已停用。
	r := pluginRow{Enabled: false, Override: app.OverrideOn}
	if badges := pluginRowBadges(r, true); len(badges) != 2 {
		t.Fatalf("徽标 = %v, want 全局已停用+此机器人已开", badges)
	}
	if badges := pluginRowBadges(r, false); len(badges) != 1 || badges[0] != "全局已停用" {
		t.Fatalf("无机器人徽标 = %v", badges)
	}
	// 覆盖适用性:纯桌面不适用,外部等级/caps/已有覆盖适用。
	if overrideApplicable(pluginRow{Source: SourceDesktop, Level: levelUnknown}) {
		t.Fatal("纯桌面未知插件不应能设机器人覆盖")
	}
	if !overrideApplicable(pluginRow{Source: SourceDesktop, Level: levelGlobal}) {
		t.Fatal("外部等级插件应能设覆盖(全局停用未装载时靠它显式开)")
	}
	if !overrideApplicable(pluginRow{Override: app.OverrideOff}) {
		t.Fatal("已有覆盖的行必须能改回跟随")
	}
	// index-panel 虽标全局级,仍是纯桌面面板:每机器人覆盖恒不适用,
	// 哪怕来源/等级/已有覆盖看起来都像 agent 侧插件。
	if overrideApplicable(pluginRow{ID: "index-panel", Source: SourceDesktop | SourceBot,
		Level: levelGlobal, Override: app.OverrideOff}) {
		t.Fatal("index-panel 不应能设每机器人覆盖")
	}
	if overrideApplicable(pluginRow{ID: "todo-panel", Source: SourceDesktop, Level: levelBuiltin}) {
		t.Fatal("纯桌面内置 UI 不应能设每机器人覆盖")
	}
	// 混合型内置 UI 有 agent 后端,caps 报告过时覆盖照常适用。
	if !overrideApplicable(pluginRow{ID: "session-stats", Source: SourceDesktop | SourceBot, Level: levelBuiltin}) {
		t.Fatal("混合型内置 UI 应能设每机器人覆盖")
	}
}

// TestLevelDirsForBot 守住四层目录推导与 supervisor 注入同口径:
// 编排未共享不注入编排层,成员常驻不带编排层。
func TestLevelDirsForBot(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	restoreCfg := app.SetConfigPath(filepath.Join(t.TempDir(), "config.json"))
	t.Cleanup(restoreCfg)
	a := &app.App{}
	ws := t.TempDir()
	leader := &app.Bot{ID: 1, Workspace: ws, Orchestration: &app.Orchestration{SharePlugins: false}}
	a.Bots = []*app.Bot{leader, {ID: 2, Workspace: ws}}
	dirs := levelDirsForBot(a, leader)
	if dirs.Shared != "" {
		t.Fatalf("SharePlugins 关时不应注入编排层: %q", dirs.Shared)
	}
	if dirs.Workspace != filepath.Join(ws, ".ada", "plugins") {
		t.Fatalf("项目层 = %q", dirs.Workspace)
	}
	if dirs.Private != a.BotPluginsDir(1) || dirs.Global != app.GlobalPluginsDir() {
		t.Fatalf("机器人/全局层不对: %+v", dirs)
	}
	leader.Orchestration.SharePlugins = true
	if dirs := levelDirsForBot(a, leader); dirs.Shared != a.OrchPluginsDir(1) {
		t.Fatalf("共享开时编排层 = %q", dirs.Shared)
	}
	// 普通成员(无 LeaderID、无编排):不带编排层。
	if dirs := levelDirsForBot(a, a.Bots[1]); dirs.Shared != "" {
		t.Fatalf("成员常驻不应带编排层: %q", dirs.Shared)
	}
	// 任务克隆带 LeaderID:用 leader 的编排层。
	clone := &app.Bot{ID: 3, LeaderID: 1, Workspace: ws}
	if dirs := levelDirsForBot(a, clone); dirs.Shared != a.OrchPluginsDir(1) {
		t.Fatalf("任务克隆编排层 = %q", dirs.Shared)
	}
}
