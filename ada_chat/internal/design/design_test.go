package design

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
	onevra "github.com/oneo-me/onevra/source/theme"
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
// 输入/按钮边界在暖白、侧栏底、输入底与主色淡底上达到非文本 3:1；说明性文字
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

// TestOnevraIsTheDefaultAppearance 守住这次 UI 改造的基线:
// 默认主色、明暗结构色、原生主题和插件扁平令牌都来自 Onevra 调色板,
// 而不是旧的冷灰 + 墨黑按钮。语义 success 允许为 AA 文字对比度在原色相上压深。
func TestOnevraIsTheDefaultAppearance(t *testing.T) {
	if DefaultAccent != "terracotta" || AccentLabel(DefaultAccent) != "赤陶" {
		t.Fatalf("默认主色应为 Onevra 赤陶, got %q / %q", DefaultAccent, AccentLabel(DefaultAccent))
	}
	// 老版本持久化的 ink 不再保留成第二套冷黑主题,自然迁移到 Onevra 默认外观。
	if got := NormalizeAccent("ink"); got != DefaultAccent {
		t.Fatalf("legacy ink accent normalized to %q, want %q", got, DefaultAccent)
	}
	if got := NormalizeAccent(""); got != DefaultAccent {
		t.Fatalf("empty accent normalized to %q", got)
	}
	for _, dark := range []bool{false, true} {
		palette := onevra.Palette(dark)
		tk := Config().Tokens(dark)
		checks := []struct {
			name string
			got  ui.Color
			want ui.Color
		}{

			{"selected fill", tk.FillTertiary, palette.SurfaceHover},
			{"pressed fill", tk.Fill, palette.SurfacePressed},
			{"border", tk.Border, palette.Border},
			{"text", tk.Text, palette.Text},
			{"muted text", tk.TextSecondary, palette.TextMuted},
			{"accent", tk.Primary, palette.Accent},
			{"accent hover", tk.PrimaryHover, palette.AccentHover},
			{"accent pressed", tk.PrimaryActive, palette.AccentPressed},
			{"accent ink", tk.PrimaryForeground, palette.AccentText},
			{"danger", tk.Error, palette.Danger},
			{"warning", tk.Warning, palette.Warning},
		}
		if dark {
			checks = append(checks, struct {
				name string
				got  ui.Color
				want ui.Color
			}{"success", tk.Success, palette.Success})
		}
		for _, c := range checks {
			if c.got != c.want {
				t.Errorf("dark=%v %s = %s, want Onevra palette %s", dark, c.name, hexOf(c.got), hexOf(c.want))
			}
		}
		if tk.Dark != dark {
			t.Errorf("dark=%v token flag = %v", dark, tk.Dark)
		}
		// Onevra 原生主题(实际组件读取的 c.Theme()):强调色、背景、圆角、字号同步,
		// 这样同一帧里的原生 mui 控件与实际 Onevra 组件不会各画各的。
		native := Config().Theme(dark)
		if native.Accent != palette.Accent || native.Background != tk.BgLayout || native.Text != palette.Text {
			t.Errorf("dark=%v native theme diverged from Onevra palette: %+v", dark, native)
		}
		if native.Radius != 8 || native.FontSize != 14 {
			t.Errorf("dark=%v native radius/font = %v/%v, want Onevra 8/14", dark, native.Radius, native.FontSize)
		}
		// info 不再引入独立蓝色:它跟随主色,插件和宿主提示保持同一套暖色语言。
		if tk.Info != tk.Primary || tk.InfoText != tk.Primary {
			t.Errorf("dark=%v info tokens should follow accent: info=%s accent=%s", dark, hexOf(tk.Info), hexOf(tk.Primary))
		}
		flat := FlatTokens(dark)
		if flat["accent"] != hexOf(palette.Accent) || flat["bg"] != hexOf(tk.BgLayout) || flat["info"] != hexOf(palette.Accent) {
			t.Errorf("dark=%v flat tokens not on Onevra palette: accent=%v bg=%v info=%v", dark, flat["accent"], flat["bg"], flat["info"])
		}
	}
}

// TestSurfaceLayerContrast 守住对话区与外部区域的层次差:外部底(BgLayout)
// 与对话卡(BgContainer)、消息三档(用户气泡/汇报卡/状态行)与对话卡及
// 彼此之间都要有可感知的明度步进,不能退回几乎同色只靠细线分界;
// 三档上的正文/次级文字保持 AA。
func TestSurfaceLayerContrast(t *testing.T) {
	for _, accent := range Presets() {
		for _, dark := range []bool{false, true} {
			tk := ConfigFor(accent.Key).Tokens(dark)
			if got := contrast(tk.BgLayout, tk.BgContainer); got < 1.18 {
				t.Errorf("%s dark=%v 外部底/对话卡层次 %.3f:1 < 1.18", accent.Key, dark, got)
			}
			bubble, _ := UserBubbleSurface(tk)
			report := ReportSurface(tk)
			status := StatusSurface(tk)
			if got := contrast(bubble, tk.BgContainer); got < 1.10 {
				t.Errorf("%s dark=%v 用户气泡/对话卡层次 %.3f:1 < 1.10", accent.Key, dark, got)
			}
			// 汇报卡与对话卡同为近白/暖炭,层次靠描边+左侧主色竖条:
			// 守主色竖条对卡底的非文本对比,而不是底色明度差。
			if got := contrast(tk.Primary, report); got < 3 {
				t.Errorf("%s dark=%v 汇报竖条/卡底 %.3f:1 < 3", accent.Key, dark, got)
			}
			if got := contrast(status, tk.BgContainer); got < 1.04 {
				t.Errorf("%s dark=%v 状态行/对话卡层次 %.3f:1 < 1.04", accent.Key, dark, got)
			}
			if got := contrast(bubble, status); got < 1.05 {
				t.Errorf("%s dark=%v 用户气泡/状态行层次 %.3f:1 < 1.05", accent.Key, dark, got)
			}
			for name, bg := range map[string]ui.Color{"用户气泡": bubble, "汇报卡": report, "状态行": status} {
				if got := contrast(tk.Text, bg); got < 4.5 {
					t.Errorf("%s dark=%v 正文/%s %.3f:1 < 4.5", accent.Key, dark, name, got)
				}
				// 次级文字只出现在汇报卡(用时)与状态行;用户气泡正文是 tk.Text。
				if name != "用户气泡" {
					if got := contrast(tk.TextSecondary, bg); got < 4.5 {
						t.Errorf("%s dark=%v 次级文字/%s %.3f:1 < 4.5", accent.Key, dark, name, got)
					}
				}
			}
		}
	}
}
