package headless

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// HSVA stores hue in degrees and saturation, value and alpha as fractions.
type HSVA struct{ H, S, V, A float64 }

func toColorHSVA(c style.Color) HSVA {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	d := hi - lo
	var h float64
	switch {
	case d == 0:
	case hi == r:
		h = 60 * math.Mod((g-b)/d, 6)
	case hi == g:
		h = 60 * ((b-r)/d + 2)
	default:
		h = 60 * ((r-g)/d + 4)
	}
	if h < 0 {
		h += 360
	}
	sat := 0.0
	if hi > 0 {
		sat = d / hi
	}
	return HSVA{h, sat, hi, float64(c.A) / 255}
}

func (x HSVA) clamp() HSVA {
	x.S = max(0, min(1, x.S))
	x.V = max(0, min(1, x.V))
	x.A = max(0, min(1, x.A))
	return x
}

func (x HSVA) Color() style.Color {
	c := x.V * x.S
	h := math.Mod(x.H, 360) / 60
	y := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch {
	case h < 1:
		r, g = c, y
	case h < 2:
		r, g = y, c
	case h < 3:
		g, b = c, y
	case h < 4:
		g, b = y, c
	case h < 5:
		r, b = y, c
	default:
		r, b = c, y
	}
	m := x.V - c
	byte8 := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) }
	return style.RGBA(byte8(r+m), byte8(g+m), byte8(b+m), float32(x.A))
}

func ColorHex(c style.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

type ColorPickerParts struct {
	Root  ui.Element
	color *ui.Signal[style.Color]
	hsv   *ui.Signal[HSVA]
}

// ColorPicker retains hue even when a gray or black RGB value cannot encode it.
func ColorPicker(color *ui.Signal[style.Color], label string) ColorPickerParts {
	root := ui.Column().Role(ui.RoleGroup)
	if label != "" {
		root.Label(label)
	}
	hsv := ui.NewSignal(toColorHSVA(color.Peek()))
	ui.Watch(color.Get, func(next, _ style.Color) {
		if hsv.Peek().Color() != next {
			hsv.Set(toColorHSVA(next))
		}
	})
	return ColorPickerParts{root, color, hsv}
}

func (p ColorPickerParts) HSVA() HSVA { return p.hsv.Get() }
func (p ColorPickerParts) choose(x HSVA) {
	x = x.clamp()
	p.hsv.Set(x)
	p.color.Set(x.Color())
}

func (p ColorPickerParts) Area() ui.Element {
	hsv := p.hsv
	sq := ui.Box().Focusable().Role(ui.RoleSlider).Label("Saturation").Step(1)
	sq.Range(0, 100, func() float64 { return math.Round(hsv.Get().S * 100) })
	sq.OnPointer(func(ev ui.PointerEvent) {
		bounds := sq.LayoutBounds()
		sqW, sqH := bounds.W, bounds.H
		if ev.Kind == ui.PointerCancel || ev.Button != 0 || sqW <= 0 || sqH <= 0 {
			return
		}
		x := hsv.Peek()
		p.choose(HSVA{x.H, float64(ev.X / sqW), 1 - float64(ev.Y/sqH), x.A})
	})
	sq.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		x := hsv.Peek()
		switch k.Key {
		case ui.KeyRight:
			x.S += 0.01
		case ui.KeyLeft:
			x.S -= 0.01
		case ui.KeyUp:
			x.V += 0.01
		case ui.KeyDown:
			x.V -= 0.01
		default:
			return false
		}
		p.choose(x)
		return true
	})

	return sq
}

type ColorChannel struct {
	Element  ui.Element
	Fraction func() float64
}

func (p ColorPickerParts) Hue(thumbDiameter float32) ColorChannel {
	return colorChannel("Hue", 360, thumbDiameter, func() float64 { return p.HSVA().H }, func(h float64) {
		x := p.hsv.Peek()
		x.H = h
		p.choose(x)
	})
}

func (p ColorPickerParts) Opacity(thumbDiameter float32) ColorChannel {
	return colorChannel("Opacity", 1, thumbDiameter, func() float64 { return p.HSVA().A }, func(a float64) {
		x := p.hsv.Peek()
		x.A = a
		p.choose(x)
	})
}

func colorChannel(name string, maxVal float64, thumbDiam float32, get func() float64, set func(float64)) ColorChannel {
	el := ui.Box().Focusable().Role(ui.RoleSlider).Label(name).Step(maxVal / 100)
	el.Range(0, maxVal, get)
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerCancel || ev.Button != 0 {
			return
		}
		usable := max(el.LayoutBounds().W-thumbDiam, 1)
		set(maxVal * float64(max(0, min((ev.X-thumbDiam/2)/usable, 1))))
	})
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		v := get()
		switch k.Key {
		case ui.KeyRight, ui.KeyUp:
			v = min(maxVal, v+maxVal/100)
		case ui.KeyLeft, ui.KeyDown:
			v = max(0, v-maxVal/100)
		default:
			return false
		}
		set(v)
		return true
	})

	return ColorChannel{el, func() float64 { return get() / maxVal }}
}

// HexInput keeps incomplete edits until blur and follows external replacements.
func (p ColorPickerParts) HexInput() *ui.TextInputElement {
	text := ui.NewSignal(ColorHex(p.color.Peek()))
	editor := Input(text)
	editor.Label("Hex")
	editor.OnChange(func() {
		if v, err := style.ParseHex(text.Peek()); err == nil {
			p.color.Set(v)
		}
	})
	ui.Watch(p.color.Get, func(v, _ style.Color) {
		if typed, err := style.ParseHex(text.Peek()); err != nil || typed != v {
			text.Set(ColorHex(v))
		}
	})
	editor.OnFocus(func(on bool) {
		if !on {
			text.Set(ColorHex(p.color.Peek()))
		}
	})
	return editor
}

func (p ColorPickerParts) Swatch(label string, v style.Color) ui.Element {
	return Button(label).Checked(func() bool { return p.color.Get() == v }).OnClick(func() { p.color.Set(v) })
}

// ColorWell opens a custom panel with a live hexadecimal summary.
func ColorWell(color *ui.Signal[style.Color], label string) PickerPopup {
	return pickerPopup(label, ui.NewMemo(func() string { return ColorHex(color.Get()) }), ui.RoleColorWell)
}
