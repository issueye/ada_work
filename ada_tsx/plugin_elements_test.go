package tsx

// Batch 3 plugin author surface: reactive/watch/onMount, the element
// vocabulary migrated from ada_t (Icon/Image/Markdown/AlertDialog/
// Popover/Modal/Split), ViewFuncProps per-instance mounting, and
// multi-entry bundles (component tables).

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 1x1 transparent PNG.
const testPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAC0lEQVR4nGNgAAIAAAUAAXpeqz8AAAAASUVORK5CYII="

func TestReactiveWatchOnMount(t *testing.T) {
	src := `
import { Column, Text, Button, Show, For, reactive, computed, watch, onMount } from "mygo/ui"
export default function App() {
  const state = reactive({ title: "a", open: false, items: [{id:1,name:"x"}], nested: { n: 1 }, mounted: "" })
  const label = computed(() => state.title + ":" + state.nested.n)
  watch(() => state.open, (open) => { if (open) state.title = "watched" })
  onMount(() => { state.mounted = "mounted" })
  return (
    <Column style={{ gap: 4 }}>
      <Text>{label()}</Text>
      <Text>{state.mounted}</Text>
      <Show when={state.open}><Text>OPEN</Text></Show>
      <For each={state.items} key={it => it.id}>{(it) => <Text>{it.name}</Text>}</For>
      <Button onClick={() => {
        state.open = true
        state.nested.n = 2
        state.items = [...state.items, {id:2,name:"y"}]
      }}>go</Button>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 300, 220)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("a:1") || !tt.HasText("mounted") || !tt.HasText("x") {
		t.Fatalf("initial texts %q", tt.Texts())
	}
	if err := tt.Click("go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("watched:2") || !tt.HasText("OPEN") || !tt.HasText("y") {
		t.Fatalf("after texts %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestPluginElementsIconImageMarkdown(t *testing.T) {
	svg := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/></svg>`))
	src := `
import { Column, Text, Icon, Image, Markdown, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ name: "dot", src: "` + testPNG + `" })
  return (
    <Column style={{ gap: 4 }}>
      <Icon name={state.name} style={{ fontSize: 16, color: "#ff0000" }} />
      <Icon name="missing-icon" style={{ fontSize: 16 }} />
      <Image src={state.src} fit="contain" style={{ width: 20, height: 20 }} />
      <Image src="https://example.invalid/x.png" style={{ width: 20, height: 20 }} />
      <Markdown text={"# Title\n\nbody text"} style={{ fontSize: 13 }} />
      <Text>done</Text>
    </Column>
  )
}
`
	app := New(Options{Source: src, IconResolver: func(name string) *ui.SVG {
		if name == "dot" {
			return svg
		}
		return nil
	}})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 320, 320)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("done") || !tt.HasText("Title") {
		t.Fatalf("texts %q", tt.Texts())
	}
}

func TestPluginElementsAlertPopoverModalSplit(t *testing.T) {
	src := `
import { Column, Row, Text, Button, AlertDialog, Popover, Modal, Split, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ confirm: false, menu: false, modal: false, result: "", size: 120 })
  return (
    <Column style={{ gap: 4, width: "fill", height: "fill" }}>
      <Text>{state.result}</Text>
      <Button onClick={() => { state.confirm = true }}>ask</Button>
      <AlertDialog open={state.confirm} title="Sure?" message="really" buttons="Cancel,OK"
        onAction={(a) => { state.confirm = false; state.result = "action:" + a.index + ":" + a.label }} />
      <Popover open={state.menu} placement="bottom" onChange={(open) => { state.menu = open }}>
        <Button>menu-anchor</Button>
        <Column><Button onClick={() => { state.menu = false; state.result = "picked" }}>pick</Button></Column>
      </Popover>
      <Button onClick={() => { state.modal = true }}>open-modal</Button>
      <Modal open={state.modal} style={{ width: 300, padding: 12 }} onChange={(open) => { state.modal = open }}>
        <Column><Text>modal-body</Text>
        <Button onClick={() => { state.modal = false; state.result = "closed" }}>close-modal</Button></Column>
      </Modal>
      <Split size={120} style={{ grow: 1 }}>
        <Column><Text>left-pane</Text></Column>
        <Column><Text>right-pane</Text></Column>
      </Split>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 480, 420)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("left-pane") || !tt.HasText("right-pane") {
		t.Fatalf("split texts %q", tt.Texts())
	}
	if err := tt.Click("ask"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Sure?") {
		t.Fatalf("alert not shown %q", tt.Texts())
	}
	if err := tt.Click("OK"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("action:1:OK") {
		t.Fatalf("alert action texts %q", tt.Texts())
	}
	if err := tt.Click("menu-anchor"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("pick"); err != nil {
		t.Fatalf("popover pick: %v texts %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("picked") {
		t.Fatalf("popover result %q", tt.Texts())
	}
	if err := tt.Click("open-modal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("modal-body") {
		t.Fatalf("modal not shown %q", tt.Texts())
	}
	if err := tt.Click("close-modal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("closed") {
		t.Fatalf("modal close %q", tt.Texts())
	}
}

func TestViewFuncPropsPerInstance(t *testing.T) {
	bundle, err := BuildBundle(BuildOptions{
		Entry:   "Row.tsx",
		Entries: []string{"Other.tsx"},
		Modules: map[string]string{
			"Row.tsx": `
import { Text } from "mygo/ui"
export default function Row(props) {
  return <Text>{props.review ? props.review.reason : "none"}</Text>
}
`,
			"Other.tsx": `
import { Text } from "mygo/ui"
export default function Other() { return <Text>other-comp</Text> }
`,
		},
	})
	if err != nil {
		t.Fatalf("BuildBundle: %v", err)
	}
	app := New(Options{Bytecode: bundle})
	defer app.Close()
	tt := ui.NewTester(func() {
		app.ViewFuncProps("Row.tsx", map[string]any{"review": map[string]any{"reason": "first"}})()
		app.ViewFunc("Other.tsx")()
	}, 320, 200)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("first") || !tt.HasText("other-comp") {
		t.Fatalf("props/multi-entry texts %q", tt.Texts())
	}
}

func TestDecodeInlineImageRefusals(t *testing.T) {
	for _, src := range []string{
		"https://example.invalid/x.png",
		"/tmp/x.png",
		"data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<b>x</b>")),
		"data:image/png;base64,!!!",
	} {
		if _, err := decodeInlineImage(src); err == nil {
			t.Errorf("decodeInlineImage(%q) should refuse", src)
		}
	}
	if _, err := decodeInlineImage(testPNG); err != nil {
		t.Errorf("valid png refused: %v", err)
	}
	if !strings.Contains(testPNG, "data:image/png") {
		t.Fatal("fixture")
	}
}

// 伪状态内层 getter(theme().fillHover 一类)必须先求值成常量:mygo 的
// Hover 不接受 Dynamic 属性,直接透传会 panic(内置插件迁移实测)。
func TestHoverStyleDynamicInner(t *testing.T) {
	src := `
import { Column, Text, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ hoverBg: "#112233" })
  return (
    <Column style={{ gap: 4, background: "#ffffff", hover: { background: state.hoverBg } }}>
      <Text>hoverable</Text>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 300, 220)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("hoverable") {
		t.Fatalf("texts %q", tt.Texts())
	}
}

// UI v2 批3 S1-3:插件 Modal 过宿主门排队——门未放行面板
// 不出现,放行后出现,程序关闭释放槽位;排队中撤下申请
// 后放行不再打开。
func TestPluginModalGateQueues(t *testing.T) {
	src := `
import { Column, Text, Button, Modal, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ modal: false, result: "" })
  return (
    <Column style={{ gap: 4 }}>
      <Text>{state.result}</Text>
      <Button onClick={() => { state.modal = true }}>open-modal</Button>
      <Button onClick={() => { state.modal = false; state.result = "withdrawn" }}>withdraw</Button>
      <Modal open={state.modal} style={{ width: 300, padding: 12 }} onChange={(open) => { state.modal = open }}>
        <Column><Text>modal-body</Text>
        <Button onClick={() => { state.modal = false; state.result = "closed" }}>close-modal</Button></Column>
      </Modal>
    </Column>
  )
}
`
	var grants []func()
	released, cancelled := 0, 0
	gate := func(priority int, grant func()) (func(), func()) {
		grants = append(grants, grant)
		return func() { cancelled++ }, func() { released++ }
	}
	app := New(Options{Source: src, ModalGate: gate, ModalPriority: 1})
	tt := ui.NewTester(app.ViewFunc(), 480, 420)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("open-modal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(grants) != 1 {
		t.Fatalf("打开应向门申请一次,实际 %d", len(grants))
	}
	if tt.HasText("modal-body") {
		t.Fatalf("门未放行面板不应出现 %q", tt.Texts())
	}
	grants[0]()
	tt.Frame()
	if !tt.HasText("modal-body") {
		t.Fatalf("放行后面板应出现 %q", tt.Texts())
	}
	if err := tt.Click("close-modal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("closed") || released != 1 {
		t.Fatalf("关闭应释放槽位 released=%d texts %q", released, tt.Texts())
	}
	// 排队中撤下:申请后程序关闭,之后放行也不打开。
	if err := tt.Click("open-modal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("withdraw"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cancelled != 1 {
		t.Fatalf("排队撤下应 cancel 一次,实际 %d", cancelled)
	}
	grants[1]()
	tt.Frame()
	if tt.HasText("modal-body") {
		t.Fatalf("撤下后放行不应打开 %q", tt.Texts())
	}
}
