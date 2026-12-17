package ui_test

// page.main / drawer.right 两个槽位的端到端验证:插件声明 → 宿主渲染 → 用户能返回。
//
// 只测宿主侧的渲染与逃生入口(返回栏 / ×),不测插件的业务:
// 任何插件占住整页时,用户都必须有一条明确的出路,否则等于把界面锁死。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// pagePluginJSON 声明整页与抽屉两个槽位,组件名与 .aui 一致。
const pagePluginJSON = `{
  "id": "page-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 1,
    "dir": ".",
    "entry": "PageDemo",
    "components": ["PageDemo"],
    "slots": [
      { "slot": "page.main", "component": "PageDemo" },
      { "slot": "drawer.right", "component": "PageDemo" }
    ],
    "capabilities": []
  }
}`

// pagePluginAUI 是最小的可用组件:一段能被 Find 到的文本。
const pagePluginAUI = `<meta>
{ "name": "PageDemo" }
</meta>
<template>
  <Column fill gap="8" padding="16">
    <Text a-bind:color="theme.fg">插件整页内容</Text>
  </Column>
</template>
<script lang="ts">
export default {
  name: 'PageDemo',
  setup(props, ctx) {
    const theme = ctx.theme() || {}
    return { theme }
  },
}
</script>
`

// pageApp 造一个装好 page-demo 插件的工作台。
func pageApp(t *testing.T) (*app.App, *ui.UI, *mui.Tester, *plugins.Host) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(pagePluginJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PageDemo.aui"), []byte(pagePluginAUI), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 page-demo: %v", err)
	}

	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, u, tt, h
}

// TestPageSlotTakesOverMainArea 守住「占住整页后主区换成插件的内容,并出现返回栏」。
func TestPageSlotTakesOverMainArea(t *testing.T) {
	_, _, tt, h := pageApp(t)

	// 没有占用时,主区是对话(有输入框),不是插件页。
	if !tt.HasText("本机运行") {
		t.Fatal("初始应显示对话区")
	}

	h.OpenPage("page-demo")
	waitText(t, tt, "插件整页内容")

	if tt.HasText("本机运行") {
		t.Fatal("占住整页后不该再画对话输入框")
	}
	if !tt.HasText("← 返回对话") {
		t.Fatal("整页必须有宿主画的返回入口,否则用户出不来")
	}
	shot(t, tt, "plugin-page-slot.png")
}

// TestPageSlotBackReturnsToChat 守住返回栏真的能收回整页。
func TestPageSlotBackReturnsToChat(t *testing.T) {
	_, _, tt, h := pageApp(t)
	h.OpenPage("page-demo")
	waitText(t, tt, "插件整页内容")

	if err := tt.Click("← 返回对话"); err != nil {
		t.Fatalf("点返回失败: %v", err)
	}
	waitText(t, tt, "本机运行")

	if got := h.PageOwner(); got != "" {
		t.Fatalf("返回后整页应空闲,得到 %q", got)
	}
	if tt.HasText("插件整页内容") {
		t.Fatal("返回后插件页内容不该还在")
	}
}

// TestDrawerSlotOpensAndCloses 守住抽屉:打开能看到内容,点 × 能关掉,且主对话没被抢走。
func TestDrawerSlotOpensAndCloses(t *testing.T) {
	_, _, tt, h := pageApp(t)

	h.OpenDrawer("page-demo")
	waitText(t, tt, "插件整页内容")

	// 抽屉不铺遮罩、不抢主区:对话输入框应该还在。
	if !tt.HasText("本机运行") {
		t.Fatal("抽屉打开时主对话的输入框应保留")
	}

	if err := tt.Click("×"); err != nil {
		t.Fatalf("点抽屉关闭失败: %v", err)
	}
	waitNoText(t, tt, "插件整页内容")

	if got := h.DrawerOwner(); got != "" {
		t.Fatalf("关闭后抽屉应空闲,得到 %q", got)
	}
}

// TestPageAndDrawerCoexist 守住两处槽位互不干扰:整页 + 抽屉可以同时开。
func TestPageAndDrawerCoexist(t *testing.T) {
	_, _, tt, h := pageApp(t)

	h.OpenPage("page-demo")
	h.OpenDrawer("page-demo")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if got := h.PageOwner(); got != "page-demo" {
		t.Fatalf("整页应仍是 page-demo,得到 %q", got)
	}
	if got := h.DrawerOwner(); got != "page-demo" {
		t.Fatalf("抽屉应仍是 page-demo,得到 %q", got)
	}
}
