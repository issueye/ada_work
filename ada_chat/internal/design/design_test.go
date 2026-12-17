package design

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
)

// contrast 是 WCAG 2.x 的相对亮度对比度。
func contrast(a, b ui.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	lum := func(c ui.Color) float64 {
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	la, lb := lum(a), lum(b)
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

func TestAccessibleTokenContrast(t *testing.T) {
	light, dark := Theme().Config().Tokens(false), Theme().Config().Tokens(true)
	cases := []struct {
		name string
		tk   *lobetheme.Tokens
		fg   ui.Color
		bg   ui.Color
		want float64
	}{
		{"light tertiary/page", light, light.TextTertiary, light.BgLayout, 4.5},
		{"light tertiary/panel", light, light.TextTertiary, light.BgContainer, 4.5},
		{"light placeholder/panel", light, light.TextPlaceholder, light.BgContainer, 4.5},
		{"light error/panel", light, light.Error, light.BgContainer, 4.5},
		{"light error/tag bg", light, light.Error, light.ErrorBg, 4.5},
		{"light warning/panel", light, light.Warning, light.BgContainer, 4.5},
		{"light success/panel", light, light.Success, light.BgContainer, 4.5},
		{"light info/panel", light, light.Info, light.BgContainer, 4.5},
		{"dark placeholder/panel", dark, dark.TextPlaceholder, dark.BgContainer, 4.5},
		{"dark placeholder/elevated", dark, dark.TextPlaceholder, dark.BgElevated, 4.5},
		{"dark gray tag/panel", dark, dark.GrayActive, dark.BgContainer, 4.5},
		{"dark error/elevated", dark, dark.Error, dark.BgElevated, 4.5},
		{"dark error/tag bg", dark, dark.Error, dark.ErrorBg, 4.5},
		{"primary light", light, light.PrimaryForeground, light.Primary, 4.5},
		{"primary dark", dark, dark.PrimaryForeground, dark.Primary, 4.5},
	}
	for _, c := range cases {
		if got := contrast(c.fg, c.bg); got < c.want {
			t.Errorf("%s: %.2f:1 < %.1f:1", c.name, got, c.want)
		}
	}
}

func TestSpacingAndTypeBaseline(t *testing.T) {
	// 防止有人把基线改回 10/11 或 14 这类手工值。
	if SpaceMD != 6 || Space2XL != 16 || Space3XL != 24 {
		t.Fatalf("spacing baseline changed: %v/%v/%v", SpaceMD, Space2XL, Space3XL)
	}
	if FontCaption != 12 || FontBody != 14 || FontHeading != 18 {
		t.Fatalf("type baseline changed: %v/%v/%v", FontCaption, FontBody, FontHeading)
	}
}

// TestAccentPresetsStayReadable 守住每个主色调:按钮前景在主色/悬停/按下三态都 ≥4.5:1,
// 套装里的主色淡底上图标 ≥3:1(非文本),并且 AccentOf 能从已应用令牌反查回原 key。
func TestAccentPresetsStayReadable(t *testing.T) {
	if len(Presets()) < 6 {
		t.Fatalf("主色调预设太少: %v", Presets())
	}
	for _, p := range Presets() {
		for _, dark := range []bool{false, true} {
			tk := ConfigFor(p.Key).Tokens(dark)
			states := []struct {
				name string
				fg   ui.Color
				bg   ui.Color
			}{
				{"primary", tk.PrimaryForeground, tk.Primary},
				{"hover", tk.PrimaryForeground, tk.PrimaryHover},
				{"active", tk.PrimaryForeground, tk.PrimaryActive},
			}
			for _, s := range states {
				if got := contrast(s.fg, s.bg); got < 4.5 {
					t.Errorf("%s dark=%v %s: %.2f:1 < 4.5", p.Key, dark, s.name, got)
				}
			}
			// 头像/插件图标:主色线形图标放在 14% 主色淡底上(合成到面板底)。
			base := tk.BgContainer
			if dark {
				base = tk.BgLayout
			}
			surface := lobetheme.Mix(base, tk.Primary, 0.14)
			if got := contrast(tk.Primary, surface); got < 3.0 {
				t.Errorf("%s dark=%v 图标淡底: %.2f:1 < 3.0", p.Key, dark, got)
			}
			if got := AccentOf(tk); got != p.Key {
				t.Errorf("AccentOf(%s dark=%v) = %q", p.Key, dark, got)
			}
			if got := AccentHex(p.Key, dark); !strings.EqualFold(got, hexOf(tk.Primary)) {
				t.Errorf("AccentHex(%s dark=%v) = %q, want %s", p.Key, dark, got, hexOf(tk.Primary))
			}
			if got := FlatTokensOf(tk)["accent"]; got != hexOf(tk.Primary) {
				t.Errorf("%s dark=%v FlatTokens accent = %v, want %v", p.Key, dark, got, hexOf(tk.Primary))
			}
		}
	}
	if NormalizeAccent("") != DefaultAccent || NormalizeAccent("nope") != DefaultAccent || NormalizeAccent("blue") != "blue" {
		t.Fatalf("NormalizeAccent 不符合预期")
	}
}

func hexOf(c ui.Color) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', digits[c.R>>4], digits[c.R&15], digits[c.G>>4], digits[c.G&15], digits[c.B>>4], digits[c.B&15]}
	return string(b)
}
