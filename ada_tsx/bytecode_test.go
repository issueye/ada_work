//go:build !mygo_tsx_prebuilt

package tsx

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/wait"
)

func writeAtomic(p string, data []byte) error {
	if err := os.WriteFile(p+".tmp", data, 0o644); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func removeFile(p string) error { return os.Remove(p) }

func TestBytecodePrebuiltRoundtripUIAndGoInterop(t *testing.T) {
	modules := map[string]string{
		"App.tsx": `
import { Column, Row, Text, Button, PrimaryButton, Show, For, createSignal, createStyle } from "mygo/ui"
import { Calc, useSignal } from "mygo/go"
import { CounterBadge } from "./CounterBadge"
import { pingA } from "./cycleA"

const page = createStyle({ width: "fill", height: "fill", padding: 12, gap: 8 })

export function runFeatures(): { sum: number; cycle: string; caught: string; rx: boolean; tpl: string } {
  let caught = ""
  try {
    throw new Error("expected-err")
  } catch (e: any) {
    caught = e.message
  }
  const rx = /^mygo-\d+$/.test("mygo-42")
  const tag = (ss: TemplateStringsArray, v: number) => ss[0] + v + ss[1]
  return {
    sum: Calc.add(20, 22),
    cycle: pingA(),
    caught,
    rx,
    tpl: tag` + "`v=${7}!`" + `,
  }
}

export async function runAsyncCalc(n: number): Promise<number> {
  return await Calc.slowTriple(n)
}

export function throwAtKnownLine(): void {
  // line 31 comment
  throw new Error("boom-from-prebuilt")
}

export default function App() {
  const [n, setN] = useSignal<number>("count")
  const [items, setItems] = createSignal([{ id: 1, name: "Bytecode" }])

  return (
    <Column style={page}>
      <CounterBadge value={n()} />
      <Row style={{ gap: 8 }}>
        <PrimaryButton label="Plus" onClick={() => setN(v => v + 1)}>+</PrimaryButton>
        <Button onClick={() => setItems(xs => [...xs, { id: xs.length + 1, name: "Item" + (xs.length + 1) }])}>AddItem</Button>
      </Row>
      <Show when={n() > 0} fallback={<Text>ZeroState</Text>}>
        <Text>PositiveState</Text>
      </Show>
      <For each={items()} key={it => it.id}>
        {(it) => <Text>{it.name}</Text>}
      </For>
    </Column>
  )
}
`,
		"CounterBadge.tsx": `
import { Text } from "mygo/ui"
export function CounterBadge(props: { value: number }) {
  return <Text>Count={props.value}</Text>
}
`,
		// Cyclic ES modules verify EarlyExports variants are precompiled & decoded properly.
		"cycleA.ts": `
import { pingB } from "./cycleB"
export function pingA(): string { return "A->" + pingB(false) }
export function leafA(): string { return "leafA" }
`,
		"cycleB.ts": `
import { leafA } from "./cycleA"
export function pingB(direct: boolean): string { return direct ? "B" : "B->" + leafA() }
`,
	}

	// 1. Precompile entire TSX/TS module graph into binary .moebc bytecode (source stripped!).
	bcBytes, err := BuildBundle(BuildOptions{
		Entry:   "App.tsx",
		Modules: modules,
	})
	if err != nil {
		t.Fatalf("BuildBundle: %v", err)
	}

	// Verify plaintext TSX source comments are NOT shipped in production bytecode!
	if bytes.Contains(bcBytes, []byte("line 31 comment")) {
		t.Fatalf("stripped .moebc bundle unexpectedly contained source comment text")
	}

	// 2. Load ONLY from the binary .moebc bytecode (no FS, no Dir, no Source, no Modules!).
	app := New(Options{Bytecode: bcBytes})
	defer app.Close()

	type calcSvc struct{}
	app.BindAs("Calc", struct {
		calcService
	}{})
	countSig := ui.NewSignal(0)
	BindSignal(app, "count", countSig)

	// 3. Verify full UI mounting & interaction directly from prebuilt bytecode!
	tt := ui.NewTester(app.ViewFunc(), 400, 300)
	if !tt.HasText("Count=0") || !tt.HasText("ZeroState") || !tt.HasText("Bytecode") {
		t.Fatalf("unexpected initial prebuilt UI texts: %q", tt.Texts())
	}
	if err := tt.Click("Plus"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Count=1") || !tt.HasText("PositiveState") || countSig.Get() != 1 {
		t.Fatalf("prebuilt UI click failed; count=%d texts=%q", countSig.Get(), tt.Texts())
	}
	if err := tt.Click("AddItem"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Item2") {
		t.Fatalf("prebuilt For update failed; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads: %v", u)
	}

	// 4. Verify Go calling TS (sync, cyclic modules, try/catch, regexp, tagged template)
	type featRes struct {
		Sum    int    `json:"sum"`
		Cycle  string `json:"cycle"`
		Caught string `json:"caught"`
		Rx     bool   `json:"rx"`
		Tpl    string `json:"tpl"`
	}
	fr, err := Call[featRes](app, "runFeatures")
	if err != nil {
		t.Fatalf("Call(runFeatures): %v", err)
	}
	if fr.Sum != 42 || fr.Cycle != "A->B->leafA" || fr.Caught != "expected-err" || !fr.Rx || fr.Tpl != "v=7!" {
		t.Fatalf("unexpected feature results from prebuilt bytecode: %+v", fr)
	}

	// 5. Verify exact file:line stack trace even with source text stripped!
	_, err = app.Call("throwAtKnownLine")
	if err == nil {
		t.Fatal("expected error from throwAtKnownLine")
	}
	if !strings.Contains(err.Error(), "App.tsx:") || !strings.Contains(err.Error(), "boom-from-prebuilt") {
		t.Fatalf("stack trace missing filename/line or message: %v", err)
	}

	// 6. Verify async Go call from prebuilt bytecode in headless mode
	headless := New(Options{Bytecode: bcBytes})
	defer headless.Close()
	headless.BindAs("Calc", calcService{})
	BindSignal(headless, "count", ui.NewSignal(0))
	ctx := wait.Context(t)
	tripled, err := CallAsync[int](ctx, headless, "runAsyncCalc", 14)
	if err != nil {
		t.Fatalf("CallAsync(runAsyncCalc): %v", err)
	}
	if tripled != 42 {
		t.Fatalf("runAsyncCalc(14) = %d, want 42", tripled)
	}
}

type calcService struct{}

func (calcService) Add(a, b int) int { return a + b }
func (calcService) SlowTriple(ctx context.Context, n int) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return n * 3, nil
}

func TestBytecodeSetPrebuiltOverridesDir(t *testing.T) {
	bcBytes, err := BuildBundle(BuildOptions{
		Source: `export function origin(): string { return "from-prebuilt-bytecode" }`,
	})
	if err != nil {
		t.Fatal(err)
	}
	SetPrebuilt(bcBytes)
	defer SetPrebuilt(nil)

	// Even when Dir points to a nonexistent directory (production binary doesn't
	// ship ./app sources on disk!), App automatically loads SetPrebuilt bytecode!
	app := New(Options{Dir: "/nonexistent/app", Entry: "App.tsx"})
	defer app.Close()

	got, err := Call[string](app, "origin")
	if err != nil {
		t.Fatalf("Call(origin): %v", err)
	}
	if got != "from-prebuilt-bytecode" {
		t.Fatalf("origin = %q, want from-prebuilt-bytecode", got)
	}
}

// With no options, the sources in ./app win over embedded bytecode in
// development (mygo-tsx bytecode -embed, for phones and browsers), and the
// bytecode wins in production.
func TestSourcesWinOverEmbeddedInDev(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "App.tsx"), []byte(`export function origin(): string { return "from-sources" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	bcBytes, err := BuildBundle(BuildOptions{
		Source: `export function origin(): string { return "from-bytecode" }`,
	})
	if err != nil {
		t.Fatal(err)
	}
	SetPrebuilt(bcBytes)
	defer SetPrebuilt(nil)
	t.Chdir(dir)

	for _, c := range []struct{ env, want string }{{"", "from-sources"}, {"production", "from-bytecode"}} {
		t.Setenv("MYGO_ENV", c.env)
		app := New()
		got, err := Call[string](app, "origin")
		app.Close()
		if err != nil || got != c.want {
			t.Errorf("MYGO_ENV=%q: origin = %q, %v; want %q", c.env, got, err, c.want)
		}
	}
}

func TestBytecodeRejectsCorruption(t *testing.T) {
	bcBytes, err := BuildBundle(BuildOptions{
		Source: `export const x = 1`,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Bad magic
	badMagic := append([]byte(nil), bcBytes...)
	badMagic[0] = 'X'
	if _, err := DecodeBundle(badMagic); err == nil {
		t.Error("expected error on bad magic")
	}
	// Corrupted payload (CRC mismatch)
	corrupt := append([]byte(nil), bcBytes...)
	corrupt[len(corrupt)-1] ^= 0xFF
	if _, err := DecodeBundle(corrupt); err == nil {
		t.Error("expected error on CRC mismatch")
	}
	// Truncated
	if _, err := DecodeBundle(bcBytes[:8]); err == nil {
		t.Error("expected error on truncated bundle")
	}
}

func TestBytecodeDevEnvHotReload(t *testing.T) {
	dir := t.TempDir()
	bcPath := filepath.Join(dir, "mygo_tsx.moebc")

	v1, err := BuildBundle(BuildOptions{
		Source: `import { Column, Text } from "mygo/ui"
export default function App() { return <Column><Text>DevBC v1</Text></Column> }`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(bcPath, v1); err != nil {
		t.Fatal(err)
	}

	t.Setenv("MYGO_TSX_BYTECODE", bcPath)
	app := New()
	defer app.Close()

	tt := ui.NewTester(app.ViewFunc(), 300, 200)
	if !tt.HasText("DevBC v1") {
		t.Fatalf("expected DevBC v1; texts=%q", tt.Texts())
	}

	// Simulate `mygo dev` writing an error companion file on syntax error
	if err := writeAtomic(bcPath+".err", []byte("App.tsx:2:1: SyntaxError: bad tag")); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "dev bytecode error overlay", func() bool {
		tt.Frame()
		return tt.HasText("TSX Error")
	})

	// Simulate `mygo dev` recompiling fixed TSX to .moebc and removing .err
	v2, err := BuildBundle(BuildOptions{
		Source: `import { Column, Text } from "mygo/ui"
export default function App() { return <Column><Text>DevBC v2 fixed!</Text></Column> }`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(bcPath, v2); err != nil {
		t.Fatal(err)
	}
	if err := removeFile(bcPath + ".err"); err != nil {
		t.Fatal(err)
	}

	wait.Until(t, "dev bytecode hot reload v2", func() bool {
		tt.Frame()
		return tt.HasText("DevBC v2 fixed!")
	})
}

// New with no options runs ./app, finding its entry there.
func TestZeroConfigNewFindsApp(t *testing.T) {
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "main.tsx"), []byte(`
import { Column, Text } from "mygo/ui"
export default function App() { return <Column><Text>Zero config works</Text></Column> }
`), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	app := New()
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 300, 200)
	if !tt.HasText("Zero config works") {
		t.Fatalf("expected Zero config works; texts=%q", tt.Texts())
	}
}

func BenchmarkStartup_FromSource(b *testing.B) {
	for i := 0; i < b.N; i++ {
		app := New(Options{Source: counterTSX})
		_ = ui.NewTester(app.ViewFunc(), 360, 260)
		app.Close()
	}
}

func BenchmarkStartup_FromBytecode(b *testing.B) {
	bcBytes, err := BuildBundle(BuildOptions{Source: counterTSX})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app := New(Options{Bytecode: bcBytes})
		_ = ui.NewTester(app.ViewFunc(), 360, 260)
		app.Close()
	}
}

func BenchmarkStartup_FromDecodedBundle(b *testing.B) {
	bcBytes, err := BuildBundle(BuildOptions{Source: counterTSX})
	if err != nil {
		b.Fatal(err)
	}
	bun, err := DecodeBundle(bcBytes)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app := New(Options{Bundle: bun})
		_ = ui.NewTester(app.ViewFunc(), 360, 260)
		app.Close()
	}
}
