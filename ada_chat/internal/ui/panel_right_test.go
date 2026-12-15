package ui_test

// panel.right:插件在对话区右侧的能力栏里放一张自己的卡。
//
// 关键不变量是「没有机器人、也没有能力清单时,插件卡仍然要显示」——
// 宿主画不画这一栏的判据是「有机器人,或者有 panel.right 插件卡」,
// 否则插件声明了槽位却永远看不到。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

const panelPluginJSON = `{
  "id": "panel-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 1,
    "dir": ".",
    "entry": "PanelDemo",
    "components": ["PanelDemo"],
    "slots": [{ "slot": "panel.right", "component": "PanelDemo" }],
    "capabilities": []
  }
}`

const panelPluginAUI = `<meta>
{ "name": "PanelDemo" }
</meta>
<template>
  <Column fill gap="4" padding="10">
    <Text a-bind:color="theme.fg">插件侧栏卡片</Text>
  </Column>
</template>
<script lang="ts">
export default {
  name: 'PanelDemo',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    return { theme }
  },
}
</script>
`

// panelApp 造一个「有会话,但既没有任务计划、也定位不到机器人」的工作台,
// 并装载 panel-demo。
//
// 两个「没有」都是刻意的:这里没有 todo,会话的 BotID 也刻意指向不存在的机器人
// (botForSession 返回 nil),插件卡若不能自己撑起整栏就一条也画不出来。
func panelApp(t *testing.T) (*ui.UI, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Sessions[0].BotID = 999 // 没有这个机器人
	a.Sessions[0].Todo = nil

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(panelPluginJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PanelDemo.aui"), []byte(panelPluginAUI), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 panel-demo: %v", err)
	}

	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return u, tt
}

// TestPanelRightShowsWithoutTodoOrCaps 守住「插件卡自己就能撑起整栏」。
func TestPanelRightShowsWithoutTodoOrCaps(t *testing.T) {
	_, tt := panelApp(t)
	if err := tt.Click("展开能力栏"); err != nil {
		t.Fatalf("展开能力栏失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "插件侧栏卡片")
}

// TestPanelRightHiddenWithoutPlugin 守住反向:没有插件占位时不该凭空多出一栏。
func TestPanelRightHiddenWithoutPlugin(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].BotID = 999
	a.Sessions[0].Todo = nil

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	if tt.HasText("插件侧栏卡片") {
		t.Fatal("没有插件时不该出现插件卡")
	}
}
