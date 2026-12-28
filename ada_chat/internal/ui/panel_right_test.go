package ui_test

// panel.right:插件在检查器能力页签里放一张自己的卡(批2:
// 旧能力栏停靠/抽屉壳已整删,槽留在能力页签)。
//
// 关键不变量是「没有机器人、也没有能力清单时,插件卡仍然要显示」——
// 能力页签有没有内容的判据是「有机器人,或者有 panel.right
// 插件卡」,否则插件声明了槽位却永远看不到。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

const panelPluginJSON = `{
  "id": "panel-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 2,
    "dir": ".",
    "entry": "PanelDemo",
    "components": ["PanelDemo"],
    "slots": [{ "slot": "panel.right", "component": "PanelDemo" }],
    "capabilities": []
  }
}`

const panelPluginTSX = `import { Column, Text } from "mygo/ui";
export default function PanelDemo() {
  return <Column style={{ gap: 8, padding: 16 }}><Text>插件侧栏卡片</Text></Column>;
}
`

// panelApp 造一个「有会话,但既没有任务计划、也定位不到机器人」的工作台,
// 并装载 panel-demo。
//
// 两个「没有」都是刻意的:这里没有 todo,会话的 BotID 也刻意指向不存在的机器人
// (botForSession 返回 nil),插件卡若不能自己撑起整栏就一条也画不出来。
func panelApp(t *testing.T) (*ui.UI, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Sessions[0].BotID = 999 // 没有这个机器人
	a.Sessions[0].Todo = nil

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(panelPluginJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PanelDemo.tsx"), []byte(panelPluginTSX), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 panel-demo: %v", err)
	}

	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	return u, tt
}

// TestPanelRightShowsWithoutTodoOrCaps 守住「插件卡自己就能撑起整栏」。
func TestPanelRightShowsWithoutTodoOrCaps(t *testing.T) {
	_, tt := panelApp(t)
	if err := tt.Click("检查器"); err != nil {
		t.Fatalf("点头部检查器失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("检查器页签 能力"); err != nil {
		t.Fatalf("点检查器能力页签失败: %v", err)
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
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	if tt.HasText("插件侧栏卡片") {
		t.Fatal("没有插件时不该出现插件卡")
	}
}

// headerActionPluginJSON/TSX 是 chat.header_action 槽的探针
// 插件(批2:槽从头部迁入检查器运行页签插件动作段)。
const headerActionPluginJSON = `{
  "id": "header-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 2,
    "dir": ".",
    "entry": "HeaderDemo",
    "components": ["HeaderDemo"],
    "slots": [{ "slot": "chat.header_action", "component": "HeaderDemo" }],
    "capabilities": []
  }
}`

const headerActionPluginTSX = `import { Column, Text } from "mygo/ui";
export default function HeaderDemo() {
  return <Column style={{ gap: 8, padding: 16 }}><Text>头部动作卡片</Text></Column>;
}
`

// TestHeaderActionSlotInInspectorRunTab 守住 chat.header_action
// 只在检查器运行页签插件动作段出现:头部不再摆放,检查器
// 关时不出现(槽常量与插件兼容不动,只改宿主摆放)。
func TestHeaderActionSlotInInspectorRunTab(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"),
		[]byte(headerActionPluginJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "HeaderDemo.tsx"),
		[]byte(headerActionPluginTSX), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 header-demo: %v", err)
	}
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	settleOverlay(tt)
	if tt.HasText("头部动作卡片") {
		t.Fatalf("检查器关时头部不应摆放 header_action 卡: %v", tt.Texts())
	}
	openInspectorRunTab(t, tt)
	waitText(t, tt, "插件动作")
	waitText(t, tt, "头部动作卡片")
	rect, ok := tt.Find("头部动作卡片")
	if !ok || rect.X < 820 {
		t.Fatalf("header_action 卡应在检查器停靠列内: rect=%+v ok=%v",
			rect, ok)
	}
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("头部动作卡片") {
		t.Fatalf("关检查器后 header_action 卡不应残留: %v", tt.Texts())
	}
}
