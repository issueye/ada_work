package design

// Skin packs for A哒. Bowel's declarative packs supply a complete palette,
// accent and a small look (face + roundness). Here they are translated into
// the same design.Tokens consumed by Onevra components, host widgets and
// plugins; picking a skin never changes interaction or data.

import (
	"math"
	"sort"
	"strings"
	"sync"

	mui "github.com/egoist/mygo/ui"
	adat "github.com/issueye/ada_t/lobe"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	sk "ada_chat/internal/skins"
)

// SkinInfo is the catalog row shown in Settings → 外观与输入.
type SkinInfo struct {
	ID      string
	Name    string
	Note    string
	Accent  string // pack accent as authored (#rrggbb), used for preview chips
	Mode    string // "", "light" or "dark": a one-palette pack fixes appearance
	Font    string
	Display string
	Round   float32
	Tags    []string
	Builtin bool
}

type skinTokenInfo struct {
	id            string
	border, hover mui.Color
}

type skinSig struct {
	primary, layout, container, text mui.Color
}

var (
	skinRegistryMu sync.RWMutex
	skinPacks      = initSkinPacks()
	skinExternal   = map[string]bool{}
	skinThemes     sync.Map // id -> *adat.Theme
	skinTokenMeta  sync.Map // skinSig -> skinTokenInfo
)

func initSkinPacks() map[string]*sk.Pack {
	out := map[string]*sk.Pack{}
	for _, p := range sk.Builtins() {
		pack := p
		out[p.ID] = &pack
	}
	return out
}

// RegisterInstalled adds user-installed Bowel-format packs (already validated
// by the skins loader). Built-in IDs and the native Onevra ID are reserved;
// invalid registrations leave the catalog unchanged.
func RegisterInstalled(packs []sk.Pack) {
	skinRegistryMu.Lock()
	defer skinRegistryMu.Unlock()
	changed := false
	for i := range packs {
		p := packs[i]
		if p.ID == sk.DefaultID || !skinExternal[p.ID] {
			if _, exists := skinPacks[p.ID]; exists {
				continue
			}
		}
		if err := p.Validate(); err != nil {
			continue
		}
		pack := p
		skinPacks[p.ID] = &pack
		skinExternal[p.ID] = true
		skinThemes.Delete(p.ID)
		changed = true
	}
	_ = changed
}

// LoadUserSkins reads <root>/<id>/skin.json packs and registers valid ones.
// Missing root is normal (no third-party skins). Invalid packs are returned as
// findings while built-ins remain available.
func LoadUserSkins(root string) []error {
	packs, findings := sk.LoadInstalled(root)
	if len(packs) > 0 {
		RegisterInstalled(packs)
	}
	return findings
}

// NormalizeSkin maps empty/unknown IDs to the native Onevra look.
func NormalizeSkin(id string) string {
	id = strings.TrimSpace(id)
	if id == "" || id == sk.DefaultID {
		return sk.DefaultID
	}
	skinRegistryMu.RLock()
	_, ok := skinPacks[id]
	skinRegistryMu.RUnlock()
	if ok {
		return id
	}
	return sk.DefaultID
}

// SkinFixedMode reports a skin's forced appearance ("dark"/"light") or "".
func SkinFixedMode(id string) string {
	id = NormalizeSkin(id)
	if id == sk.DefaultID {
		return ""
	}
	skinRegistryMu.RLock()
	p := skinPacks[id]
	skinRegistryMu.RUnlock()
	if p == nil {
		return ""
	}
	return p.FixedMode()
}

// SkinCatalog lists the native look first, then Bowel's vendored packs in a
// curated order, then user-installed packs by ID.
func SkinCatalog() []SkinInfo {
	out := []SkinInfo{{
		ID: sk.DefaultID, Name: "A哒 · Onevra", Note: "默认的暖白与暖炭，沿用所选主色调", Accent: "#BD481B",
		Font: "sans", Display: "sans", Round: 1, Builtin: true,
	}}
	skinRegistryMu.RLock()
	var external []string
	for id := range skinExternal {
		external = append(external, id)
	}
	sort.Strings(external)
	for _, id := range sk.BowelBuiltinOrder {
		if p := skinPacks[id]; p != nil {
			out = append(out, skinInfoOf(p, true))
		}
	}
	for _, id := range external {
		if p := skinPacks[id]; p != nil {
			out = append(out, skinInfoOf(p, false))
		}
	}
	skinRegistryMu.RUnlock()
	return out
}

func skinInfoOf(p *sk.Pack, builtin bool) SkinInfo {
	return SkinInfo{
		ID: p.ID, Name: p.Name(), Note: p.Note(), Accent: p.Accent, Mode: p.FixedMode(),
		Font: p.Look.Font, Display: p.Look.Display, Round: p.Look.Round,
		Tags: append([]string(nil), p.Tags...), Builtin: builtin,
	}
}

// SkinInfoOf finds a catalog row; the second result is false for unknown IDs.
func SkinInfoOf(id string) (SkinInfo, bool) {
	id = NormalizeSkin(id)
	for _, info := range SkinCatalog() {
		if info.ID == id {
			return info, true
		}
	}
	return SkinInfo{}, false
}

// SkinPreviewHex returns the authored preview colors for a catalog tile:
// paper, card, ink and accent. A dark-only pack previews dark; a both-mode pack
// previews in the app's current light/dark appearance. The native Onevra tile
// shows its warm-white or warm-charcoal surfaces and terracotta accent.
func SkinPreviewHex(id string, dark bool) (paper, card, ink, accent string) {
	id = NormalizeSkin(id)
	if id == sk.DefaultID {
		if dark {
			return "#171715", "#201f1c", "#eeeae2", AccentHex(DefaultAccent, true)
		}
		return "#fcfbf9", "#fefefd", "#33332f", AccentHex(DefaultAccent, false)
	}
	skinRegistryMu.RLock()
	p := skinPacks[id]
	skinRegistryMu.RUnlock()
	if p == nil {
		return "#fcfbf9", "#fefefd", "#33332f", "#BD481B"
	}
	pal := p.Light
	if pal == nil || dark && p.Dark != nil {
		pal = p.Dark
	}
	if pal == nil {
		return "#fcfbf9", "#fefefd", "#33332f", p.Accent
	}
	return opaqueHex(pal.Paper), opaqueHex(pal.Card), opaqueHex(pal.Ink), strings.ToLower(p.Accent)
}

func opaqueHex(s string) string {
	c := skinRGBA(s)
	c.A = 255
	return skinHex(c)
}

// ThemeForSkin returns the theme for a skin. The native Onevra look keeps the
// existing per-accent themes; any Bowel pack uses its own palette and accent.
func ThemeForSkin(accent, skinID string) *adat.Theme {
	id := NormalizeSkin(skinID)
	if id == sk.DefaultID {
		return ThemeFor(accent)
	}
	if v, ok := skinThemes.Load(id); ok {
		return v.(*adat.Theme)
	}
	skinRegistryMu.RLock()
	p := skinPacks[id]
	skinRegistryMu.RUnlock()
	if p == nil {
		return ThemeFor(accent)
	}
	built := adat.New(buildSkinConfig(p))
	actual, _ := skinThemes.LoadOrStore(id, built)
	return actual.(*adat.Theme)
}

// ConfigForSkin returns the lobe-mygo configuration for a skin, for
// c.SetTheme / c.TokensOf just like ConfigFor(native accent).
func ConfigForSkin(accent, skinID string) *lobetheme.Config {
	return ThemeForSkin(accent, skinID).Config()
}

// SkinOf recovers the skin ID from a frame's applied tokens. Hand-built test
// themes outside this registry answer the native default.
func SkinOf(tk *lobetheme.Tokens) string {
	if info, ok := skinInfoForTokens(tk); ok {
		return info.id
	}
	return sk.DefaultID
}

func skinInfoForTokens(tk *lobetheme.Tokens) (skinTokenInfo, bool) {
	if tk == nil {
		return skinTokenInfo{}, false
	}
	sig := skinSig{primary: tk.Primary, layout: tk.BgLayout, container: tk.BgContainer, text: tk.Text}
	v, ok := skinTokenMeta.Load(sig)
	if !ok {
		return skinTokenInfo{}, false
	}
	return v.(skinTokenInfo), true
}

// skinFont maps Bowel face presets to families available on Windows while
// preserving the terminal/mono and serif character. Unknown custom stack names
// fall back to the app's sans face rather than trusting arbitrary values.
func skinFont(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "mono", "plex", "monospace":
		return "Cascadia Mono, Consolas, Microsoft YaHei UI, monospace"
	case "serif", "didot":
		return "Georgia, Cambria, Microsoft YaHei UI, SimSun, serif"
	case "sans", "jost", "din", "futura", "rounded", "system-ui", "":
		return "Segoe UI, Microsoft YaHei UI, sans-serif"
	default:
		if strings.Contains(name, ",") {
			return name
		}
		return "Segoe UI, Microsoft YaHei UI, sans-serif"
	}
}

func skinRGBA(s string) mui.Color {
	c, err := sk.ParsedColor(s)
	if err != nil {
		return mui.Transparent
	}
	return mui.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

func skinOpaque(s string) mui.Color {
	c := skinRGBA(s)
	c.A = 255
	return c
}

func skinHex(c mui.Color) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0}
	vals := []uint8{c.R, c.G, c.B}
	for i, v := range vals {
		b[1+i*2] = digits[v>>4]
		b[2+i*2] = digits[v&15]
	}
	return string(b)
}

func skinContrast(a, b mui.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	lum := func(c mui.Color) float64 {
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// readableToward moves fg toward ink until it meets target on every opaque
// surface in backgrounds. It keeps the source hue as far as possible.
func readableToward(fg mui.Color, ink mui.Color, backgrounds []mui.Color, target float64) mui.Color {
	ok := func(c mui.Color) bool {
		for _, bg := range backgrounds {
			if skinContrast(c, bg) < target {
				return false
			}
		}
		return true
	}
	if ok(fg) {
		return fg
	}
	for step := 1; step <= 20; step++ {
		c := lobetheme.Mix(fg, ink, float32(step)*0.05)
		c.A = 255
		if ok(c) {
			return c
		}
	}
	ink.A = 255
	return ink
}

func bestForeground(bg mui.Color) mui.Color {
	black := mui.RGB(0, 0, 0)
	white := mui.RGB(255, 255, 255)
	if skinContrast(black, bg) >= skinContrast(white, bg) {
		return black
	}
	return white
}

// accessibleAccent returns the accent used for native interactive components
// and text/icons on a palette: the pack's authored accent adjusted only as
// much as needed for 4.5:1 on the palette surfaces.
func accessibleAccent(raw mui.Color, ink mui.Color, dark bool, bgs []mui.Color) mui.Color {
	toward := mui.RGB(0, 0, 0)
	if dark {
		toward = mui.RGB(255, 255, 255)
	}
	// Mixing a bright yellow toward warm ink can lose its hue; white/black
	// moves luminance predictably while preserving the hue family.
	for step := 0; step <= 24; step++ {
		c := raw
		if step > 0 {
			c = lobetheme.Mix(raw, toward, float32(step)*0.04)
		}
		c.A = 255
		ok := true
		for _, bg := range bgs {
			if skinContrast(c, bg) < 4.5 {
				ok = false
				break
			}
		}
		if ok {
			return c
		}
	}
	return toward
}

// buildSkinConfig turns a Bowel pack into A哒's full token table and native
// MyGo theme. Every semantic text/background pair keeps the host's AA targets.
func buildSkinConfig(p *sk.Pack) *lobetheme.Config {
	lightBase, darkBase := baseTokens()
	var light, dark = lightBase, darkBase
	if p.Dark != nil {
		applySkinPalette(&dark, p, p.Dark, true)
	}
	if p.Light != nil {
		applySkinPalette(&light, p, p.Light, false)
	} else {
		light = dark
		light.Dark = false
	}
	cfg := lobetheme.NewConfig(light, dark)
	applySkinNative(cfg.Theme(false), &light, p, false)
	applySkinNative(cfg.Theme(true), &dark, p, true)
	return cfg
}

func applySkinPalette(tk *lobetheme.Tokens, p *sk.Pack, pal *sk.Palette, dark bool) {
	paper := skinOpaque(pal.Paper)
	paper2 := skinOpaque(pal.Paper2)
	card := skinOpaque(pal.Card)
	sheet := skinOpaque(pal.Sheet)
	ink := skinOpaque(pal.Ink)
	mute := skinOpaque(pal.Mute)

	tk.Dark = dark
	tk.BgLayout, tk.BgContainer = paper, card
	tk.BgElevated = sheet
	tk.BgBase = sheet
	tk.BgContainerSecondary = paper2
	tk.BgSpotlight = paper2
	tk.BgContainerDisabled = paper2
	tk.BgBlur = paper
	tk.BgMask = mui.Color{A: 120}
	if dark {
		tk.BgMask = mui.Color{A: 150}
	}
	tk.FillQuaternary = skinRGBA(pal.Hover)
	tk.FillTertiary = paper2
	tk.FillSecondary = lobetheme.Mix(paper2, ink, 0.05)
	tk.Fill = lobetheme.Mix(paper2, ink, 0.10)
	tk.FillAlter = lobetheme.Mix(paper2, ink, 0.025)
	tk.FillContent = lobetheme.Mix(card, ink, 0.10)
	tk.FillContentHover = lobetheme.Mix(card, ink, 0.16)

	tk.Border = skinRGBA(pal.Hair)
	tk.BorderSecondary = skinRGBA(pal.Hair2)
	tk.BorderDisabled = lobetheme.Mix(skinRGBA(pal.Hair), paper, 0.55)
	tk.BorderBg = card
	tk.Split = skinRGBA(pal.Hair2)
	tk.Shadow = mui.RGB(0, 0, 0).Alpha(0.34)
	if !dark {
		tk.Shadow = ink.Alpha(0.12)
	}

	// Accent: raw fill for authored character, and a readable ink for text,
	// icons and native Onevra components.
	raw := skinOpaque(p.Accent)
	rawFG := bestForeground(raw)
	hover, pressed := raw, raw
	if rawFG.R == 0 {
		hover = lobetheme.Mix(raw, mui.RGB(255, 255, 255), 0.10)
		pressed = lobetheme.Mix(raw, mui.RGB(255, 255, 255), 0.20)
	} else {
		hover = lobetheme.Mix(raw, mui.RGB(0, 0, 0), 0.12)
		pressed = lobetheme.Mix(raw, mui.RGB(0, 0, 0), 0.25)
	}
	applyAccent(tk, [4]string{skinHex(raw), skinHex(hover), skinHex(pressed), skinHex(rawFG)})
	bgs := []mui.Color{paper, card, sheet, paper2, tk.PrimaryBg}
	accentInk := accessibleAccent(raw, ink, dark, bgs)
	toward := mui.RGB(0, 0, 0)
	if dark {
		toward = mui.RGB(255, 255, 255)
	}
	accHover := lobetheme.Mix(accentInk, toward, 0.12)
	accPressed := lobetheme.Mix(accentInk, toward, 0.22)
	accHover.A, accPressed.A = 255, 255
	tk.PrimaryText, tk.PrimaryTextHover, tk.PrimaryTextActive = accentInk, accHover, accPressed
	tk.Link, tk.LinkHover, tk.LinkActive = accentInk, accHover, accPressed
	tk.Highlight = raw
	tk.InfoText, tk.InfoTextHover, tk.InfoTextActive = accentInk, accHover, accPressed

	// Text roles: Bowel ink/ink2; muted values are nudged just enough to keep
	// the host's 4.5:1 target on every surface including selected tints.
	secondary := readableToward(mute, ink, bgs, 4.6)
	description := readableToward(mute, ink, bgs, 4.8)
	tk.Text = ink
	tk.TextBase, tk.TextHeading = ink, ink
	tk.TextLabel = lobetheme.Mix(ink, secondary, 0.42)
	tk.TextSecondary = secondary
	tk.TextDescription, tk.TextTertiary = description, description
	tk.TextPlaceholder = description
	tk.TextQuaternary = readableToward(mute, ink, bgs, 3.0)
	tk.TextDisabled = lobetheme.Mix(description, paper, 0.48)
	tk.TextLightSolid = mui.RGB(255, 255, 255)
	tk.Icon, tk.IconHover = secondary, ink
	tk.White = mui.RGB(255, 255, 255)
	tk.BlueActive, tk.GoldActive, tk.GrayActive = accentInk, skinOpaque(pal.Warn), secondary

	// Semantic colors are the pack's signal/good/warn, adjusted for text.
	errCol := readableToward(skinOpaque(pal.Signal), ink, bgs, 4.5)
	goodCol := readableToward(skinOpaque(pal.Good), ink, bgs, 4.5)
	warnCol := readableToward(skinOpaque(pal.Warn), ink, bgs, 4.5)
	tk.Error, tk.ErrorActive, tk.ErrorHover = errCol, errCol, errCol
	tk.ErrorText, tk.ErrorTextActive, tk.ErrorTextHover = errCol, errCol, errCol
	tk.ErrorAffix = errCol
	tk.ErrorBg = lobetheme.Mix(card, errCol, 0.085)
	tk.ErrorBgHover = lobetheme.Mix(card, errCol, 0.15)
	tk.ErrorBgActive = lobetheme.Mix(card, errCol, 0.22)
	tk.ErrorBgFilledHover = lobetheme.Mix(card, errCol, 0.18)
	tk.ErrorBorder = lobetheme.Mix(card, errCol, 0.28)
	tk.ErrorBorderHover = lobetheme.Mix(card, errCol, 0.42)
	tk.ErrorOutline = lobetheme.Mix(card, errCol, 0.14)
	tk.ErrorFill, tk.ErrorFillSecondary, tk.ErrorFillTertiary, tk.ErrorFillQuaternary =
		errCol.Alpha(0.34), errCol.Alpha(0.22), errCol.Alpha(0.14), errCol.Alpha(0.07)
	tk.Success, tk.SuccessActive, tk.SuccessHover = goodCol, goodCol, goodCol
	tk.SuccessText, tk.SuccessTextActive, tk.SuccessTextHover = goodCol, goodCol, goodCol
	tk.SuccessBg = lobetheme.Mix(card, goodCol, 0.085)
	tk.SuccessBgHover = lobetheme.Mix(card, goodCol, 0.15)
	tk.SuccessBorder = lobetheme.Mix(card, goodCol, 0.28)
	tk.SuccessBorderHover = lobetheme.Mix(card, goodCol, 0.42)
	tk.SuccessFill, tk.SuccessFillSecondary, tk.SuccessFillTertiary, tk.SuccessFillQuaternary =
		goodCol.Alpha(0.32), goodCol.Alpha(0.20), goodCol.Alpha(0.13), goodCol.Alpha(0.065)
	tk.Warning, tk.WarningActive, tk.WarningHover = warnCol, warnCol, warnCol
	tk.WarningText, tk.WarningTextActive, tk.WarningTextHover = warnCol, warnCol, warnCol
	tk.WarningAffix = warnCol
	tk.WarningBg = lobetheme.Mix(card, warnCol, 0.085)
	tk.WarningBgHover = lobetheme.Mix(card, warnCol, 0.15)
	tk.WarningBorder = lobetheme.Mix(card, warnCol, 0.28)
	tk.WarningBorderHover = lobetheme.Mix(card, warnCol, 0.42)
	tk.WarningOutline = lobetheme.Mix(card, warnCol, 0.14)
	tk.WarningFill, tk.WarningFillSecondary, tk.WarningFillTertiary, tk.WarningFillQuaternary =
		warnCol.Alpha(0.34), warnCol.Alpha(0.22), warnCol.Alpha(0.14), warnCol.Alpha(0.07)
	tk.Info, tk.InfoActive, tk.InfoHover = raw, hover, pressed
	tk.InfoBg, tk.InfoBgHover, tk.InfoBorder, tk.InfoBorderHover = tk.PrimaryBg, tk.PrimaryBgHover, tk.PrimaryBorder, tk.PrimaryBorderHover
	tk.InfoFill, tk.InfoFillSecondary, tk.InfoFillTertiary, tk.InfoFillQuaternary =
		tk.PrimaryFill, tk.PrimaryFillSecondary, tk.PrimaryFillTertiary, tk.PrimaryFillQuaternary

	// Geometry follows the pack's round multiplier, with a small floor so
	// controls never become sub-pixel or completely indistinguishable.
	round := p.Look.Round
	tk.BorderRadiusXS = 4 * round
	tk.BorderRadiusSM = 6 * round
	tk.BorderRadius = 8 * round
	tk.BorderRadiusLG = 12 * round
	tk.ControlHeightXS, tk.ControlHeightSM, tk.ControlHeight, tk.ControlHeightLG = 20, 28, 36, 44
	tk.FontSize, tk.FontSizeSM, tk.FontSizeLG, tk.FontWeightStrong = 14, 12, 16, 600

	// Accessible control boundary namespaced to this palette.
	ctrlToward := ink
	ctrl := readableToward(mute, ctrlToward, []mui.Color{paper, card, sheet, paper2}, 3.05)
	ctrl.A = 255
	hoverCtrl := readableToward(mute, ctrlToward, []mui.Color{paper, card, sheet, paper2}, 5.5)
	if hoverCtrl == ctrl {
		hoverCtrl = lobetheme.Mix(ctrl, ink, 0.18)
	}
	hoverCtrl.A = 255
	sig := skinSig{primary: tk.Primary, layout: tk.BgLayout, container: tk.BgContainer, text: tk.Text}
	skinTokenMeta.Store(sig, skinTokenInfo{id: p.ID, border: ctrl, hover: hoverCtrl})
}

func applySkinNative(nt *mui.Theme, tk *lobetheme.Tokens, p *sk.Pack, dark bool) {
	info, _ := skinInfoForTokens(tk)
	nt.Dark = dark
	nt.Background, nt.Text, nt.TextMuted = tk.BgLayout, tk.Text, tk.TextSecondary
	nt.Surface, nt.SurfaceHover, nt.SurfacePressed = tk.FillTertiary, tk.FillSecondary, tk.Fill
	nt.Border = info.border
	// Onevra interactive components read Accent; use the text-safe accent so
	// tabs/links/buttons all retain AA contrast on the pack's surfaces.
	nt.Accent, nt.AccentHover, nt.AccentPressed = tk.PrimaryText, tk.PrimaryTextHover, tk.PrimaryTextActive
	nt.AccentText = bestForeground(tk.PrimaryText)
	nt.Danger, nt.Warning, nt.Success = tk.Error, tk.Warning, tk.Success
	nt.Selection = tk.Primary.Alpha(0.24)
	nt.Focus = tk.PrimaryText.Alpha(0.9)
	nt.FocusRingWidth, nt.FocusRingOffset = 2, 2
	nt.Scrollbar = tk.TextQuaternary
	nt.ScrollbarWidth = 6
	nt.Radius = 8 * p.Look.Round
	nt.Spacing = 4
	nt.FontSize = 14
	nt.Font = skinFont(p.Look.Font)
}
