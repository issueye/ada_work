package tailwind

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func pixelAt(tt *ui.Tester, x, y int) color.RGBA {
	r, g, b, a := tt.Image().At(x, y).RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
}

func TestHoverTransitionRendering(t *testing.T) {
	view := func() {
		ui.Box().Style(
			Class("w-full h-full items-center justify-center bg-white"),
		).Children(func() {
			ui.Box().Style(
				Class("w-16 h-10 rounded-lg bg-pink-500 hover:bg-sky-500 transition duration-200 ease-out"),
			)
		})
	}
	tt := ui.NewTester(view, 240, 160)
	defer tt.Close()

	pink := color.RGBA{R: 0xEC, G: 0x48, B: 0x99, A: 0xFF}
	sky := color.RGBA{R: 0x0E, G: 0xA5, B: 0xE9, A: 0xFF}

	if got := pixelAt(tt, 120, 80); got != pink {
		t.Fatalf("initial center pixel = %v, want pink-500 %v", got, pink)
	}

	tt.MoveTo(ui.Point{X: 120, Y: 80})
	tt.Advance(260 * time.Millisecond)
	if got := pixelAt(tt, 120, 80); got != sky {
		t.Fatalf("hovered center pixel = %v, want sky-500 %v", got, sky)
	}

	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Advance(260 * time.Millisecond)
	if got := pixelAt(tt, 120, 80); got != pink {
		t.Fatalf("center pixel after leaving = %v, want pink-500 %v", got, pink)
	}
}

func TestRenderUtilitiesAndWhen(t *testing.T) {
	active := ui.NewSignal(false)
	view := func() {
		ui.Column().Style(Class("w-full h-full gap-2 p-4 bg-cream")).Children(func() {
			lbl := ui.Text("Hello Tailwind")
			Style(lbl, "text-ink text-lg font-bold")
			lbl.Style(s.When(active.Get, Class("opacity-50")))

			ui.Box().Style(
				Class("w-10 h-6 rounded-md bg-white"),
				s.When(active.Get, Class("bg-mint-500")),
			)
		})
	}
	tt := ui.NewTester(view, 240, 160)
	defer tt.Close()

	if !tt.HasText("Hello Tailwind") {
		t.Fatalf("rendered texts = %q, want Hello Tailwind", tt.Texts())
	}
	textRect, ok := tt.Find("Hello Tailwind")
	if !ok {
		t.Fatal("text not found")
	}
	// The box follows the text with gap-2 (8 DIP) in a column padded 16 DIP.
	boxCenterX := 16 + 20
	boxCenterY := int(textRect.Y+textRect.H) + 8 + 12
	if got := pixelAt(tt, boxCenterX, boxCenterY); got != (color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}) {
		t.Fatalf("box pixel before toggle = %v, want white", got)
	}

	active.Set(true)
	tt.Frame()
	mint := color.RGBA{R: 0x2F, G: 0xBF, B: 0x97, A: 0xFF}
	if got := pixelAt(tt, boxCenterX, boxCenterY); got != mint {
		t.Fatalf("box pixel after toggle = %v, want mint-500 %v", got, mint)
	}
}

func TestPressedAndFocusStatesApply(t *testing.T) {
	mint := color.RGBA{R: 0x2F, G: 0xBF, B: 0x97, A: 0xFF}
	sky := color.RGBA{R: 0x0E, G: 0xA5, B: 0xE9, A: 0xFF}

	t.Run("pressed", func(t *testing.T) {
		view := func() {
			ui.Box().Style(Class("w-full h-full items-center justify-center bg-white")).Children(func() {
				el := ui.Box().Style(Class("w-16 h-10 bg-pink-500 pressed:bg-mint-500 transition"))
				el.OnClick(func() {})
			})
		}
		tt := ui.NewTester(view, 240, 160)
		defer tt.Close()

		tt.MoveTo(ui.Point{X: 120, Y: 80})
		tt.Frame()
		tt.Press(ui.Point{X: 120, Y: 80}, 0)
		tt.Frame()
		tt.Advance(220 * time.Millisecond)
		if got := pixelAt(tt, 120, 80); got != mint {
			t.Fatalf("pressed pixel = %v, want mint-500 %v", got, mint)
		}
		tt.Release(ui.Point{X: 120, Y: 80})
	})

	t.Run("focus", func(t *testing.T) {
		focused := ui.NewSignal(false)
		view := func() {
			ui.Box().Style(Class("w-full h-full items-center justify-center bg-white")).Children(func() {
				el := ui.Box().Style(Class("w-16 h-10 bg-pink-500 focus:bg-sky-500 transition"))
				el.Focusable()
				el.FocusBind(focused, true)
			})
		}
		tt := ui.NewTester(view, 240, 160)
		defer tt.Close()

		focused.Set(true)
		tt.Advance(220 * time.Millisecond)
		if got := pixelAt(tt, 120, 80); got != sky {
			t.Fatalf("focused pixel = %v, want sky-500 %v", got, sky)
		}
	})
}

func TestFlexOneEqualWidths(t *testing.T) {
	view := func() {
		ui.Row().Style(Class("w-full h-full gap-0")).Children(func() {
			ui.Box().Style(Class("flex-1 h-full bg-pink-500"))
			ui.Box().Style(Class("flex-1 h-full bg-sky-500"))
		})
	}
	tt := ui.NewTester(view, 200, 40)
	defer tt.Close()

	pink := color.RGBA{R: 0xEC, G: 0x48, B: 0x99, A: 0xFF}
	sky := color.RGBA{R: 0x0E, G: 0xA5, B: 0xE9, A: 0xFF}
	if got := pixelAt(tt, 50, 20); got != pink {
		t.Fatalf("left half pixel = %v, want pink-500 %v", got, pink)
	}
	if got := pixelAt(tt, 150, 20); got != sky {
		t.Fatalf("right half pixel = %v, want sky-500 %v", got, sky)
	}
}

func TestWidthTransition(t *testing.T) {
	progress := ui.NewSignal(float32(25))
	view := func() {
		ui.Box().Style(Class("w-full h-full bg-white")).Children(func() {
			ui.Box().Style(Class("w-full h-4 bg-white")).Children(func() {
				ui.Box().
					Style(Class("h-full bg-pink-500 transition-width duration-200 ease-out")).
					Style(s.Width(func() s.Length { return s.Percent(progress.Get()) }))
			})
		})
	}
	tt := ui.NewTester(view, 200, 40)
	defer tt.Close()

	pink := color.RGBA{R: 0xEC, G: 0x48, B: 0x99, A: 0xFF}
	white := color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	if got := pixelAt(tt, 125, 8); got != white {
		t.Fatalf("pixel at 125 before change = %v, want white", got)
	}
	if got := pixelAt(tt, 25, 8); got != pink {
		t.Fatalf("pixel at 25 before change = %v, want pink-500 %v", got, pink)
	}

	progress.Set(75)
	tt.Advance(260 * time.Millisecond)
	if got := pixelAt(tt, 125, 8); got != pink {
		t.Fatalf("pixel at 125 after width transition = %v, want pink-500 %v", got, pink)
	}
}

func TestGroupHelperHover(t *testing.T) {
	view := func() {
		ui.Box().Style(Class("w-full h-full items-center justify-center bg-white")).Children(func() {
			Group(ui.Box(), "w-24 h-12 rounded-lg bg-pink-100 items-center justify-center").Children(func() {
				ui.Box().Style(Class("w-12 h-6 rounded-md bg-pink-500 group-hover:bg-sky-500 transition duration-200 ease-out"))
			})
		})
	}
	tt := ui.NewTester(view, 240, 160)
	defer tt.Close()

	pink := color.RGBA{R: 0xEC, G: 0x48, B: 0x99, A: 0xFF}
	sky := color.RGBA{R: 0x0E, G: 0xA5, B: 0xE9, A: 0xFF}
	if got := pixelAt(tt, 120, 80); got != pink {
		t.Fatalf("initial child pixel = %v, want pink-500 %v", got, pink)
	}
	tt.MoveTo(ui.Point{X: 120, Y: 80})
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	if got := pixelAt(tt, 120, 80); got != sky {
		t.Fatalf("group-hover child pixel = %v, want sky-500 %v", got, sky)
	}
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	if got := pixelAt(tt, 120, 80); got != pink {
		t.Fatalf("child pixel after leaving group = %v, want pink-500 %v", got, pink)
	}
}
