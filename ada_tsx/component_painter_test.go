//go:build !mygo_tsx_prebuilt

package tsx

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCanvasAndPainterInTSX(t *testing.T) {
	src := `
import { Column, Canvas, Button, createSignal, createPath } from "mygo/ui"

export default function App() {
  const [fillColor, setFillColor] = createSignal("#ff0000")
  let canvasRef: any = null
  const tri = createPath().moveTo(10, 10).lineTo(90, 10).lineTo(50, 70).close()

  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Canvas
        ref={(el) => { canvasRef = el }}
        style={{ width: 120, height: 80 }}
        onDraw={(p, r) => {
          p.fill(r.x, r.y, r.width, r.height, fillColor(), 0)
          p.fillPath(tri, "#00ff00")
          p.line(0, 0, 10, 10, 2, "#0000ff")
          p.fillCircle(100, 40, 8, "#ffffff")
          p.text("Hi", 4, 4, { color: "#ffffff", fontSize: 12 })
        }}
      />
      <Button onClick={() => { setFillColor("#0000ff"); canvasRef?.repaint() }}>Blue</Button>
    </Column>
  )
}
`
	tt := ui.NewTester(ViewFuncSource(src), 200, 160)
	defer tt.Close()

	img := tt.Image()
	// Check background red pixel inside the canvas outside the green triangle (e.g. x=5, y=60)
	c := img.RGBAAt(5, 60)
	if c.R < 200 || c.G > 50 || c.B > 50 {
		t.Fatalf("expected red canvas fill at (5,60), got %+v", c)
	}
	// Check green triangle pixel (x=50, y=30)
	cTri := img.RGBAAt(50, 30)
	if cTri.G < 200 || cTri.R > 50 {
		t.Fatalf("expected green path fill at (50,30), got %+v", cTri)
	}

	// Click Blue -> updates signal + calls canvasRef.repaint()
	if err := tt.Click("Blue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	img2 := tt.Image()
	c2 := img2.RGBAAt(5, 60)
	if c2.B < 200 || c2.R > 50 {
		t.Fatalf("expected blue canvas fill after repaint at (5,60), got %+v", c2)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

type customCardProps struct {
	Heading string `json:"heading"`
	Value   string `json:"value,omitempty"`
}

func TestCustomGoComponentInTSX(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { CustomCard } from "mygo/go"

export default function App() {
  const [text, setText] = createSignal("initial")
  const [pings, setPings] = createSignal(0)
  return (
    <Column>
      <Text>State: {text()} / Pings: {pings()}</Text>
      <CustomCard heading="Go Widget" value={text} onPing={(n: number) => setPings(p => p + n)}>
        <Text>Child Inside Go Widget</Text>
      </CustomCard>
    </Column>
  )
}
`
	app := New(Options{Source: src})
	defer app.Close()

	TypedComponent[customCardProps](app, "CustomCard", func(p Props) {
		valSig := p.StringSignal("value", "")
		onPing := p.Callback("onPing")
		col := ui.Column()
		p.ApplyCommon(col)
		col.Children(func() {
			ui.Text(p.StringFunc("heading"))
			ui.TextInput(valSig).Label("GoInput")
			ui.Button("PingGo").OnClick(func() {
				if onPing != nil {
					onPing(3)
				}
			})
			p.MountChildren()
		})
	})

	tt := ui.NewTester(app.ViewFunc(), 400, 300)
	defer tt.Close()

	for _, want := range []string{"State: initial / Pings: 0", "Go Widget", "Child Inside Go Widget"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q; texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click("PingGo"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("State: initial / Pings: 3") {
		t.Fatalf("Go component callback did not update TSX signal; texts=%q", tt.Texts())
	}
	if err := tt.Focus("GoInput"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Type("!")
	if !tt.HasText("State: initial! / Pings: 3") {
		t.Fatalf("Go component two-way signal did not sync to TSX; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}
