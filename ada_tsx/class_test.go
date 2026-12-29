//go:build !mygo_tsx_prebuilt

package tsx

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestClassPropStaticReactiveSemantic covers the tailwind class
// channel: static class, reactive class getter, cx() in a style
// array, style-string, semantic colors from the theme signal, and
// invalid classes reporting instead of panicking.
func TestClassPropStaticReactiveSemantic(t *testing.T) {
	src := `
import { Column, Row, Text, Button, createSignal, cx } from "mygo/ui"

export default function App() {
  const [on, setOn] = createSignal(false)
  return (
    <Column class="w-full h-full gap-2 p-4 bg-panel">
      <Text class="text-[15px] font-semibold text-fg">标题</Text>
      <Row class={() => on() ? "p-3 rounded-md bg-fill-selected" : "p-3 rounded-md bg-elevated hover:bg-fill-hover"}>
        <Text class="text-[13px] text-muted">行</Text>
      </Row>
      <Row style={[cx("p-2 rounded-md", on() && "bg-accent-bg", { "border border-divider": true })]}>
        <Text style="text-[12px] text-tertiary">cx 行</Text>
      </Row>
      <Row class="card p-3"><Text class="text-[13px]">配方</Text></Row>
      <Button label="切换" onClick={() => setOn(v => !v)} />
    </Column>
  )
}
`
	theme := ui.NewSignal(`{"panel":"#202226","elevated":"#26282E","fg":"#D7D9DE","muted":"#A7ABB3","tertiary":"#7D828C","fillHover":"#2A2C31","fillSelected":"#33363D","accentBg":"#2B3050","divider":"#33353B"}`)
	app := New(Options{Source: src, ThemeSignal: theme})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 400, 300)
	for _, want := range []string{"标题", "行", "cx 行", "配方"} {
		if !tt.HasText(want) {
			t.Fatalf("texts %q, want %q", tt.Texts(), want)
		}
	}
	if err := tt.Click("切换"); err != nil {
		t.Fatal(err)
	}
	// Theme change re-resolves semantic colors without remount.
	theme.Set(`{"panel":"#FFFFFF","elevated":"#FFFFFF","fg":"#1B1B1E","muted":"#62626A","tertiary":"#5C5C64","fillHover":"#F0F0F2","fillSelected":"#E9E9ED","accentBg":"#E3E7FF","divider":"#E4E4E7"}`)
	tt.Frame()
	if !tt.HasText("标题") {
		t.Fatalf("after theme change texts %q", tt.Texts())
	}
}

func TestClassInvalidReportsNotPanics(t *testing.T) {
	var errs []string
	src := `
import { Column, Text } from "mygo/ui"
export default function App() {
  return <Column class="p-4 not-a-real-class bg-nope"><Text>仍然渲染</Text></Column>
}
`
	app := New(Options{Source: src, OnError: func(err error) { errs = append(errs, err.Error()) }})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 300, 200)
	if !tt.HasText("仍然渲染") {
		t.Fatalf("texts %q", tt.Texts())
	}
	found := false
	for _, e := range errs {
		if strings.Contains(e, "class") {
			found = true
		}
	}
	if !found {
		t.Fatalf("errors %v, want class parse report", errs)
	}
}

func TestValidateClassString(t *testing.T) {
	if err := ValidateClassString("gap-2 p-3 rounded-md bg-panel hover:bg-fill-hover text-muted card"); err != nil {
		t.Fatalf("valid classes rejected: %v", err)
	}
	if err := ValidateClassString("bg-nope"); err == nil {
		t.Fatal("unknown color accepted")
	}
	if err := ValidateClassString(strings.Repeat("p-4 ", 200)); err == nil {
		t.Fatal("over-limit class string accepted")
	}
}

func TestSemanticColorResolution(t *testing.T) {
	theme := ui.NewSignal(`{"panel":"#202226"}`)
	app := &App{opts: Options{ThemeSignal: theme}}
	c, ok := app.resolveSemanticColor("panel")
	if !ok || c != style.Hex("#202226") {
		t.Fatalf("panel = %v %v", c, ok)
	}
	theme.Set(`{"panel":"#FFFFFF"}`)
	c, _ = app.resolveSemanticColor("panel")
	if c != style.Hex("#FFFFFF") {
		t.Fatalf("panel after theme change = %v", c)
	}
	if _, ok := app.resolveSemanticColor("pink-500"); ok {
		t.Fatal("palette color must not resolve as semantic")
	}
}

// TestClassVsObjectSameLayout is the 批0 同屏对照: the same card
// written object-style and class-style lays out identically.
func TestClassVsObjectSameLayout(t *testing.T) {
	obj := `
import { Column, Row, Text } from "mygo/ui"
export default function App() {
  return (
    <Column style={{ width: "fill", height: "fill", gap: 8, padding: 16 }}>
      <Row style={{ gap: 8, padding: [12, 12], borderRadius: 6, alignItems: "center" }}>
        <Text style={{ fontSize: 13 }}>对象式</Text>
      </Row>
    </Column>
  )
}
`
	cls := `
import { Column, Row, Text } from "mygo/ui"
export default function App() {
  return (
    <Column class="w-full h-full gap-2 p-4">
      <Row class="gap-2 p-3 rounded-md items-center">
        <Text class="text-[13px]">类名式</Text>
      </Row>
    </Column>
  )
}
`
	rectOf := func(src, label string) ui.Rect {
		app := New(Options{Source: src})
		defer app.Close()
		tt := ui.NewTester(app.ViewFunc(), 400, 300)
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s not found in %q", label, tt.Texts())
		}
		return r
	}
	a, b := rectOf(obj, "对象式"), rectOf(cls, "类名式")
	if a != b {
		t.Fatalf("layout differs: object %+v vs class %+v", a, b)
	}
}

// TestPrimaryButtonDisabledNeutral 覆盖批4:插件 PrimaryButton
// disabled 变中性灰(disabledBg/disabledText 令牌),不保留实心底。
func TestPrimaryButtonDisabledNeutral(t *testing.T) {
	src := `
import { Column, PrimaryButton } from "mygo/ui"
export default function App() {
  return (
    <Column class="w-full h-full p-4 gap-2 bg-panel">
      <PrimaryButton label="可用" onClick={() => {}}>可用</PrimaryButton>
      <PrimaryButton label="禁用" disabled onClick={() => {}}>禁用</PrimaryButton>
    </Column>
  )
}
`
	theme := ui.NewSignal(`{"panel":"#FFFFFF","solid":"#1B1B1E","solidHover":"#2E2E33","solidActive":"#000000","solidText":"#FFFFFF","disabledBg":"#F0F0F2","disabledText":"#5C5C64","controlBorder":"#8A8A92"}`)
	app := New(Options{Source: src, ThemeSignal: theme})
	defer app.Close()
	tt := ui.NewTester(app.ViewFunc(), 300, 200)
	defer tt.Close()
	img := tt.Image()
	count := func(r, g, b uint8) int {
		n := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				c := img.RGBAAt(x, y)
				if c.R == r && c.G == g && c.B == b {
					n++
				}
			}
		}
		return n
	}
	if n := count(0x1B, 0x1B, 0x1E); n < 200 {
		t.Errorf("可用主按钮应有中性实心底像素,实际 %d", n)
	}
	if n := count(0xF0, 0xF0, 0xF2); n < 200 {
		t.Errorf("禁用主按钮应变 disabledBg 灰底,实际像素 %d", n)
	}
}
