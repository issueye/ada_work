package plugins

// ada_tsx 源码装载与 message.renderer 实例测试(批3):真 TSX
// 源码不打包直接装载;消息级槽位按 key+props 每消息一实例;
// legacy 语法仍路由 ada_t。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/mui"
)

func writeSourcePlugin(t *testing.T, id, slot, component, src string) string {
	t.Helper()
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
		"id": "` + id + `", "name": "Source demo", "version": "0.1.0", "kind": "ui",
		"caps": ["ui"],
		"ui": {"apiVersion": 2, "dir": "ui", "entry": "` + component + `",
			"components": ["` + component + `"],
			"slots": [{"slot": "` + slot + `", "component": "` + component + `", "title": "Src"}],
			"capabilities": ["host.bots.list"]}
	}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, component+".tsx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTSXSourceLoadAndDraw(t *testing.T) {
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Stop)
	h.Start()

	dir := writeSourcePlugin(t, "src-demo", "sidebar.item", "Card", `
		import { Column, Icon, Text } from "mygo/ui";
		import { host } from "mygo/go";
		import { createSignal } from "mygo/ui";
		export default function Card() {
			const [msg, setMsg] = createSignal("idle");
			host.dispatch("host.bots.list").then((b) => setMsg("bots:" + (b || []).length));
			return <Column><Icon name="terminal" size={14} /><Text>{msg}</Text></Column>;
		}`)
	m, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if route := routeTSX(dir, m); route != tsxRouteSource {
		t.Fatalf("真 TSX 源码应路由源码装载,实际 %v", route)
	}
	id, err := h.LoadDir(dir)
	if err != nil {
		t.Fatalf("源码装载失败: %v", err)
	}
	if id != "src-demo" || !h.Has("sidebar.item") {
		t.Fatalf("源码插件未装载: id=%q has=%v", id, h.Has("sidebar.item"))
	}
	page := ui.NewTester(func() { h.DrawRetained("sidebar.item") }, 400, 300)
	defer page.Close()
	waitForText(t, page, "bots:0")
	if err := h.Unload("src-demo"); err != nil {
		t.Fatal(err)
	}
}

func TestTSXMessageRendererProps(t *testing.T) {
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Stop)
	h.Start()

	dir := writeSourcePlugin(t, "msg-demo", "message.renderer", "Row", `
		import { Text } from "mygo/ui";
		export default function Row(props) {
			return <Text>{"msg:" + props.messageId + ":" + props.role}</Text>;
		}`)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 message.renderer 插件失败: %v", err)
	}
	// 普通槽位绘制不画消息级实例(只经 DrawMessage)。
	page := mui.NewTester(func(c *mui.Context) {
		h.DrawMessage(c, "message.renderer", "m1", map[string]any{"messageId": "m1", "role": "assistant"})
		h.DrawMessage(c, "message.renderer", "m2", map[string]any{"messageId": "m2", "role": "user"})
	}, 400, 300)
	defer page.Close()
	page.Frame()
	if !page.HasExactText("msg:m1:assistant") || !page.HasExactText("msg:m2:user") {
		t.Fatalf("消息级实例 props 未到达: %v", page.Texts())
	}
}

func TestLegacySourceRoutesToAdaT(t *testing.T) {
	dir := writeSourcePlugin(t, "legacy-demo", "sidebar.item", "Card", `
		import { reactive } from 'ada:surface'
		export default { name: 'Card', setup(props, ctx) { return {} } }
		export const template = (<Column a-if={true} />)`)
	m, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if route := routeTSX(dir, m); route != tsxRouteNone {
		t.Fatalf("legacy 语法应路由 ada_t,实际 %v", route)
	}
}
