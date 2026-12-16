package ui

import (
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
)

func luminance(c mui.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func ratio(a, b mui.Color) float64 {
	la, lb := luminance(a), luminance(b)
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

// TestBotAccentContrast 守住 8 个身份色:头像图标对 14% 同色底必须 ≥4:1(浅)/≥5:1(暗)。
// 原来的亮色板在浅色下只有 1.65–2.02:1,暗色 #383838 只有 1.71:1。
func TestBotAccentContrast(t *testing.T) {
	light, dark := lobetheme.Light(), lobetheme.Dark()
	minLight, minDark := 99.0, 99.0
	for _, g := range botGlyphs {
		la, da := botAccentColor(light, g.color), botAccentColor(dark, g.color)
		lr := ratio(la, lobetheme.Mix(light.BgLayout, la, 0.14))
		dr := ratio(da, lobetheme.Mix(dark.BgLayout, da, 0.14))
		if lr < 4.0 {
			t.Errorf("%s light contrast %.2f < 4.0", g.label, lr)
		}
		if dr < 5.0 {
			t.Errorf("%s dark contrast %.2f < 5.0", g.label, dr)
		}
		minLight, minDark = math.Min(minLight, lr), math.Min(minDark, dr)
	}
	t.Logf("bot accent minimum: light %.2f, dark %.2f", minLight, minDark)
}
