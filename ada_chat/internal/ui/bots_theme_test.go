package ui

import (
	"github.com/egoist/mygo/style"
	"math"
	"testing"

	lobetheme "ada_chat/internal/theme"
)

func luminance(c style.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func ratio(a, b style.Color) float64 {
	la, lb := luminance(a), luminance(b)
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

// TestBotAccentContrast 守住身份色两档(靛蓝/中性):头像图标对
// 14% 同色底必须 ≥4:1(浅)/≥5:1(暗)。UED 批4 前的五色相
// 亮色板在浅色下只有 1.65–2.21:1。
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

// TestBotAccentLegacyMigration 守住 UED 批4 存量迁移:旧饱和
// 身份色渲染时只落靛蓝/中性两档,不再出现五色相;未登记的
// 自定义色原样保留(用户自选)。存档不改写,回退即恢复。
func TestBotAccentLegacyMigration(t *testing.T) {
	light, dark := lobetheme.Light(), lobetheme.Dark()
	allowed := map[style.Color]bool{
		style.Hex("#4653B8"): true, style.Hex("#4A4A52"): true,
		style.Hex("#9AA5FF"): true, style.Hex("#A7ABB3"): true,
	}
	for _, legacy := range []string{
		"#7858f9", "#eb2f96", "#1677ff", "#13c2c2",
		"#faad14", "#52c41a", "#f88c13", "#383838",
		"#5e6ad2", "#62626a", "",
	} {
		if got := botAccentColor(light, legacy); !allowed[got] {
			t.Errorf("存量色 %q 浅色渲染 = %v,不在靛蓝/中性两档", legacy, got)
		}
		if got := botAccentColor(dark, legacy); !allowed[got] {
			t.Errorf("存量色 %q 深色渲染 = %v,不在靛蓝/中性两档", legacy, got)
		}
	}
	if got := botAccentColor(light, "#123456"); got != style.Hex("#123456") {
		t.Errorf("未登记自定义色应原样保留, got %v", got)
	}
	for _, g := range botGlyphs {
		if g.color != "#5e6ad2" && g.color != "#62626a" {
			t.Errorf("图标 %s 身份色 %q 不在中性+靛蓝两档", g.key, g.color)
		}
	}
}
