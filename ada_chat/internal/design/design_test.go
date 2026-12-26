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

// TestInteractiveBoundariesAndTintedTextContrast 守住第一轮 UI 评审后的新基线：
// 输入/按钮边界在主区、侧栏底、输入底与选中淡底上达到非文本 3:1；说明性文字
// 即使落在任一所选主色的淡底上，也仍有 4.5:1。装饰性边框/分隔线不在此约束内。
func TestInteractiveBoundariesAndTintedTextContrast(t *testing.T) {
	for _, accent := range Presets() {
		for _, dark := range []bool{false, true} {
			tk := ConfigFor(accent.Key).Tokens(dark)
			bgs := []struct {
				name string
				bg   ui.Color
			}{
				{"page", tk.BgLayout}, {"surface", tk.BgContainer}, {"selected", tk.PrimaryBg},
			}
			for _, b := range bgs {
				if got := contrast(ControlBorder(tk), b.bg); got < 3.0 {
					t.Errorf("%s dark=%v 控件边界/%s: %.2f:1 < 3.0", accent.Key, dark, b.name, got)
				}
				if got := contrast(ControlBorderHover(tk), b.bg); got <= contrast(ControlBorder(tk), b.bg) {
					t.Errorf("%s dark=%v 悬停边界应比静息边界更深/更亮: %.2f vs %.2f", accent.Key, dark,
						contrast(ControlBorderHover(tk), b.bg), contrast(ControlBorder(tk), b.bg))
				}
				for _, text := range []struct {
					name string
					fg   ui.Color
				}{{"description", tk.TextDescription}, {"tertiary", tk.TextTertiary}} {
					if got := contrast(text.fg, b.bg); got < 4.5 {
						t.Errorf("%s dark=%v %s/%s: %.2f:1 < 4.5", accent.Key, dark, text.name, b.name, got)
					}
				}
			}
			fill := DisabledActionSurface(tk)
			if got := contrast(fill, tk.BgContainer); got < 1.15 {
				t.Errorf("%s dark=%v 禁用发送键轨道应与表面可区分: %.2f:1", accent.Key, dark, got)
			}
			if got := contrast(tk.TextTertiary, fill); got < 3.0 {
				t.Errorf("%s dark=%v 禁用发送键图标仍应可辨: %.2f:1", accent.Key, dark, got)
			}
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

// TestPlainGrayIsTheDefaultAppearance 守住去 AI 味基线:默认靛蓝强调色、
// 中性灰阶五档、圆角上限 6、阴影透明;旧赤陶预设保留(已保存偏好不迁移),
// 皮肤包口径见 skins.go(保留作者 palette)。
func TestPlainGrayIsTheDefaultAppearance(t *testing.T) {
	if DefaultAccent != "indigo" || AccentLabel(DefaultAccent) != "靛蓝" {
		t.Fatalf("默认强调色应为靛蓝, got %q / %q", DefaultAccent, AccentLabel(DefaultAccent))
	}
	if got := NormalizeAccent("ink"); got != DefaultAccent {
		t.Fatalf("legacy ink accent normalized to %q, want %q", got, DefaultAccent)
	}
	if got := NormalizeAccent("terracotta"); got != "terracotta" {
		t.Fatalf("旧赤陶偏好应保留, got %q", got)
	}
	if got := NormalizeAccent(""); got != DefaultAccent {
		t.Fatalf("empty accent normalized to %q", got)
	}
	want := map[bool]map[string]string{
		false: {"side": "#f5f5f6", "main": "#ffffff", "border": "#e4e4e7",
			"text": "#1b1b1e", "sec": "#62626a", "ter": "#9b9ba2", "accent": "#5e6ad2"},
		true: {"side": "#141517", "main": "#1a1b1d", "border": "#28292c",
			"text": "#ececf0", "sec": "#a8a8b0", "ter": "#6e6e76", "accent": "#828fff"},
	}
	for _, dark := range []bool{false, true} {
		tk := Config().Tokens(dark)
		got := map[string]string{
			"side": hexOf(tk.BgLayout), "main": hexOf(tk.BgContainer),
			"border": hexOf(tk.Border), "text": hexOf(tk.Text),
			"sec": hexOf(tk.TextSecondary), "ter": hexOf(tk.TextQuaternary),
			"accent": hexOf(tk.Primary),
		}
		for k, v := range want[dark] {
			if got[k] != v {
				t.Errorf("dark=%v %s = %s, want %s", dark, k, got[k], v)
			}
		}
		if tk.BorderRadius > 6 || tk.BorderRadiusLG > 6 || tk.BorderRadiusSM > 6 {
			t.Errorf("dark=%v 圆角上限 6: %v/%v/%v", dark, tk.BorderRadius, tk.BorderRadiusLG, tk.BorderRadiusSM)
		}
		if tk.Shadow.A != 0 {
			t.Errorf("dark=%v 阴影令牌应透明, got %v", dark, tk.Shadow)
		}
		native := Config().Theme(dark)
		if native.Accent != tk.Primary || native.Background != tk.BgLayout || native.Text != tk.Text {
			t.Errorf("dark=%v native theme diverged: %+v", dark, native)
		}
		if native.Radius != 6 || native.FontSize != 14 {
			t.Errorf("dark=%v native radius/font = %v/%v, want 6/14", dark, native.Radius, native.FontSize)
		}
		if tk.Info != tk.Primary || tk.InfoText != tk.Primary {
			t.Errorf("dark=%v info 应跟随强调色", dark)
		}
		flat := FlatTokens(dark)
		if flat["accent"] != want[dark]["accent"] || flat["bg"] != want[dark]["side"] {
			t.Errorf("dark=%v flat tokens: accent=%v bg=%v", dark, flat["accent"], flat["bg"])
		}
	}
}

// TestSurfaceLayerContrast 守住去 AI 味层次:侧栏/主区靠发丝线与一档灰差
// 分界(不再要求大明度步进);用户气泡一档浅灰、选中一档灰、悬停更浅;
// 气泡与选中行上正文保持 AA;强调色对主区/侧栏可辨(模式标识/未读点)。
func TestSurfaceLayerContrast(t *testing.T) {
	for _, accent := range Presets() {
		for _, dark := range []bool{false, true} {
			tk := ConfigFor(accent.Key).Tokens(dark)
			if tk.BgLayout == tk.BgContainer {
				t.Errorf("%s dark=%v 侧栏与主区不应同色", accent.Key, dark)
			}
			bubble, border := UserBubbleSurface(tk)
			if border.A != 0 {
				t.Errorf("%s dark=%v 用户气泡应无描边", accent.Key, dark)
			}
			if got := contrast(tk.Text, bubble); got < 4.5 {
				t.Errorf("%s dark=%v 正文/用户气泡 %.3f:1 < 4.5", accent.Key, dark, got)
			}
			sel, hov := SelectedSurface(tk), HoverSurface(tk)
			if sel == hov || sel == tk.BgLayout {
				t.Errorf("%s dark=%v 选中/悬停/侧栏应三档可分", accent.Key, dark)
			}
			if got := contrast(tk.Text, sel); got < 4.5 {
				t.Errorf("%s dark=%v 正文/选中行 %.3f:1 < 4.5", accent.Key, dark, got)
			}
			if got := contrast(tk.Primary, tk.BgContainer); got < 3 {
				t.Errorf("%s dark=%v 强调色/主区 %.3f:1 < 3", accent.Key, dark, got)
			}
			if got := contrast(tk.Primary, tk.BgLayout); got < 3 {
				t.Errorf("%s dark=%v 强调色/侧栏 %.3f:1 < 3", accent.Key, dark, got)
			}
		}
	}
}
