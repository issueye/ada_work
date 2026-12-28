//go:build !mygo_tsx_prebuilt

package tsx

import (
	"testing"

	"github.com/MoeForge/moejs/engine"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const counterTSX = `
import { Column, Row, Text, Button, PrimaryButton, createSignal, createStyle } from "mygo/ui"

const page = createStyle({ width: "fill", height: "fill", align: "center", justify: "center", gap: 16 })
const big = createStyle({ fontSize: 56, fontWeight: "bold" })
const square = createStyle({ width: 44 })

export default function Counter() {
  const [n, setN] = createSignal(0)
  return (
    <Column style={page}>
      <Text style={big}>{n()}</Text>
      <Row style={{ gap: 8 }}>
        <Button label="Decrement" style={square} onClick={() => setN(v => v - 1)}>−</Button>
        <Button disabled={n() === 0} onClick={() => setN(0)}>Reset</Button>
        <PrimaryButton label="Increment" style={square} onClick={() => setN(v => v + 1)}>+</PrimaryButton>
      </Row>
    </Column>
  )
}
`

func counterGo() {
	page := s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(16))
	big := s.Of(s.FontSize(56), s.FontWeight(s.Bold))
	square := s.Width(44)
	n := ui.NewSignal(0)
	ui.Column().Style(page).Children(func() {
		ui.Textf("%d", n).Style(big)
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("−").Label("Decrement").Style(square).OnClick(func() { n.Update(func(v int) int { return v - 1 }) })
			ui.Button("Reset").Disabled(func() bool { return n.Get() == 0 }).OnClick(func() { n.Set(0) })
			ui.PrimaryButton("+").Label("Increment").Style(square).OnClick(func() { n.Update(func(v int) int { return v + 1 }) })
		})
	})
}

func BenchmarkCounterClick_Go(b *testing.B) {
	tt := ui.NewTester(counterGo, 360, 260)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := tt.Click("Increment"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCounterClick_TSX(b *testing.B) {
	tt := ui.NewTester(ViewFuncSource(counterTSX), 360, 260)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := tt.Click("Increment"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGoCallFromTS_NativeFunc(b *testing.B) {
	app := New(Options{
		Source: `
import { add } from "mygo/go"
export function run(n: number): number {
  let s = 0
  for (let i = 0; i < n; i++) s = add(s, 1)
  return s
}
`,
	})
	defer app.Close()
	app.Func("add", NativeFunc(func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		a, _ := valueToInt(engine.Arg(args, 0))
		c, _ := valueToInt(engine.Arg(args, 1))
		return engine.Int64Value(int64(a + c)), nil
	}))
	if err := app.Start(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Call[int](app, "run", 100); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGoCallFromTS_BindFunc2(b *testing.B) {
	app := New(Options{
		Source: `
import { add } from "mygo/go"
export function run(n: number): number {
  let s = 0
  for (let i = 0; i < n; i++) s = add(s, 1)
  return s
}
`,
	})
	defer app.Close()
	BindFunc2(app, "add", func(a, c int) int { return a + c })
	if err := app.Start(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Call[int](app, "run", 100); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTSCallFromGo(b *testing.B) {
	app := New(Options{
		Source: `export function add(a: number, b: number): number { return a + b }`,
	})
	defer app.Close()
	if err := app.Start(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Call[int](app, "add", i, 1); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTranspile(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := Transpile(counterTSX); err != nil {
			b.Fatal(err)
		}
	}
}
