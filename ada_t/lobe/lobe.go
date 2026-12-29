// Package lobe 是 ada_t 自维护的视觉令牌与主题。
//
// mygo v1.0.0-beta.16 没有 lobe-mygo 适配版(其 theme 包在 beta 上
// ui.Color 已不存在),批 2 起放弃 lobe-mygo 依赖:令牌值(源自
// @lobehub/ui,经 lobe-mygo MIT 生成表)转入本包 tokens.go 自维护,
// 颜色改用 mygo/style.Color。Tokens/Config/Light/Dark/NewConfig/Mix
// 等名字与字段与 lobe-mygo pkg/theme 对齐,ada_chat 批 3 只需换 import。
//
// 同一套令牌喂两层:
//   - 原生渲染层:mygo *ui.Theme(ApplyNative/NativeTheme),backend 据此绘制控件;
//   - 插件层:ada_t 扁平主题表(FlatTokens/ApplyFlat),写入 ctx.theme() 与模板 `theme.*`。
package lobe

import (
	"fmt"
	"math"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Size 是控件尺寸档(与 lobe-mygo theme.Size 对齐)。
type Size int

const (
	Middle Size = iota
	Small
	Large
)

// Light 返回内置亮色令牌副本。
func Light() *Tokens {
	t := lightTokens
	return &t
}

// Dark 返回内置暗色令牌副本。
func Dark() *Tokens {
	t := darkTokens
	return &t
}

// ColorTokenNames 返回全部颜色令牌名。
func ColorTokenNames() []string {
	return append([]string(nil), colorTokenNames...)
}

// Mix 按 t(0..1)把 c 混向 o(预乘 alpha 插值,与 lobe-mygo theme.Mix 一致)。
func Mix(c, o s.Color, t float32) s.Color {
	t = max(0, min(t, 1))
	ca, oa := float64(c.A)/255, float64(o.A)/255
	a := ca*(1-float64(t)) + oa*float64(t)
	if a == 0 {
		return s.RGBA(0, 0, 0, 0)
	}
	ch := func(x, y uint8) uint8 {
		v := (float64(x)*ca*(1-float64(t)) + float64(y)*oa*float64(t)) / a
		return uint8(math.Round(v))
	}
	return s.RGBA(ch(c.R, o.R), ch(c.G, o.G), ch(c.B, o.B), float32(a))
}

// FillBorder 是填充面描边色(亮/暗取不同填充档)。
func (t *Tokens) FillBorder() s.Color {
	if t.Dark {
		return t.FillSecondary
	}
	return t.Fill
}

// FillBorderStrong 是更强的填充面描边色。
func (t *Tokens) FillBorderStrong() s.Color {
	if t.Dark {
		return t.Fill
	}
	return Mix(t.Fill, t.Text, 0.15)
}

// Theme 把令牌映射成 mygo 原生主题(与 lobe-mygo Tokens.Theme 字段映射一致)。
func (t *Tokens) Theme() *ui.Theme {
	return &ui.Theme{
		Dark:           t.Dark,
		Background:     t.BgLayout,
		Surface:        t.FillTertiary,
		SurfaceHover:   t.FillSecondary,
		SurfacePressed: t.Fill,
		Border:         t.FillBorder(),
		Text:           t.Text,
		TextMuted:      t.TextSecondary,
		Accent:         t.Primary,
		AccentHover:    t.PrimaryHover,
		AccentPressed:  t.PrimaryActive,
		AccentText:     t.PrimaryForeground,
		Danger:         t.Error,
		Warning:        t.Warning,
		Success:        t.Success,
		Selection:      t.Yellow9,
		// 菜单/下拉高亮走中性悬停面,不用强调色满填(beta.17 新增字段,
		// 留空回退 Accent/AccentText);与行悬停同口径。
		MenuHighlight:     t.FillSecondary,
		MenuHighlightText: t.Text,
		Focus:             t.Info.Alpha(0.9),
		FocusRingWidth:    2,
		FocusRingOffset:   2,
		Scrollbar:         t.TextQuaternary,
		ScrollbarWidth:    6,
		Radius:            t.BorderRadius,
		Spacing:           4,
		FontSize:          t.FontSize,
	}
}

// Elevation 是 Lobe UI 的阴影档:BoxShadow 对话框、BoxShadowSecondary
// 弹层/菜单、BoxShadowTertiary 提示。
type Elevation int

const (
	BoxShadow Elevation = iota
	BoxShadowSecondary
	BoxShadowTertiary
)

type shadowLayer struct{ y, blur, spread, light, dark float32 }

var shadowLayers = map[Elevation][]shadowLayer{
	BoxShadow: {
		{40, 80, 0, 0.06, 0.09}, {20, 40, 0, 0.05, 0.08}, {10, 20, 0, 0.04, 0.06},
		{5, 10, 0, 0.03, 0.05}, {2, 4, 0, 0.02, 0.03},
	},
	BoxShadowSecondary: {
		{17.5, 23.4, 0, 0.04, 0.06}, {9.4, 12.5, 0, 0.03, 0.05}, {5.25, 7, 0, 0.02, 0.03},
		{2.8, 3.7, -2, 0.01, 0.02}, {1.2, 1.5, 0, 0.01, 0.02},
	},
	BoxShadowTertiary: {{1, 2, 0, 0.04, 0.06}, {2, 4, 0, 0.02, 0.03}},
}

// Elevate 给元素加该档阴影与 Lobe UI 的一像素描边环。
func (t *Tokens) Elevate(e ui.Element, level Elevation) ui.Element {
	layers := shadowLayers[level]
	shadows := make([]s.BoxShadow, 0, len(layers)+1)
	for _, l := range layers {
		a := l.light
		if t.Dark {
			a = l.dark
		}
		shadows = append(shadows, s.BoxShadow{Y: l.y, Blur: l.blur, Spread: l.spread, Color: s.RGBA(0, 0, 0, a)})
	}
	if t.Dark {
		shadows = append(shadows, s.BoxShadow{Spread: 1, Color: s.RGBA(255, 255, 255, 0.18)})
	} else {
		shadows = append(shadows, s.BoxShadow{Spread: 1, Color: s.RGBA(0, 0, 0, 0.05)})
	}
	return e.Style(s.Shadow(shadows))
}

// Config 是一套明/暗令牌(应用品牌色等)。用 NewConfig 建一次并长期持有,
// 不要每帧构造:每个 Config 都被登记(TokensOf 靠它反查)。
type Config struct {
	light, dark           Tokens
	lightTheme, darkTheme *ui.Theme
}

// configs 把 Config 造出的主题映射回令牌,TokensOf 据此跟随当前窗口主题。
var configs sync.Map // *ui.Theme -> *Tokens

var defaultConfig = NewConfig(lightTokens, darkTokens)

// NewConfig 从明/暗两套令牌构造 Config(Dark 字段按位置校正)。
func NewConfig(light, dark Tokens) *Config {
	light.Dark, dark.Dark = false, true
	cfg := &Config{light: light, dark: dark}
	cfg.lightTheme, cfg.darkTheme = cfg.light.Theme(), cfg.dark.Theme()
	configs.Store(cfg.lightTheme, &cfg.light)
	configs.Store(cfg.darkTheme, &cfg.dark)
	return cfg
}

// DefaultConfig 返回内置 Lobe UI 令牌的 Config。
func DefaultConfig() *Config { return defaultConfig }

// Apply 让窗口跟随系统明暗使用本 Config 的主题(retained:在 view 里调一次)。
func (cfg *Config) Apply(c *ui.Context) {
	c.SetThemes(cfg.lightTheme, cfg.darkTheme)
}

// Theme 返回明或暗的 mygo 原生主题。
func (cfg *Config) Theme(dark bool) *ui.Theme {
	if dark {
		return cfg.darkTheme
	}
	return cfg.lightTheme
}

// Tokens 返回明或暗令牌副本。
func (cfg *Config) Tokens(dark bool) *Tokens {
	t := cfg.light
	if dark {
		t = cfg.dark
	}
	return &t
}

// TokensOf 返回当前窗口主题对应的令牌副本:主题由某 Config 造出时是它的
// 令牌,否则回退内置明/暗令牌。
func TokensOf(c *ui.Context) *Tokens {
	th := c.Theme()
	if tk, ok := configs.Load(th); ok {
		t := *tk.(*Tokens)
		return &t
	}
	return defaultConfig.Tokens(th.Dark)
}

// Theme 是一套视觉主题(明/暗令牌 + 跟随系统明暗)。
//
// 应用级创建一次并复用,不要每帧构造;零值不可用,用 Default/New/NewTokens。
type Theme struct {
	cfg *Config
}

// Default 返回内置 Lobe UI 令牌主题(明/暗自动跟随系统外观)。
func Default() *Theme { return &Theme{cfg: defaultConfig} }

// New 包装一个已构造的 Config;nil 等价于 Default。
func New(cfg *Config) *Theme {
	if cfg == nil {
		return Default()
	}
	return &Theme{cfg: cfg}
}

// NewTokens 从明/暗两套令牌构造主题(自定义品牌色等)。
func NewTokens(light, dark Tokens) *Theme {
	return &Theme{cfg: NewConfig(light, dark)}
}

// Config 返回底层 Config。
func (t *Theme) Config() *Config {
	if t == nil || t.cfg == nil {
		return defaultConfig
	}
	return t.cfg
}

// ApplyNative 在 view 里应用原生主题:窗口跟随系统明暗在本主题的
// 明/暗两套之间切换(retained API 调一次即可,不再每帧应用)。
func (t *Theme) ApplyNative(c *ui.Context) { t.Config().Apply(c) }

// NativeTheme 返回 mygo *ui.Theme(明或暗;供 ui.Themed / c.SetTheme 使用)。
func (t *Theme) NativeTheme(dark bool) *ui.Theme { return t.Config().Theme(dark) }

// Tokens 返回原始令牌副本(明或暗)。
func (t *Theme) Tokens(dark bool) Tokens { return *t.Config().Tokens(dark) }

// FlatTokens 返回 ada_t 扁平主题表(明或暗),键与 ada_chat 约定一致:
//
//	表面:dark、bg(侧栏/凹面)、panel(主区)、elevated(浮层)、fillHover(行悬停)、
//	      fillSelected(行选中)、border(发丝线)、divider(分隔线)、
//	      controlBorder/controlBorderHover(输入框等控件边界,比发丝线深);
//	实心:solid/solidHover/solidActive/solidText(中性实心主按钮组,不用强调色),
//	      disabledBg/disabledText(禁用态中性灰底+三级字,与宿主按钮同口径);
//	文字:fg、muted、tertiary;
//	强调:accent/accentHover(填充)、accentBg(淡底)、accentText(accent 上的前景)、
//	      accentInk/accentInkHover/accentInkActive(强调色作文字/链接/图标时的可读档);
//	语义:error/errorText/errorBg、success/successText/successBg、
//	      warning/warningText/warningBg、info/infoText/infoBg;
//	间距:spaceXS(2)、spaceSM(4)、spaceMD(6)、spaceLG(8)、spaceXL(12)、space2XL(16);
//	字号:fontCaption(12)、fontLabel(13,插件正文)、fontBody(14)、
//	      fontPageTitle(15,插件页/区块标题配 600)、fontTitle(16)、fontHeading(18);
//	圆角:radius/radiusSM/radiusMD/radiusLG(均为主题值,原生外观上限 6)、
//	      radiusDialog(12,仅 Modal 弹窗)。
//
// 表里颜色为 #rrggbb;间距/字号/圆角为数值。传给 adat.App.SetTheme / embed.SetTheme 后,
// 插件可在 ctx.theme() 与模板 `theme.<key>` 里读取。宿主保证整表下发,
// 插件不要再写硬编码回退色。controlBorder 在此是原生外观默认值,
// ada_chat 会按当前皮肤覆盖(见 design.FlatTokensOf)。
func (t *Theme) FlatTokens(dark bool) map[string]any {
	tk := t.Config().Tokens(dark)
	return map[string]any{
		"dark":               tk.Dark,
		"bg":                 hexOf(tk.BgLayout),
		"panel":              hexOf(tk.BgContainer),
		"elevated":           hexOf(tk.BgElevated),
		"fg":                 hexOf(tk.Text),
		"muted":              hexOf(tk.TextSecondary),
		"tertiary":           hexOf(tk.TextTertiary),
		"accent":             hexOf(tk.Primary),
		"accentHover":        hexOf(tk.PrimaryHover),
		"accentBg":           hexOf(tk.PrimaryBg),
		"accentText":         hexOf(tk.PrimaryForeground),
		"accentInk":          hexOf(tk.PrimaryText),
		"accentInkHover":     hexOf(tk.PrimaryTextHover),
		"accentInkActive":    hexOf(tk.PrimaryTextActive),
		"solid":              hexOf(tk.BgSolid),
		"solidHover":         hexOf(tk.BgSolidHover),
		"solidActive":        hexOf(tk.BgSolidActive),
		"solidText":          hexOf(solidForeground(tk.BgSolid)),
		"disabledBg":         hexOf(tk.BgContainerDisabled),
		"disabledText":       hexOf(tk.TextTertiary),
		"fillHover":          hexOf(tk.FillTertiary),
		"fillSelected":       hexOf(tk.FillSecondary),
		"border":             hexOf(tk.Border),
		"divider":            hexOf(tk.BorderSecondary),
		"controlBorder":      "#8a8a92",
		"controlBorderHover": hexOf(controlBorderHover(tk)),
		"error":              hexOf(tk.Error),
		"errorText":          hexOf(tk.ErrorText),
		"errorBg":            hexOf(tk.ErrorBg),
		"success":            hexOf(tk.Success),
		"successText":        hexOf(tk.SuccessText),
		"successBg":          hexOf(tk.SuccessBg),
		"warning":            hexOf(tk.Warning),
		"warningText":        hexOf(tk.WarningText),
		"warningBg":          hexOf(tk.WarningBg),
		"info":               hexOf(tk.Info),
		"infoText":           hexOf(tk.InfoText),
		"infoBg":             hexOf(tk.InfoBg),
		"spaceXS":            2.0,
		"spaceSM":            4.0,
		"spaceMD":            6.0,
		"spaceLG":            8.0,
		"spaceXL":            12.0,
		"space2XL":           16.0,
		"fontCaption":        12.0,
		"fontLabel":          13.0,
		"fontBody":           float64(tk.FontSize),
		"fontPageTitle":      15.0,
		"fontTitle":          float64(tk.FontSizeLG),
		"fontHeading":        18.0,
		"radius":             float64(tk.BorderRadiusSM),
		"radiusSM":           float64(tk.BorderRadiusSM),
		"radiusMD":           float64(tk.BorderRadius),
		"radiusLG":           float64(tk.BorderRadiusLG),
		"radiusDialog":       12.0,
	}
}

// Sink 是 ada_t 主题令牌接收端(如 *adat.App;实现 SetTheme(map[string]any) error)。
type Sink interface {
	SetTheme(tokens map[string]any) error
}

// ApplyFlat 把扁平令牌(FlatTokens)下发给 sink。
func (t *Theme) ApplyFlat(sink Sink, dark bool) error {
	if sink == nil {
		return fmt.Errorf("lobe: nil Sink")
	}
	return sink.SetTheme(t.FlatTokens(dark))
}

// solidForeground 按实心底亮度选黑/白前景:浅色实心(近黑)配白字,
// 暗色实心(近白)配深字,皮肤包改了 BgSolid 也自动跟随。
func solidForeground(c s.Color) s.Color {
	lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	if lum > 140 {
		return s.RGB(20, 21, 23)
	}
	return s.RGB(255, 255, 255)
}

// controlBorderHover 是控件悬停边界的原生默认值(与 ada_chat
// design.ControlBorderHover 同值);皮肤覆盖由宿主在下发前写入。
func controlBorderHover(tk *Tokens) s.Color {
	if tk.Dark {
		return s.RGB(0xB0, 0xB0, 0xB8)
	}
	return s.RGB(0x62, 0x62, 0x6A)
}

// hexOf 把颜色转为 #rrggbb(忽略 alpha)。
func hexOf(c s.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
