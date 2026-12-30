//go:build !mygo_tsx_prebuilt

package tsx

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/wait"
)

func TestUICounterAndShortcuts(t *testing.T) {
	src := `
import { Column, Row, Text, Button, PrimaryButton, createSignal, onShortcut } from "mygo/ui"

export default function Counter() {
  const [n, setN] = createSignal(0)
  onShortcut("Up", () => setN(v => v + 1))
  onShortcut("Down", () => setN(v => v - 1))

  return (
    <Column style={{ width: "fill", height: "fill", align: "center", justify: "center", gap: 16 }}>
      <Text style={{ fontSize: 56, fontWeight: "bold" }}>{n()}</Text>
      <Row style={{ gap: 8 }}>
        <Button label="Decrement" style={{ width: 44 }} onClick={() => setN(v => v - 1)}>−</Button>
        <Button disabled={n() === 0} onClick={() => setN(0)}>Reset</Button>
        <PrimaryButton label="Increment" style={{ width: 44 }} onClick={() => setN(v => v + 1)}>+</PrimaryButton>
      </Row>
      <Text style={{ fontSize: 12, color: "textMuted" }}>↑ and ↓ count too</Text>
    </Column>
  )
}
`
	// ada_tsx: onShortcut is deny-by-default; grant it explicitly.
	app := New(Options{Source: src, Security: Security{Capabilities: Capabilities{Shortcut: true}}})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 360, 260)

	for _, label := range []string{"Increment", "Increment", "Decrement"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if !tt.HasText("1") {
		t.Fatalf("texts %q after buttons, want 1", tt.Texts())
	}
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyDown)
	if !tt.HasText("2") {
		t.Fatalf("texts %q after arrow keys, want 2", tt.Texts())
	}
	if err := tt.Click("Reset"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("0") {
		t.Fatalf("texts %q after Reset, want 0", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads: %v", u)
	}
}

// TestUIDynamicAutoFocus 覆盖插件页批2:ask 首选项用动态布尔
// autoFocus={opt.id===首项} 落焦,静态 autoFocus 表达不了按数据选首项。
func TestUIDynamicAutoFocus(t *testing.T) {
	src := `
import { Column, Row, Text, For, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ opts: [{ id: 'a', label: '选项甲' }, { id: 'b', label: '选项乙' }] })
  return (
    <Column class="w-full h-full gap-2 p-4">
      <For each={state.opts} key={(o) => o.id}>
        {(o) => (
          <Row role="radio" focusable label={o.label} autoFocus={o.id === state.opts[0].id} onClick={() => {}} class="py-2 px-2 rounded-md cursor-pointer">
            <Text class="text-[13px]">{o.label}</Text>
          </Row>
        )}
      </For>
    </Column>
  )
}
`
	app := New(Options{Source: src})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 360, 260)
	defer tt.Close()
	if !tt.Focused("选项甲") {
		t.Fatalf("动态 autoFocus 应落焦首选项,实际焦点不在选项甲(texts %q)", tt.Texts())
	}
	if tt.Focused("选项乙") {
		t.Fatal("动态 autoFocus 不应落焦第二项")
	}
}

func TestUICustomComponentsReactivePropsAndChildren(t *testing.T) {
	src := `
import { Column, Row, Text, Button, createSignal } from "mygo/ui"

function Card(props: { title: string; count: number; children?: any }) {
  return (
    <Column style={{ padding: 12, gap: 8 }}>
      <Text>{props.title}: {props.count}</Text>
      {props.children}
    </Column>
  )
}

export default function App() {
  const [n, setN] = createSignal(1)
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Card title="Score" count={n() * 10}>
        <Button onClick={() => setN(v => v + 1)}>Boost</Button>
      </Card>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 360, 240)
	if !tt.HasText("Score: 10") {
		t.Fatalf("initial texts=%q, want Score: 10", tt.Texts())
	}
	if err := tt.Click("Boost"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Score: 20") {
		t.Fatalf("after Boost texts=%q, want Score: 20", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
}

func TestUIShowLazyFallbackAndForReconciliation(t *testing.T) {
	src := `
import { Column, Row, Text, Button, Show, For, createSignal } from "mygo/ui"

export default function App() {
  const [visible, setVisible] = createSignal(false)
  const [items, setItems] = createSignal([
    { id: 1, name: "Alpha" },
    { id: 2, name: "Beta" },
  ])
  let mountedCount = 0

  return (
    <Column style={{ width: "fill", height: "fill", gap: 8, padding: 12 }}>
      <Button onClick={() => setVisible(v => !v)}>Toggle</Button>
      <Show when={visible()} fallback={<Text>HiddenFallback</Text>}>
        <Text>ShownContent</Text>
      </Show>
      <Button onClick={() => setItems(list => [...list.slice().reverse()])}>Reverse</Button>
      <Button onClick={() => setItems(list => [...list, { id: 3, name: "Gamma" }])}>Append</Button>
      <For each={items()} key={it => it.id}>
        {(it, idx) => {
          const myMount = ++mountedCount
          return <Text>{idx()}:{it.name} (m={myMount})</Text>
        }}
      </For>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 400, 320)
	if !tt.HasText("HiddenFallback") || tt.HasText("ShownContent") {
		t.Fatalf("expected fallback only initially; texts=%q", tt.Texts())
	}
	if err := tt.Click("Toggle"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("ShownContent") || tt.HasText("HiddenFallback") {
		t.Fatalf("expected ShownContent after Toggle; texts=%q", tt.Texts())
	}
	// Initial keyed mount: Alpha (m=1), Beta (m=2)
	if !tt.HasText("0:Alpha (m=1)") || !tt.HasText("1:Beta (m=2)") {
		t.Fatalf("unexpected initial For rows: %q", tt.Texts())
	}
	// Reverse should NOT remount Alpha/Beta; only their index() signals update!
	if err := tt.Click("Reverse"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("0:Beta (m=2)") || !tt.HasText("1:Alpha (m=1)") {
		t.Fatalf("For rows remounted instead of reconciling: %q", tt.Texts())
	}
	// Append should mount ONLY Gamma (m=3)
	if err := tt.Click("Append"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("2:Gamma (m=3)") {
		t.Fatalf("expected Gamma with m=3; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
}

func TestUIWidgetsInputsAndTimers(t *testing.T) {
	src := `
import {
  Column, Row, Text, TextInput, Checkbox, Switch, Tabs, Button,
  createSignal, createStyle, batch,
} from "mygo/ui"

const boxStyle = createStyle({ padding: 12, gap: 8 })

export default function App() {
  const [name, setName] = createSignal("")
  const [agree, setAgree] = createSignal(false)
  const [tab, setTab] = createSignal(0)
  const [tick, setTick] = createSignal(0)

  setTimeout(() => setTick(t => t + 10), 50)

  return (
    <Column style={[boxStyle, { width: "fill", height: "fill" }]}>
      <TextInput value={name} label="Name" placeholder="Enter name" />
      <Text>Hello {name()}</Text>
      <Checkbox checked={agree} label="Agree" />
      <Text>Agreed: {agree() ? "yes" : "no"}</Text>
      <Tabs selected={tab} labels={["First", "Second"]} />
      <Text>Tab: {tab()}</Text>
      <Text>Tick: {tick()}</Text>
      <Button onClick={() => batch(() => { setName("Batched"); setAgree(true) })}>BatchSet</Button>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 440, 360)

	if !tt.HasText("Tick: 0") || !tt.HasText("Agreed: no") {
		t.Fatalf("unexpected initial state: %q", tt.Texts())
	}

	// Deterministic virtual clock fires setTimeout(50ms) — zero wall-clock sleep!
	tt.Advance(60 * time.Millisecond)
	if !tt.HasText("Tick: 10") {
		t.Fatalf("setTimeout did not fire on virtual clock; texts=%q", tt.Texts())
	}

	// Type in two-way bound TextInput
	if err := tt.Click("Name"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Ada")
	if !tt.HasText("Hello Ada") {
		t.Fatalf("TextInput two-way signal failed; texts=%q", tt.Texts())
	}

	// Toggle two-way bound Checkbox
	if err := tt.Click("Agree"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Agreed: yes") {
		t.Fatalf("Checkbox two-way signal failed; texts=%q", tt.Texts())
	}

	// Switch Tab
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Tab: 1") {
		t.Fatalf("Tabs two-way signal failed; texts=%q", tt.Texts())
	}

	// Batch update
	if err := tt.Click("BatchSet"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Hello Batched") {
		t.Fatalf("batch update failed; texts=%q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}
}

func TestUIVirtualizedList10k(t *testing.T) {
	src := `
import { Column, List, Row, Text, createSignal } from "mygo/ui"

export default function App() {
  const rows = Array.from({ length: 10000 }, (_, i) => ({ id: i, title: "Row #" + i }))
  const [items] = createSignal(rows)
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <List
        each={items()}
        key={it => it.id}
        rowHeight={30}
        style={{ width: "fill", grow: 1 }}
      >
        {(item) => (
          <Row style={{ height: 30, align: "center", paddingX: 8 }}>
            <Text>{item.title}</Text>
          </Row>
        )}
      </List>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 400, 300)
	if !tt.HasText("Row #0") || !tt.HasText("Row #5") {
		t.Fatalf("expected top visible rows; texts=%q", tt.Texts())
	}
	// Virtualized: Row #9999 must NOT be mounted while viewport is at top!
	if tt.HasText("Row #9999") {
		t.Fatalf("List should virtualize off-screen rows")
	}
}

func TestUIErrorOverlayAndLowercaseIntrinsics(t *testing.T) {
	// Lowercase intrinsics
	tt := ui.NewTester(ViewFuncSource(`
export default function App() {
  return <column><text>Intrinsic OK</text></column>
}
`), 300, 200)
	if !tt.HasText("Intrinsic OK") {
		t.Fatalf("lowercase intrinsic failed; texts=%q", tt.Texts())
	}

	// Syntax error renders error view instead of panicking
	var gotErr error
	app := New(Options{
		Source:  `export default function App() { return <Column></Broken> }`,
		OnError: func(err error) { gotErr = err },
	})
	ttErr := ui.NewTester(app.ViewFunc(), 400, 300)
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if !ttErr.HasText("TSX Error") {
		t.Fatalf("expected error overlay; texts=%q", ttErr.Texts())
	}
}

func TestUIHotReload(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "App.tsx")
	v1 := `import { Column, Text } from "mygo/ui"
export default function App() { return <Column><Text>Version 1</Text></Column> }
`
	v2 := `import { Column, Text } from "mygo/ui"
export default function App() { return <Column><Text>Version 2</Text></Column> }
`
	if err := os.WriteFile(file, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	app := New(Options{
		Dir:   dir,
		Entry: "App.tsx",
	})
	defer app.Close()

	tt := ui.NewTester(app.ViewFunc(), 300, 200)
	if !tt.HasText("Version 1") {
		t.Fatalf("expected Version 1; texts=%q", tt.Texts())
	}

	// Modify file on disk (change size + mtime)
	if err := os.WriteFile(file, []byte(v2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "hot reload to mount Version 2", func() bool {
		tt.Frame()
		return tt.HasText("Version 2")
	})
}

func TestUIPropGettersAndReactiveCleanliness(t *testing.T) {
	src := `
import { Column, Row, Checkbox, Button, TextInput, Text, For, createSignal } from "mygo/ui"

function ChildCheckbox(props: { item: { id: number; title: string; done: boolean }; onClick: () => void; input: any }) {
  return (
    <Row>
      <Checkbox checked={props.item.done} label={props.item.title} />
      <Button onClick={props.onClick}>Action</Button>
      <TextInput value={props.input} label="Forwarded Input" />
    </Row>
  )
}

export default function App() {
  const [clicks, setClicks] = createSignal(0)
  const [text, setText] = createSignal("hello")
  const [items, setItems] = createSignal([
    { id: 1, title: "Alpha Task", done: true },
    { id: 2, title: "Beta Task", done: false },
  ])
  const inc = () => setClicks(c => c + 1)
  const reverse = () => setItems(list => [...list].reverse())
  return (
    <Column>
      <Text>Clicks: {clicks()} / Text: {text()}</Text>
      <Button onClick={reverse}>Reverse</Button>
      <ChildCheckbox item={{ id: 99, title: "Prop Getter Label", done: false }} onClick={inc} input={text} />
      <For each={items()} key={it => it.id}>
        {(it, idx) => <Checkbox checked={it.done} label={it.title} />}
      </For>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 500, 400)
	for _, want := range []string{"Prop Getter Label", "Alpha Task", "Beta Task", "Clicks: 0 / Text: hello"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q; texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click("Action"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Clicks: 1 / Text: hello") {
		t.Fatalf("forwarded props.onClick did not fire; texts=%q", tt.Texts())
	}
	if err := tt.Focus("Forwarded Input"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Type("!")
	if !tt.HasText("Clicks: 1 / Text: hello!") {
		t.Fatalf("forwarded two-way signal props.input did not sync; texts=%q", tt.Texts())
	}
	if err := tt.Click("Reverse"); err != nil {
		t.Fatal(err)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("store writes: %v", sw)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

// TestUISegmentedStringOptions 守住内置插件现行写法:
// options 逗号串 + value 标签字符串 + onChange 回传标签
// (UED 批3;此前只认 labels 数组+数字下标,分段控件塌成空线)。
func TestUISegmentedStringOptions(t *testing.T) {
	src := `
import { Column, Text, Segmented, reactive } from "mygo/ui"
export default function App() {
  const state = reactive({ tab: '中继连接' })
  return (
    <Column>
      <Segmented options="局域网直连,中继连接" value={state.tab} onChange={(v) => { state.tab = v }} />
      <Text>当前:{state.tab}</Text>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 440, 360)
	if !tt.HasText("局域网直连") || !tt.HasText("当前:中继连接") {
		t.Fatalf("string segmented should render labels; texts=%q", tt.Texts())
	}
	if err := tt.Click("局域网直连"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("当前:局域网直连") {
		t.Fatalf("string segmented onChange should pass label; texts=%q", tt.Texts())
	}
}
