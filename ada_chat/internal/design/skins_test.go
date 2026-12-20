package design

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/code"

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
				if err := auditSkinTokens(tk); err != nil {
					t.Errorf("dark=%v 内嵌包未通过完整可读性审计: %v", dark, err)
				}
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
				// 正文、图标、强调色文本与语义色不只出现在纯纸面：选中/悬停主色底、
				// 头像淡底、搜索命中底色以及它们叠在选中行上的组合都必须保持 AA。
				surfaces := skinReadableSurfaces(tk.Primary, tk.BgLayout, tk.BgContainer,
					tk.BgElevated, tk.BgContainerSecondary, tk.PrimaryBg, tk.PrimaryBgHover)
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
						{"text", tk.Text}, {"label", tk.TextLabel}, {"secondary", tk.TextSecondary},
						{"description", tk.TextDescription}, {"tertiary", tk.TextTertiary},
						{"placeholder", tk.TextPlaceholder}, {"quaternary/comment", tk.TextQuaternary},
						{"accent text", tk.PrimaryText},
						{"accent text hover", tk.PrimaryTextHover}, {"accent text pressed", tk.PrimaryTextActive},
						{"link", tk.Link}, {"link hover", tk.LinkHover}, {"link pressed", tk.LinkActive},
						{"info text", tk.InfoText}, {"info text hover", tk.InfoTextHover},
						{"info text pressed", tk.InfoTextActive},
						{"syntax comment", code.Theme(tk).Tokens[editor.TokenComment].Color},
						{"syntax keyword/info", tk.Info}, {"syntax string", tk.Success},
						{"syntax type", tk.Warning}, {"syntax property/volcano", tk.Volcano},
						{"syntax function/geekblue", tk.Geekblue}, {"syntax attribute/purple", tk.Purple},
						{"error", tk.Error}, {"warning", tk.Warning}, {"success", tk.Success},
					} {
						if got := skinContrast(fg.c, bg); got+0.005 < 4.5 {
							t.Errorf("dark=%v %s on surface %v: %.2f < 4.5", dark, fg.name, bg, got)
						}
					}
				}
				// 不只检查选中的字段：遍历 lobe-mygo 真正生成的整套编辑器
				// 语法主题，在卡片 / Snippet paper2 / 填充（透明悬停叠层合成）
				// 三个真实代码块背景上逐类验算 AA；零色会回退成 Text。
				actual := code.Theme(tk)
				for kind, style := range actual.Tokens {
					color := style.Color
					if color == (ui.Color{}) {
						color = tk.Text
					}
					for _, bg := range skinCodeBackgrounds(tk) {
						if got := skinContrast(color, bg); got+0.005 < 4.5 {
							t.Errorf("dark=%v 实际语法 token#%d 对比 %.2f < 4.5 on code background %v", dark, kind, got, bg)
						}
					}
				}
				// 中性/主色淡底的选中态由 PrimaryText 描边；通用控件边界只用于
				// 纸面、卡片与浮层等中性表面。
				for _, bg := range []ui.Color{tk.BgLayout, tk.BgContainer, tk.BgElevated, tk.FillTertiary} {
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

// TestBuiltinSkinCopiesAreIsolated 守住公开包数据的深拷贝：调用方拿到
// Lookup/Builtins 后可自由读取或修改，不能反向污染内嵌皮肤与后续主题。
func TestBuiltinSkinCopiesAreIsolated(t *testing.T) {
	orig, ok := sk.Lookup("sakura")
	if !ok {
		t.Fatal("缺少 sakura 内嵌包")
	}
	origZh, origMute := orig.Names["zh"], orig.Light.Mute
	all := sk.Builtins()
	for i := range all {
		if all[i].ID == "sakura" {
			all[i].Names["zh"] = "被篡改"
			all[i].Light.Mute = "#000000"
			all[i].Tags = append(all[i].Tags, "被篡改")
		}
	}
	fresh, _ := sk.Lookup("sakura")
	if fresh.Names["zh"] != origZh || fresh.Light.Mute != origMute || len(fresh.Tags) != len(orig.Tags) {
		t.Fatalf("修改 Builtins 返回值污染了内嵌包: %+v", fresh)
	}
	// 直接修改 Lookup 返回值也不应影响下一次读取。
	fresh.Names["zh"] = "被篡改"
	fresh.Light.Mute = "#111111"
	latest, _ := sk.Lookup("sakura")
	if latest.Names["zh"] != origZh || latest.Light.Mute != origMute {
		t.Fatalf("修改 Lookup 返回值污染了内嵌包: %+v", latest)
	}
}

// TestRegisterInstalledReservedIDsAndExactTokenMetadata 守住外部注册边界：
// onevra 与内置 ID 不可被顶替；两个仅共享少数主色字段的自定义包也能按
// 完整令牌精确反查各自 ID/控件边界；注册后修改输入包不影响已生效皮肤。
func TestRegisterInstalledReservedIDsAndExactTokenMetadata(t *testing.T) {
	base, _ := sk.Lookup("sakura")
	makePack := func(id, name, mute string) sk.Pack {
		p := base.Clone()
		p.ID, p.Dark = id, nil
		p.Names["zh"], p.Names["en"] = name, name
		p.Light.Mute = mute
		return p
	}
	before := len(SkinCatalog())
	originalSakura, _ := SkinInfoOf("sakura")
	reservedDefault := makePack("onevra", "冒名默认", "#666666")
	reservedBuiltin := makePack("sakura", "冒名青瓷", "#666666")
	a := makePack("collision-a", "同色甲", "#666666")
	b := makePack("collision-b", "同色乙", "#807050")
	owned := makePack("owned-copy", "独立副本", "#595959")
	if findings := RegisterInstalled([]sk.Pack{reservedDefault, reservedBuiltin, a, b, owned}); len(findings) != 2 {
		t.Fatalf("应只对冒用保留 ID 的两份包返回 findings: %v", findings)
	}

	if got := len(SkinCatalog()); got != before+3 {
		t.Fatalf("只应新增 3 个合法外部 ID, catalog %d -> %d: %+v", before, got, SkinCatalog())
	}
	if got, _ := SkinInfoOf("onevra"); got.Name != "A哒 · Onevra" || !got.Builtin {
		t.Fatalf("外部包不可冒充 Onevra 默认: %+v", got)
	}
	if got, _ := SkinInfoOf("sakura"); got.Name != originalSakura.Name || !got.Builtin {
		t.Fatalf("外部包不可覆盖内置皮肤: %+v", got)
	}
	// 输入包与注册表解耦：后续改动不影响目录和主题。
	owned.Names["zh"] = "被篡改"
	owned.Light.Paper = "#000000"
	if got, _ := SkinInfoOf("owned-copy"); got.Name != "独立副本" {
		t.Fatalf("注册后修改输入包污染了目录名称: %q", got.Name)
	}
	tkOwned := ConfigForSkin("", "owned-copy").Tokens(false)
	if tkOwned.BgLayout == ui.RGB(0, 0, 0) {
		t.Fatal("注册后修改输入包调色板污染了已生效主题")
	}

	tka, tkb := ConfigForSkin("", "collision-a").Tokens(false), ConfigForSkin("", "collision-b").Tokens(false)
	if tka.Primary != tkb.Primary || tka.BgLayout != tkb.BgLayout || tka.BgContainer != tkb.BgContainer || tka.Text != tkb.Text {
		t.Fatal("测试前提：两个包应共享旧的浅层签名字段")
	}
	if got := SkinOf(tka); got != "collision-a" {
		t.Fatalf("色板相近时甲包 SkinOf=%q, 不应串到乙包", got)
	}
	if got := SkinOf(tkb); got != "collision-b" {
		t.Fatalf("色板相近时乙包 SkinOf=%q", got)
	}
	if got := AccentOf(tka); got != "skin:collision-a" {
		t.Fatalf("甲包 AccentOf=%q, 不应串包", got)
	}
	if got, want := ControlBorder(tka), ui.Hex("#666666"); got != want {
		t.Fatalf("甲包控件边界=%v, want %v（被乙包的元数据覆盖）", got, want)
	}
	if got, want := ControlBorder(tkb), ui.Hex("#807050"); got != want {
		t.Fatalf("乙包控件边界=%v, want %v", got, want)
	}
	if got := FlatTokensOf(tka)["panel"]; got != hexOf(tka.BgContainer) {
		t.Fatalf("甲包插件平面令牌=%v, want %v", got, hexOf(tka.BgContainer))
	}
}

// TestExternalPackMustPassGeneratedThemeAudit 守住静态 Validate 之后的运行时
// 不变量：paper/ink 的原始对比通过，但故意把 card/sheet 写成与 ink 同色时，
// 派生主题不可读，必须返回 finding 且不能进入目录。
func TestExternalPackMustPassGeneratedThemeAudit(t *testing.T) {
	base, _ := sk.Lookup("paper")
	bad := base.Clone()
	bad.ID, bad.Dark = "black-cards", nil
	bad.Names["zh"], bad.Names["en"] = "黑卡片", "black cards"
	bad.Light.Paper, bad.Light.Paper2 = "#ffffff", "#f7f7f7"
	bad.Light.Card, bad.Light.Sheet = "#000000", "#000000"
	bad.Light.Ink, bad.Light.Ink2, bad.Light.Mute = "#000000", "#595959", "#767676"
	if err := bad.Validate(); err != nil {
		t.Fatalf("测试前提应通过静态调色板校验: %v", err)
	}
	before := len(SkinCatalog())
	findings := RegisterInstalled([]sk.Pack{bad})
	if len(findings) != 1 {
		t.Fatalf("生成后不可读的包应被拒绝并返回 1 个 finding, got %v", findings)
	}
	if NormalizeSkin("black-cards") != sk.DefaultID {
		t.Fatal("不可读外部包不应进入注册表")
	}
	if got := len(SkinCatalog()); got != before {
		t.Fatalf("拒绝坏包后目录不应变化: %d -> %d", before, got)
	}
}

// TestReloadExternalSkinInvalidatesOldTokensAndRejectsDuplicates 守住重载：
// 同一外部 ID 被合法替换后，旧主题/旧令牌缓存与元数据都失效，不会让旧
// frame 被认成新皮肤或从插件平面表拿到新主题；同批重复 ID 只接受第一份。
func TestReloadExternalSkinInvalidatesOldTokensAndRejectsDuplicates(t *testing.T) {
	base, _ := sk.Lookup("sakura")
	makePack := func(id, name, mute, accent string) sk.Pack {
		p := base.Clone()
		p.ID, p.Dark = id, nil
		p.Names["zh"], p.Names["en"] = name, name
		p.Light.Mute, p.Accent = mute, accent
		return p
	}
	first := makePack("reload-skin", "旧版", "#555555", "#B85042")
	if findings := RegisterInstalled([]sk.Pack{first}); len(findings) != 0 {
		t.Fatalf("初次登记失败: %v", findings)
	}
	old := *ConfigForSkin("", first.ID).Tokens(false)
	if SkinOf(&old) != first.ID {
		t.Fatalf("旧版令牌身份=%q", SkinOf(&old))
	}
	second := makePack("reload-skin", "新版", "#606060", "#2864A8")
	if findings := RegisterInstalled([]sk.Pack{second}); len(findings) != 0 {
		t.Fatalf("合法替换失败: %v", findings)
	}
	fresh := ConfigForSkin("", second.ID).Tokens(false)
	if SkinOf(fresh) != first.ID || fresh.Primary != skinOpaque(second.Accent) {
		t.Fatalf("替换后的主题/身份不对: skin=%q primary=%v", SkinOf(fresh), fresh.Primary)
	}
	if got := SkinOf(&old); got != sk.DefaultID {
		t.Fatalf("替换后旧令牌仍被认成该皮肤 %q，应按默认主题降级", got)
	}
	if got := AccentOf(&old); got != DefaultAccent {
		t.Fatalf("替换后旧令牌插件 accent=%q, 应回退默认 %q", got, DefaultAccent)
	}
	if fresh.Primary == old.Primary {
		t.Fatal("测试前提：替换后原始 accent 应变化")
	}

	dupA := makePack("dupe-skin", "重复甲", "#626262", "#AA3344")
	dupB := makePack("dupe-skin", "重复乙", "#636363", "#3344AA")
	findings := RegisterInstalled([]sk.Pack{dupA, dupB})
	if len(findings) != 1 {
		t.Fatalf("同批重复 ID 应产生 1 个 finding, got %v", findings)
	}
	if info, _ := SkinInfoOf("dupe-skin"); info.Name != "重复甲" {
		t.Fatalf("同批重复 ID 应保留第一份，got %q", info.Name)
	}
}
