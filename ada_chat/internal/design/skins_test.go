package design

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	sk "ada_chat/internal/skins"
)

func TestEmbeddedBowelSkinsBuildAccessibleThemes(t *testing.T) {
	packs := sk.Builtins()
	if len(packs) != 23 {
		t.Fatalf("expected 23 vendored Bowel packs, got %d", len(packs))
	}
	if got := NormalizeSkin(""); got != sk.DefaultID {
		t.Fatalf("empty skin normalized to %q", got)
	}
	if got := NormalizeSkin("no-such-skin"); got != sk.DefaultID {
		t.Fatalf("unknown skin normalized to %q", got)
	}
	catalog := SkinCatalog()
	if len(catalog) != 1+len(packs) || catalog[0].ID != sk.DefaultID {
		t.Fatalf("catalog should start with native Onevra then all packs: %d rows", len(catalog))
	}
	for _, pack := range packs {
		t.Run(pack.ID, func(t *testing.T) {
			modes := []bool{}
			if pack.Light != nil {
				modes = append(modes, false)
			}
			if pack.Dark != nil {
				modes = append(modes, true)
			}
			if len(modes) == 0 {
				t.Fatal("pack has no palette")
			}
			cfg := ConfigForSkin("terracotta", pack.ID)
			for _, dark := range modes {
				pal := pack.Light
				if dark {
					pal = pack.Dark
				}
				tk := cfg.Tokens(dark)
				wantPaper, wantCard := skinOpaque(pal.Paper), skinOpaque(pal.Card)
				if tk.BgLayout != wantPaper || tk.BgContainer != wantCard {
					t.Fatalf("dark=%v palette not applied: layout=%v card=%v", dark, tk.BgLayout, tk.BgContainer)
				}
				if tk.Text != skinOpaque(pal.Ink) {
					t.Fatalf("dark=%v ink not applied", dark)
				}
				if tk.Primary != skinOpaque(pack.Accent) {
					t.Fatalf("dark=%v raw accent not applied: %v", dark, tk.Primary)
				}
				if SkinOf(tk) != pack.ID {
					t.Fatalf("dark=%v SkinOf=%q want %q", dark, SkinOf(tk), pack.ID)
				}
				if got := AccentOf(tk); got != "skin:"+pack.ID {
					t.Fatalf("dark=%v AccentOf=%q", dark, got)
				}
				flat := FlatTokensOf(tk)
				if flat["accent"] != hexOf(tk.Primary) || flat["bg"] != hexOf(tk.BgLayout) {
					t.Fatalf("dark=%v plugin flat tokens not on skin: accent=%v bg=%v", dark, flat["accent"], flat["bg"])
				}
				surfaces := []ui.Color{tk.BgLayout, tk.BgContainer, tk.BgElevated, tk.FillTertiary, tk.PrimaryBg}
				for _, pair := range []struct {
					name   string
					fg, bg ui.Color
					want   float64
				}{
					{"primary foreground/fill", tk.PrimaryForeground, tk.Primary, 4.5},
					{"native accent/fill", cfg.Theme(dark).AccentText, cfg.Theme(dark).Accent, 4.5},
				} {
					if got := skinContrast(pair.fg, pair.bg); got+0.005 < pair.want {
						t.Errorf("dark=%v %s: %.2f < %.1f", dark, pair.name, got, pair.want)
					}
				}
				for _, bg := range surfaces {
					for _, fg := range []struct {
						name string
						c    ui.Color
					}{
						{"text", tk.Text}, {"secondary", tk.TextSecondary},
						{"description", tk.TextDescription}, {"tertiary", tk.TextTertiary},
						{"placeholder", tk.TextPlaceholder}, {"accent text", tk.PrimaryText},
						{"accent text hover", tk.PrimaryTextHover}, {"accent text pressed", tk.PrimaryTextActive},
						{"error", tk.Error}, {"warning", tk.Warning}, {"success", tk.Success},
					} {
						if got := skinContrast(fg.c, bg); got+0.005 < 4.5 {
							t.Errorf("dark=%v %s on surface %v: %.2f < 4.5", dark, fg.name, bg, got)
						}
					}
				}
				for _, bg := range surfaces {
					if got := skinContrast(ControlBorder(tk), bg); got+0.005 < 3 {
						t.Errorf("dark=%v control border on %v: %.2f < 3", dark, bg, got)
					}
				}
				if got, want := ControlBorderHover(tk), ControlBorder(tk); got == want {
					t.Errorf("dark=%v hover border should differ from resting", dark)
				}
				nt := cfg.Theme(dark)
				if nt.Background != tk.BgLayout || nt.Surface != tk.FillTertiary || nt.Border != ControlBorder(tk) {
					t.Errorf("dark=%v native surface mapping diverged", dark)
				}
				if nt.Accent != tk.PrimaryText || nt.TextMuted != tk.TextSecondary {
					t.Errorf("dark=%v native accent/text mapping diverged", dark)
				}
				if nt.Radius != float32(math.Round(float64(8*pack.Look.Round))) && math.Abs(float64(nt.Radius-8*pack.Look.Round)) > 1e-4 {
					t.Errorf("dark=%v native radius=%v want %v", dark, nt.Radius, 8*pack.Look.Round)
				}
				if nt.Font == "" {
					t.Errorf("dark=%v native face not set", dark)
				}
				if got := SkinFixedMode(pack.ID); got != pack.FixedMode() {
					t.Errorf("fixed mode=%q want %q", got, pack.FixedMode())
				}
			}
		})
	}
}

func TestNativeSkinRemainsDefaultAndPreservesAccentPresets(t *testing.T) {
	for _, accent := range Presets() {
		if got := ThemeForSkin(accent.Key, ""); got != ThemeFor(accent.Key) {
			t.Errorf("empty skin must keep native theme for accent %s", accent.Key)
		}
		if got := SkinOf(ConfigFor(accent.Key).Tokens(false)); got != sk.DefaultID {
			t.Errorf("native theme reported skin %q", got)
		}
	}
	if SkinFixedMode(sk.DefaultID) != "" || SkinFixedMode("") != "" {
		t.Fatal("native Onevra look must keep following the light/dark setting")
	}
	if _, ok := SkinInfoOf("phosphor"); !ok || SkinFixedMode("phosphor") != "dark" {
		t.Fatal("phosphor should be a dark-only pack")
	}
}

// TestInstalledSkinPacksLoadSafely 守住用户皮肤目录：合法 Bowel 格式包由
// 配置目录载入并进入 catalog/主题构建；ID 与目录不符/损坏 JSON 只作为
// findings 报告，不影响内置皮肤和默认外观。
func TestInstalledSkinPacksLoadSafely(t *testing.T) {
	root := t.TempDir()
	src, _ := sk.Lookup("sakura")
	custom := *src
	custom.ID = "my-test-skin"
	custom.Names["zh"] = "我的测试皮肤"
	custom.Accent = "#D27A52"
	data, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}
	goodDir := filepath.Join(root, custom.ID)
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goodDir, "skin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(root, "broken-skin")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "skin.json"), []byte(`{"format":1,"id":"other"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := LoadUserSkins(root)
	if len(findings) != 1 {
		t.Fatalf("应只报告 1 个坏包, got %v", findings)
	}
	if got := NormalizeSkin(custom.ID); got != custom.ID {
		t.Fatalf("合法外部皮肤应进入注册表, normalized=%q", got)
	}
	info, ok := SkinInfoOf(custom.ID)
	if !ok || info.Name != "我的测试皮肤" || info.Builtin {
		t.Fatalf("外部皮肤 catalog 行不对: ok=%v info=%+v", ok, info)
	}
	cfg := ConfigForSkin("terracotta", custom.ID)
	tk := cfg.Tokens(false)
	if SkinOf(tk) != custom.ID || tk.Primary != skinOpaque(custom.Accent) {
		t.Fatalf("外部皮肤主题未应用: skin=%q primary=%v", SkinOf(tk), tk.Primary)
	}
	if NormalizeSkin("broken-skin") != sk.DefaultID {
		t.Fatal("损坏的外部包应回落到默认皮肤")
	}
}
