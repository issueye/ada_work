package ui

// 落点诊断区的数据面门禁:误放插件被诊断出、层内插件不误报、
// 缓存按机器人/目录失效。呈现是行内文本,整页用例在 plugin_list_test。

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestCachedMisplacedPlugins 复刻真机事故的桌面侧:工作区根
// plugins/ued-rule-check 必须出现在诊断里并给出 .ada/plugins 目标;
// 项目层里的 good-one 不出现。
func TestCachedMisplacedPlugins(t *testing.T) {
	ws := t.TempDir()
	writePluginManifest(t, filepath.Join(ws, "plugins"), "ued-rule-check",
		`{"id":"ued-rule-check","kind":"ts"}`)
	writePluginManifest(t, filepath.Join(ws, ".ada", "plugins"), "good-one",
		`{"id":"good-one","kind":"ts"}`)

	a := &app.App{}
	a.Prefs.HomeRoot = t.TempDir()
	bot := &app.Bot{ID: 1, Name: "测试机器人", Workspace: ws}
	u := &UI{App: a}

	got := u.cachedMisplacedPlugins(bot)
	var found *struct{ text string }
	for _, m := range got {
		if m.ID == "good-one" {
			t.Fatalf("项目层插件不该被诊断: %+v", got)
		}
		if m.ID == "ued-rule-check" {
			found = &struct{ text string }{text: m.Text()}
			if m.Suggest != filepath.Join(ws, ".ada", "plugins", "ued-rule-check") {
				t.Fatalf("建议目标不对: %s", m.Suggest)
			}
		}
	}
	if found == nil {
		t.Fatalf("误放插件没有被诊断出来: %+v", got)
	}
	if !strings.Contains(found.text, "重启") {
		t.Fatalf("诊断文案应明示移动后重启: %s", found.text)
	}

	// 缓存:同机器人同目录再取应是同一份(不重扫)。
	again := u.cachedMisplacedPlugins(bot)
	if len(again) != len(got) || &again[0] != &got[0] {
		t.Fatal("同口径应命中缓存")
	}
	// 打开列表页清缓存后重扫(新误放能被看见)。
	u.pluginMisplacedCache = nil
	u.pluginMisplacedCacheKey = ""
	writePluginManifest(t, filepath.Join(ws, "plugins"), "second-stray",
		`{"id":"second-stray","kind":"ts"}`)
	got = u.cachedMisplacedPlugins(bot)
	ids := map[string]bool{}
	for _, m := range got {
		ids[m.ID] = true
	}
	if !ids["second-stray"] {
		t.Fatalf("清缓存后应扫到新误放: %+v", got)
	}
}
