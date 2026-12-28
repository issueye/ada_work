package design

// Skin packs for A哒. Bowel's declarative packs supply a complete palette,
// accent and a small look (face + roundness). Here they are translated into
// the same design.Tokens consumed by host widgets and plugins; picking a
// skin never changes interaction or data.
//
// 去 AI 味口径:只有默认原生外观走中性灰阶;皮肤包是用户显式选择,保留
// 作者 palette/accent/圆角不映射成灰阶。结构层去卡片化(汇报发丝线、
// 状态行无色块、零阴影)对皮肤同样生效,颜色跟随皮肤令牌。

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"math"
	"sort"
	"strings"
	"sync"

	lobetheme "ada_chat/internal/theme"
	adat "github.com/issueye/ada_t/lobe"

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
	border, hover style.Color
}

var (
	skinRegistryMu sync.RWMutex
	skinPacks      = initSkinPacks()
	skinExternal   = map[string]bool{}
	skinThemes     sync.Map // id -> *adat.Theme
	skinTokenMeta  sync.Map // 完整 Tokens 值 -> skinTokenInfo（精确反查皮肤与控件边界）
)

func initSkinPacks() map[string]*sk.Pack {
	out := map[string]*sk.Pack{}
	for _, p := range sk.Builtins() {
		pack := p
		out[p.ID] = &pack
	}
	return out
}

// RegisterInstalled adds user-installed Bowel-format packs. Built-in IDs and
// the native Onevra ID are reserved. It returns findings for rejected packs
// (invalid data, reserved IDs, duplicates, or themes that fail readability
// invariants); rejected input leaves the active catalog unchanged. A valid
// previously installed external ID may be replaced atomically on reload.
func RegisterInstalled(packs []sk.Pack) []error {
	skinRegistryMu.Lock()
	defer skinRegistryMu.Unlock()
	var findings []error
	seen := map[string]bool{}
	for i := range packs {
		p := packs[i].Clone()
		if err := p.Validate(); err != nil {
			findings = append(findings, fmt.Errorf("%s: %w", p.ID, err))
			continue
		}
		if p.ID == sk.DefaultID {
			findings = append(findings, fmt.Errorf("%s: reserved native skin ID", p.ID))
			continue
		}
		if _, exists := skinPacks[p.ID]; exists && !skinExternal[p.ID] {
			findings = append(findings, fmt.Errorf("%s: reserved built-in skin ID", p.ID))
			continue
		}
		if seen[p.ID] {
			findings = append(findings, fmt.Errorf("%s: duplicate skin ID in the same batch", p.ID))
			continue
		}
		// 构建审计主题本身就会登记精确令牌元数据。先移除同一外部 ID 的
		// 旧主题/旧令牌，再构建；构建失败时保留旧注册，下次使用会按需重建。
		invalidateSkinCaches(p.ID)
		audit := adat.New(buildSkinConfig(&p))
		if err := auditSkinTheme(audit, &p); err != nil {
			invalidateSkinCaches(p.ID) // 清掉失败审计留下的令牌元数据
			findings = append(findings, fmt.Errorf("%s: generated theme is not readable: %w", p.ID, err))
			continue
		}
		seen[p.ID] = true
		skinPacks[p.ID] = &p
		skinExternal[p.ID] = true
		// 审计用的主题已经过完整校验，直接作为注册后的缓存，无需重复构建。
		skinThemes.Store(p.ID, audit)
	}
	return findings
}

// invalidateSkinCaches 同步失效某 ID 的主题与令牌元数据；调用方须持有
// skinRegistryMu 写锁，确保 ThemeForSkin 的构建/缓存写入不会与之交错。
func invalidateSkinCaches(id string) {
	skinThemes.Delete(id)
	skinTokenMeta.Range(func(key, value any) bool {
		if info, ok := value.(skinTokenInfo); ok && info.id == id {
			skinTokenMeta.Delete(key)
		}
		return true
	})
}

// LoadUserSkins reads <root>/<id>/skin.json packs and registers valid ones.
// Missing root is normal (no third-party skins). Invalid packs are returned as
// findings while built-ins remain available.
func LoadUserSkins(root string) []error {
	packs, findings := sk.LoadInstalled(root)
	if len(packs) > 0 {
		findings = append(findings, RegisterInstalled(packs)...)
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
		ID: sk.DefaultID, Name: "A哒 · 原生", Note: "默认中性灰阶，沿用所选强调色", Accent: "#5E6AD2",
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
// previews in the app's current light/dark appearance. The native tile
// shows the neutral gray side/main surfaces and the indigo accent.
func SkinPreviewHex(id string, dark bool) (paper, card, ink, accent string) {
	id = NormalizeSkin(id)
	if id == sk.DefaultID {
		if dark {
			return "#16171A", "#111214", "#D7D9DE", AccentHex(DefaultAccent, true)
		}
		return "#F5F5F6", "#FFFFFF", "#1B1B1E", AccentHex(DefaultAccent, false)
	}
	skinRegistryMu.RLock()
	p := skinPacks[id]
	skinRegistryMu.RUnlock()
	if p == nil {
		return "#F5F5F6", "#FFFFFF", "#1B1B1E", "#5E6AD2"
	}
	pal := p.Light
	if pal == nil || dark && p.Dark != nil {
		pal = p.Dark
	}
	if pal == nil {
		return "#F5F5F6", "#FFFFFF", "#1B1B1E", p.Accent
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
	// 构建与写入缓存全程持有读锁，与 RegisterInstalled 的写锁互斥：
	// 外部包刷新时不会出现「旧主题在 Delete 之后又被写回缓存」的竞态。
	skinRegistryMu.RLock()
	p := skinPacks[id]
	if p == nil {
		skinRegistryMu.RUnlock()
		return ThemeFor(accent)
	}
	built := adat.New(buildSkinConfig(p))
	actual, _ := skinThemes.LoadOrStore(id, built)
	skinRegistryMu.RUnlock()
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
	v, ok := skinTokenMeta.Load(*tk)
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

func skinRGBA(s string) style.Color {
	c, err := sk.ParsedColor(s)
	if err != nil {
		return style.Transparent
	}
	return style.RGBA(c.R, c.G, c.B, float32(c.A)/255)
}

func skinOpaque(s string) style.Color {
	c := skinRGBA(s)
	c.A = 255
	return c
}

func skinHex(c style.Color) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0}
	vals := []uint8{c.R, c.G, c.B}
	for i, v := range vals {
		b[1+i*2] = digits[v>>4]
		b[2+i*2] = digits[v&15]
	}
	return string(b)
}

func skinContrast(a, b style.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	lum := func(c style.Color) float64 {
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
func readableToward(fg style.Color, ink style.Color, backgrounds []style.Color, target float64) style.Color {
	ok := func(c style.Color) bool {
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

// readableSemantic calibrates a status seed on neutral/accent surfaces first,
// then on the translucent status backgrounds derived from the calibrated
// color itself. Two short passes converge without changing the palette's hue
// family; Theme audit still rejects a pack if the target cannot be reached.
func readableSemantic(seed, ink, card style.Color, surfaces []style.Color, target float64) style.Color {
	col := readableToward(seed, ink, surfaces, target)
	for pass := 0; pass < 3; pass++ {
		bgs := append([]style.Color(nil), surfaces...)
		bgs = append(bgs,
			lobetheme.Mix(card, col, 0.085),
			lobetheme.Mix(card, col, 0.15),
			lobetheme.Mix(card, col, 0.22),
		)
		next := readableToward(col, ink, bgs, target+0.1)
		if next == col {
			break
		}
		col = next
	}
	col.A = 255
	return col
}

func bestForeground(bg style.Color) style.Color {
	black := style.RGB(0, 0, 0)
	white := style.RGB(255, 255, 255)
	if skinContrast(black, bg) >= skinContrast(white, bg) {
		return black
	}
	return white
}

// skinReadableSurfaces lists every background on which the host paints themed
// text or icons: opaque page/card/sheet surfaces, opaque selected/hover accent
// tints, and the translucent accent fills (hover, avatar chips, search marks)
// composited over any of those. A foreground that clears these also clears the
// nested active-row + hover combinations, not only flat page surfaces.
func skinReadableSurfaces(raw style.Color, bases ...style.Color) []style.Color {
	out := append([]style.Color(nil), bases...)
	for _, bg := range bases {
		for _, tint := range [...]float32{0.075, 0.14, 0.15} {
			out = append(out, lobetheme.Mix(bg, raw, tint))
		}
	}
	return out
}

// skinCodeBackgrounds lists the surfaces on which lobe-mygo paints syntax
// spans: Outlined code uses the card, Snippet uses paper2, and the default
// Filled highlighter composites the pack's translucent hover fill over card.
func skinCodeBackgrounds(tk *lobetheme.Tokens) []style.Color {
	filled := tk.BgContainer
	if hover := tk.FillQuaternary; hover.A == 255 {
		filled = hover
	} else if hover.A != 0 {
		opaque := hover
		opaque.A = 255
		filled = lobetheme.Mix(tk.BgContainer, opaque, float32(hover.A)/255)
	}
	return []style.Color{tk.BgContainer, tk.FillTertiary, filled}
}

// auditSkinTokens is the runtime invariant for installed packs. Static pack
// validation can only compare authored paper/ink pairs; it cannot see derived
// surfaces, raw accent fills, hover states or syntax colors. Any pack whose
// generated theme misses these targets is reported and never registered.
func auditSkinTokens(tk *lobetheme.Tokens) error {
	if tk == nil {
		return fmt.Errorf("nil tokens")
	}
	raw := tk.Primary
	raw.A = 255
	bgs := skinReadableSurfaces(raw, tk.BgLayout, tk.BgContainer, tk.BgElevated,
		tk.BgContainerSecondary, tk.PrimaryBg, tk.PrimaryBgHover)
	for _, bg := range bgs {
		if bg.A != 255 {
			return fmt.Errorf("derived background is not opaque: %v", bg)
		}
	}
	roles := []struct {
		name string
		c    style.Color
	}{
		{"text", tk.Text}, {"label", tk.TextLabel}, {"secondary", tk.TextSecondary},
		{"description", tk.TextDescription}, {"tertiary", tk.TextTertiary},
		{"placeholder", tk.TextPlaceholder}, {"quaternary/comment", tk.TextQuaternary},
		{"accent", tk.PrimaryText}, {"accent hover", tk.PrimaryTextHover},
		{"accent pressed", tk.PrimaryTextActive}, {"link", tk.Link},
		{"link hover", tk.LinkHover}, {"link pressed", tk.LinkActive},
		{"info", tk.Info}, {"info hover", tk.InfoHover}, {"info pressed", tk.InfoActive},
		{"info text", tk.InfoText}, {"info text hover", tk.InfoTextHover},
		{"info text pressed", tk.InfoTextActive},
		{"syntax keyword", tk.Info}, {"syntax string", tk.Success},
		{"syntax type", tk.Warning}, {"syntax property", tk.Volcano},
		{"syntax function", tk.Geekblue}, {"syntax attribute", tk.Purple},
		{"error", tk.Error}, {"warning", tk.Warning}, {"success", tk.Success},
	}
	for _, role := range roles {
		if role.c.A != 255 {
			return fmt.Errorf("%s is not opaque", role.name)
		}
		for _, bg := range bgs {
			if got := skinContrast(role.c, bg); got+0.005 < 4.5 {
				return fmt.Errorf("%s contrast %.2f < 4.5 on %v", role.name, got, bg)
			}
		}
	}
	for _, bg := range skinCodeBackgrounds(tk) {
		for _, syntax := range []struct {
			name string
			c    style.Color
		}{
			{"syntax text/fallback", tk.Text}, {"syntax keyword", tk.Info}, {"syntax string", tk.Success},
			{"syntax type", tk.Warning}, {"syntax property", tk.Volcano},
			{"syntax function", tk.Geekblue}, {"syntax attribute", tk.Purple},
			{"syntax comment", tk.TextQuaternary}, {"syntax invalid", tk.Error},
		} {
			if got := skinContrast(syntax.c, bg); got+0.005 < 4.5 {
				return fmt.Errorf("%s contrast %.2f < 4.5 on code background %v", syntax.name, got, bg)
			}
		}
	}
	for _, bg := range []style.Color{tk.Primary, tk.PrimaryHover, tk.PrimaryActive} {
		if got := skinContrast(tk.PrimaryForeground, bg); got+0.005 < 4.5 {
			return fmt.Errorf("primary fill foreground contrast %.2f < 4.5 on %v", got, bg)
		}
	}
	for _, status := range []struct {
		name string
		fg   style.Color
		bgs  []style.Color
	}{
		{"error text on tint", tk.Error, []style.Color{tk.ErrorBg, tk.ErrorBgHover, tk.ErrorBgActive}},
		{"success text on tint", tk.Success, []style.Color{tk.SuccessBg, tk.SuccessBgHover}},
		{"warning text on tint", tk.Warning, []style.Color{tk.WarningBg, tk.WarningBgHover}},
	} {
		if status.fg.A != 255 {
			return fmt.Errorf("%s is not opaque", status.name)
		}
		for _, bg := range status.bgs {
			if got := skinContrast(status.fg, bg); got+0.005 < 4.5 {
				return fmt.Errorf("%s contrast %.2f < 4.5 on %v", status.name, got, bg)
			}
		}
	}
	border, hover := ControlBorder(tk), ControlBorderHover(tk)
	if border.A != 255 || hover.A != 255 {
		return fmt.Errorf("control borders must be opaque")
	}
	for _, bg := range []style.Color{tk.BgLayout, tk.BgContainer, tk.BgElevated, tk.BgContainerSecondary} {
		if got := skinContrast(border, bg); got+0.005 < 3.0 {
			return fmt.Errorf("control border contrast %.2f < 3.0 on %v", got, bg)
		}
	}
	if hover == border {
		return fmt.Errorf("control hover border equals resting border")
	}
	return nil
}

// auditSkinTheme checks every authored mode and the native accent foreground
// before an external pack can enter the catalog.
func auditSkinTheme(th *adat.Theme, p *sk.Pack) error {
	var modes []bool
	if p.Light != nil {
		modes = append(modes, false)
	}
	if p.Dark != nil {
		modes = append(modes, true)
	}
	for _, dark := range modes {
		label := "light"
		if dark {
			label = "dark"
		}
		tk := th.Tokens(dark)
		if got := SkinOf(&tk); got != p.ID {
			return fmt.Errorf("%s: token metadata belongs to %q", label, got)
		}
		if err := auditSkinTokens(&tk); err != nil {
			return fmt.Errorf("%s: %v", label, err)
		}
		nt := th.NativeTheme(dark)
		if got := skinContrast(nt.AccentText, nt.Accent); got+0.005 < 4.5 {
			return fmt.Errorf("%s: native accent foreground contrast %.2f < 4.5", label, got)
		}
	}
	return nil
}

// accessibleAccent returns the accent used for native interactive components
// and text/icons on a palette: the pack's authored accent adjusted only as
// much as needed for 4.5:1 on the palette surfaces, including accent tints.
func accessibleAccent(raw style.Color, ink style.Color, dark bool, bgs []style.Color) style.Color {
	toward := style.RGB(0, 0, 0)
	if dark {
		toward = style.RGB(255, 255, 255)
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
	var lightInfo, darkInfo skinTokenInfo
	if p.Dark != nil {
		darkInfo = applySkinPalette(&dark, p, p.Dark, true)
	}
	if p.Light != nil {
		lightInfo = applySkinPalette(&light, p, p.Light, false)
	} else {
		light = dark
		light.Dark = false
		lightInfo = darkInfo
	}
	cfg := lobetheme.NewConfig(light, dark)
	// NewConfig 会规范化两套令牌的 Dark 标志。以最终令牌值（而非易碰撞的
	// 几个主色字段）为键登记元数据，这样自定义皮肤即使色板相近，SkinOf、
	// 控件边界和插件主题也不会串到另一套皮肤；单色包的两个分支同样安全。
	if lightInfo.id != "" {
		skinTokenMeta.Store(*cfg.Tokens(false), lightInfo)
	}
	if p.Dark != nil {
		skinTokenMeta.Store(*cfg.Tokens(true), darkInfo)
	}
	applySkinNative(cfg.Theme(false), &light, p, false, lightInfo)
	applySkinNative(cfg.Theme(true), &dark, p, true, darkInfo)
	return cfg
}

func applySkinPalette(tk *lobetheme.Tokens, p *sk.Pack, pal *sk.Palette, dark bool) skinTokenInfo {
	paper := skinOpaque(pal.Paper)
	paper2 := skinOpaque(pal.Paper2)
	card := skinOpaque(pal.Card)
	sheet := skinOpaque(pal.Sheet)
	ink := skinOpaque(pal.Ink)
	ink2 := skinOpaque(pal.Ink2)
	mute := skinOpaque(pal.Mute)

	tk.Dark = dark
	tk.BgLayout, tk.BgContainer = paper, card
	tk.BgElevated = sheet
	tk.BgBase = sheet
	tk.BgContainerSecondary = paper2
	tk.BgSpotlight = paper2
	tk.BgContainerDisabled = paper2
	tk.BgBlur = paper
	tk.BgMask = style.RGBA(0, 0, 0, 120.0/255)
	if dark {
		tk.BgMask = style.RGBA(0, 0, 0, 150.0/255)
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
	// 零阴影口径对皮肤同样生效:分层靠发丝线与底色,不靠投影。
	tk.Shadow = style.Transparent

	// Accent: raw fill for authored character, and a readable ink for text,
	// icons and native Onevra components.
	raw := skinOpaque(p.Accent)
	rawFG := bestForeground(raw)
	hover, pressed := raw, raw
	if rawFG.R == 0 {
		hover = lobetheme.Mix(raw, style.RGB(255, 255, 255), 0.10)
		pressed = lobetheme.Mix(raw, style.RGB(255, 255, 255), 0.20)
	} else {
		hover = lobetheme.Mix(raw, style.RGB(0, 0, 0), 0.12)
		pressed = lobetheme.Mix(raw, style.RGB(0, 0, 0), 0.25)
	}
	applyAccent(tk, [4]string{skinHex(raw), skinHex(hover), skinHex(pressed), skinHex(rawFG)})
	bgs := skinReadableSurfaces(raw, paper, card, sheet, paper2, tk.PrimaryBg, tk.PrimaryBgHover)
	accentInk := accessibleAccent(raw, ink, dark, bgs)
	toward := style.RGB(0, 0, 0)
	if dark {
		toward = style.RGB(255, 255, 255)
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
	secondary := readableToward(ink2, ink, bgs, 4.6)
	description := readableToward(mute, ink, bgs, 4.8)
	tk.Text = ink
	tk.TextBase, tk.TextHeading = ink, ink
	tk.TextLabel = lobetheme.Mix(ink, secondary, 0.42)
	tk.TextSecondary = secondary
	tk.TextDescription, tk.TextTertiary = description, description
	tk.TextPlaceholder = description
	// TextQuaternary 也被代码块的注释等真实小字使用，不能只按装饰图标
	// 的 3:1 处理；与其它正文角色一样保留 4.5:1 以上。
	tk.TextQuaternary = readableToward(mute, ink, bgs, 4.6)
	// faint 是包给最弱/禁用文字的色阶；保留作者 alpha，合成到纸面上，
	// 而不是把半透明颜色直接当文字色。禁用态按 WCAG 不强制 4.5:1。
	faint := skinRGBA(pal.Faint)
	faintAlpha := float32(faint.A) / 255
	faint.A = 255
	tk.TextDisabled = lobetheme.Mix(paper, faint, faintAlpha)
	tk.TextLightSolid = style.RGB(255, 255, 255)
	tk.Icon, tk.IconHover = secondary, ink
	tk.White = style.RGB(255, 255, 255)

	// Semantic colors are the pack's signal/good/warn, adjusted for text on
	// both neutral/accent surfaces and their own tinted status badges.
	errCol := readableSemantic(skinOpaque(pal.Signal), ink, card, bgs, 4.55)
	goodCol := readableSemantic(skinOpaque(pal.Good), ink, card, bgs, 4.55)
	warnCol := readableSemantic(skinOpaque(pal.Warn), ink, card, bgs, 4.55)
	tk.BlueActive, tk.GoldActive, tk.GrayActive = accentInk, warnCol, secondary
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
	// Info 会被语法高亮等当作文本色使用；文字角色统一取可读强调色，
	// 原始包主色仍保留在 Primary 供实心填充与预览使用。
	tk.Info, tk.InfoHover, tk.InfoActive = accentInk, accHover, accPressed
	tk.InfoBg, tk.InfoBgHover, tk.InfoBorder, tk.InfoBorderHover = tk.PrimaryBg, tk.PrimaryBgHover, tk.PrimaryBorder, tk.PrimaryBorderHover
	tk.InfoFill, tk.InfoFillSecondary, tk.InfoFillTertiary, tk.InfoFillQuaternary =
		tk.PrimaryFill, tk.PrimaryFillSecondary, tk.PrimaryFillTertiary, tk.PrimaryFillQuaternary
	// lobe-mygo 的代码高亮读取 Info/Success/Warning/Volcano/Geekblue/Purple。
	// 皮肤不沿用外层 Lobe 默认调色板，而把命名角色收敛到皮肤的可读语义色；
	// 红绿信号色在 Bowel 包中各有独立出处，函数/数字/属性仍可彼此区分。
	tk.Volcano, tk.Geekblue, tk.Purple = warnCol, goodCol, errCol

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
	ctrl := readableToward(mute, ctrlToward, []style.Color{paper, card, sheet, paper2}, 3.05)
	ctrl.A = 255
	hoverCtrl := readableToward(mute, ctrlToward, []style.Color{paper, card, sheet, paper2}, 5.5)
	if hoverCtrl == ctrl {
		hoverCtrl = lobetheme.Mix(ctrl, ink, 0.18)
	}
	hoverCtrl.A = 255
	return skinTokenInfo{id: p.ID, border: ctrl, hover: hoverCtrl}
}

func applySkinNative(nt *ui.Theme, tk *lobetheme.Tokens, p *sk.Pack, dark bool, info skinTokenInfo) {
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
