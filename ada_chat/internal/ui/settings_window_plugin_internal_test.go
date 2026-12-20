package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/plugins"
)

const settingsDemoPluginJSON = `{
  "id": "settings-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 1,
    "dir": ".",
    "entry": "SettingsDemo",
    "components": ["SettingsDemo"],
    "slots": [
      { "slot": "settings.tab", "component": "SettingsDemo" }
    ],
    "capabilities": []
  }
}`

const settingsDemoAUI = `<meta>
{ "name": "SettingsDemo" }
</meta>
<template>
  <Column fill gap="8" padding="16">
    <Text a-bind:color="theme.fg">插件设置内容</Text>
  </Column>
</template>
<script lang="ts">
export default {
  name: 'SettingsDemo',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    return { theme }
  },
}
</script>
`

// TestStandaloneSettingsKeepsPluginHost 守住独立设置窗接入真实插件宿主：
// 贡献 settings.tab 的插件仍产生「插件设置」分类并能绘制自己的内容，不会
// 因入口从内嵌页改为独立窗而整类消失。根视图每帧的 Publish/SyncTheme
// 调用由实现与皮肤主题去重测试共同覆盖，插件皮肤键见 host_test.go。
func TestStandaloneSettingsKeepsPluginHost(t *testing.T) {
	_, a, _ := settingsApp(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(settingsDemoPluginJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SettingsDemo.aui"), []byte(settingsDemoAUI), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主失败: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 settings-demo 插件失败: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !h.Has(plugin.SlotSettingsTab) && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !h.Has(plugin.SlotSettingsTab) {
		t.Fatal("插件未贡献 settings.tab，测试前提失败")
	}
	sv := NewSettingsWindow(a)
	sv.SetPlugins(h)
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("插件设置") {
		t.Fatalf("独立设置窗缺少插件贡献的设置分类: %v", tt.Texts())
	}
	if err := tt.Click("插件设置"); err != nil {
		t.Fatalf("点击插件设置分类失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	deadline = time.Now().Add(4 * time.Second)
	for !tt.HasText("插件设置内容") && time.Now().Before(deadline) {
		tt.Advance(30 * time.Millisecond)
		tt.Frame()
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("插件设置内容") {
		t.Fatalf("独立设置窗未绘制插件 settings.tab 内容: %v", tt.Texts())
	}
}
