// Package design 是桌面宿主的单一设计令牌入口。
//
// 视觉基线来自 Onevra 组件库(github.com/oneo-me/onevra/source/theme):
//   - 暖白 / 暖炭的中性面,赤陶色(terracotta)作为唯一默认强调色;
//   - 明暗两套配色都直接读取 Onevra 的 theme.Palette,再映射到宿主与
//     lobe-mygo 控件共用的令牌表。这样宿主、原生控件、反馈组件和 UI 插件
//     读到的是同一套暖色层次,不再各自维护冷灰色;
//   - 文字与语义色在 Onevra 色相上做可读性校准,保证小字仍满足 WCAG AA;
//   - 保留主色调个性化:默认赤陶,也可切换成其他经过对比度校验的预设。
package design

import (
	mui "github.com/egoist/mygo/ui"
	adat "github.com/issueye/ada_t/lobe"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
	onevra "github.com/oneo-me/onevra/source/theme"
)

// AccentPreset 是一个可选主色调:Key 持久化进 Prefs.Accent,Label 给读屏与 tooltip。
type AccentPreset struct {
	Key   string
	Label string
}

// accentSpec 是一套主色调在明/暗两套主题里的完整状态色(主色/悬停/按下/前景)。
type accentSpec struct {
	AccentPreset
	light [4]string // Primary, PrimaryHover, PrimaryActive, PrimaryForeground
	dark  [4]string
}

// accentSpecs 是全部预设。第一项赤陶取自 Onevra 调色板,是默认主色。
// 其余预设保留为个性化选项,都沿用 Onevra 的暖中性面与同一套语义色。
var accentSpecs = []accentSpec{
	{
		AccentPreset{"terracotta", "赤陶"},
		[4]string{"#BD481B", "#A63F18", "#8E3614", "#FFFFFF"},
		[4]string{"#ED986E", "#EFA47F", "#D18661", "#291B14"},
	},
	{
		AccentPreset{"blue", "靛蓝"},
		[4]string{"#2563EB", "#1D4ED8", "#1E40AF", "#FFFFFF"},
		[4]string{"#60A5FA", "#93C5FD", "#3B82F6", "#0B1220"},
	},
	{
		AccentPreset{"violet", "紫罗兰"},
		[4]string{"#7C3AED", "#6D28D9", "#5B21B6", "#FFFFFF"},
		[4]string{"#A78BFA", "#C4B5FD", "#9271F7", "#0B1220"},
	},
	{
		AccentPreset{"teal", "青碧"},
		[4]string{"#0F766E", "#115E59", "#134E4A", "#FFFFFF"},
		[4]string{"#5EEAD4", "#99F6E4", "#2DD4BF", "#042F2E"},
	},
	{
		AccentPreset{"green", "松绿"},
		[4]string{"#15803D", "#166534", "#14532D", "#FFFFFF"},
		[4]string{"#86EFAC", "#BBF7D0", "#4ADE80", "#052E16"},
	},
	{
		AccentPreset{"amber", "琥珀"},
		[4]string{"#B45309", "#92400E", "#78350F", "#FFFFFF"},
		[4]string{"#FCD34D", "#FDE68A", "#FBBF24", "#451A03"},
	},
	{
		AccentPreset{"rose", "玫红"},
		[4]string{"#BE185D", "#9D174D", "#831843", "#FFFFFF"},
		[4]string{"#FDA4AF", "#FECDD3", "#FB7185", "#4C0519"},
	},
}

// DefaultAccent 是没有保存偏好时的主色调:Onevra 的赤陶色。
const DefaultAccent = "terracotta"

// themes 按 key 保存预建主题:lobe-mygo 会记住每个 Config 的主题指针,
// 所以必须在包初始化时一次性建好,不能按帧新建。
var themes = buildThemes()

func buildThemes() map[string]*adat.Theme {
	out := make(map[string]*adat.Theme, len(accentSpecs))
	for _, spec := range accentSpecs {
		out[spec.Key] = adat.New(configForSpec(spec))
	}
	return out
}

// Presets 返回可选主色调(按展示顺序,赤陶在首位)。
func Presets() []AccentPreset {
	out := make([]AccentPreset, len(accentSpecs))
	for i, s := range accentSpecs {
		out[i] = s.AccentPreset
	}
	return out
}

// NormalizeAccent 把空串/未知值归一成默认主色调;保存与渲染都用它。
// 旧版本保存的 "ink" 也归一到赤陶,升级后自然切换到 Onevra 外观。
func NormalizeAccent(key string) string {
	if _, ok := themes[key]; ok {
		return key
	}
	return DefaultAccent
}

// AccentLabel 返回主色调显示名。
func AccentLabel(key string) string {
	key = NormalizeAccent(key)
	for _, s := range accentSpecs {
		if s.Key == key {
			return s.Label
		}
	}
	return ""
}

// AccentHex 返回该预设在当前明暗下的主色十六进制值(用于设置页主题色的
// 色值读数)。值随明暗模式取对应的可读变体,与 Swatch 返回的填充色一致。
func AccentHex(key string, dark bool) string {
	key = NormalizeAccent(key)
	for _, s := range accentSpecs {
		if s.Key != key {
			continue
		}
		colors := s.light
		if dark {
			colors = s.dark
		}
		return colors[0]
	}
	return accentSpecs[0].light[0]
}

// Swatch 返回该预设在当前明暗下的色块颜色与可读前景色(用于设置页色点与勾选图标)。
func Swatch(key string, dark bool) (bg, fg mui.Color) {
	key = NormalizeAccent(key)
	for _, s := range accentSpecs {
		if s.Key != key {
			continue
		}
		colors := s.light
		if dark {
			colors = s.dark
		}
		return mui.Hex(colors[0]), mui.Hex(colors[3])
	}
	return mui.Hex("#BD481B"), mui.Hex("#FFFFFF")
}

// ThemeFor 返回指定主色调的主题;空串/未知值回落到赤陶。
func ThemeFor(accent string) *adat.Theme { return themes[NormalizeAccent(accent)] }

// ConfigFor 返回指定主色调的 lobe-mygo 配置,供 c.SetTheme / TokensOf 使用。
func ConfigFor(accent string) *lobetheme.Config { return ThemeFor(accent).Config() }

// Theme 返回默认(赤陶)主题。
func Theme() *adat.Theme { return ThemeFor(DefaultAccent) }

// Config 返回默认配置。
func Config() *lobetheme.Config { return ConfigFor(DefaultAccent) }

// FlatTokens 返回默认主色调下 UI 插件读的扁平令牌表。
func FlatTokens(dark bool) map[string]any { return ThemeFor(DefaultAccent).FlatTokens(dark) }

// FlatTokensFor 返回指定主色调下 UI 插件读的扁平令牌表。
func FlatTokensFor(accent string, dark bool) map[string]any {
	return ThemeFor(accent).FlatTokens(dark)
}

// AccentOf 从一组已应用的令牌反查主色调(兼容只拿到 theme.Tokens 的调用方,如插件宿主)。
func AccentOf(tk *lobetheme.Tokens) string {
	if tk == nil {
		return DefaultAccent
	}
	if info, ok := skinInfoForTokens(tk); ok {
		return "skin:" + info.id
	}
	for _, s := range accentSpecs {
		colors := s.light
		if tk.Dark {
			colors = s.dark
		}
		if mui.Hex(colors[0]) == tk.Primary {
			return s.Key
		}
	}
	return DefaultAccent
}

// FlatTokensOf 按已应用令牌的主色返回对应的扁平令牌表。
func FlatTokensOf(tk *lobetheme.Tokens) map[string]any {
	dark := tk != nil && tk.Dark
	if info, ok := skinInfoForTokens(tk); ok {
		if v, ok := skinThemes.Load(info.id); ok {
			return v.(*adat.Theme).FlatTokens(dark)
		}
	}
	return FlatTokensFor(AccentOf(tk), dark)
}

// baseTokens 把 Onevra 的明/暗调色板展开成宿主与 lobe-mygo 共用的令牌表。
//
// Onevra 的 theme.Theme 只声明了一小组原生角色(Background/Surface/Text/Accent 等),
// 而 lobe-mygo 的控件需要填充、边框、语义底色与悬停态等更细的角色。这里以
// Onevra 的值为锚点,在暖色轴上派生其余角色,不引入冷灰或第二种品牌色。
func baseTokens() (light, dark lobetheme.Tokens) {
	lp, dp := onevra.LightPalette(), onevra.DarkPalette()
	light, dark = *lobetheme.Light(), *lobetheme.Dark()

	applyLightStructure(&light, lp)
	applyDarkStructure(&dark, dp)

	// 语义色的色相取自 Onevra;浅色下当文字用时压深到 AA,底色保持柔和暖调。
	applyStatuses(&light, false,
		statusSeed{error: "#B4444C", success: "#047857", warning: "#B45309"})
	applyStatuses(&dark, true,
		statusSeed{error: "#E58F95", success: "#79BEA1", warning: "#E6B567"})

	// 命名色里的几个 active 值也被当作标签文字,保留可读的深色。
	light.BlueActive = mui.Hex("#0B69C7")
	light.GoldActive = mui.Hex("#8F5B00")
	light.GrayActive = mui.Hex("#66635C")
	dark.GrayActive = mui.Hex("#D0C8BC")
	dark.BlueActive = mui.Hex("#78B7F5")
	dark.GoldActive = mui.Hex("#F2BE68")
	return light, dark
}

// applyLightStructure 设置浅色暖白层次:页面、容器、控件面、填充与边框。
func applyLightStructure(tk *lobetheme.Tokens, p *mui.Theme) {
	// 外部区域(侧栏/顶栏)压成暖砂色,与对话卡的暖白拉开一档明度:
	// Onevra 原值 Background #fcfbf9 与 Surface #fefefd 几乎同色,边界只剩细线。
	layout, surface := mui.Hex("#E9DFCB"), p.Surface
	tk.BgLayout = layout
	tk.BgContainer = surface
	tk.BgBase = lobetheme.Mix(surface, uiRGB(255, 255, 255), 0.35)
	tk.BgContainerSecondary = lobetheme.Mix(layout, surface, 0.45)
	tk.BgElevated = lobetheme.Mix(surface, uiRGB(255, 255, 255), 0.55)
	tk.BgSpotlight = p.SurfaceHover
	tk.BgSolid = uiRGB(51, 49, 45)
	tk.BgSolidHover = uiRGB(70, 67, 61)
	tk.BgSolidActive = uiRGB(35, 33, 30)
	tk.BgContainerDisabled = p.SurfaceHover
	tk.BgMask = mui.RGBA(35, 29, 23, 0.36)

	// Fill 系列是悬停/选中/按下的叠加层:由浅到深,始终保持暖米灰而非蓝灰。
	tk.FillQuaternary = lobetheme.Mix(surface, p.Text, 0.035)
	tk.FillTertiary = p.SurfaceHover
	tk.FillSecondary = lobetheme.Mix(p.SurfaceHover, p.SurfacePressed, 0.58)
	tk.Fill = p.SurfacePressed
	tk.FillAlter = lobetheme.Mix(surface, p.Text, 0.025)
	tk.FillContent = lobetheme.Mix(surface, p.Text, 0.105)
	tk.FillContentHover = p.SurfacePressed
	tk.BgBlur = mui.RGBA(237, 230, 216, 0.85)

	tk.Border = p.Border
	tk.BorderSecondary = lobetheme.Mix(layout, p.Border, 0.78)
	tk.BorderDisabled = lobetheme.Mix(p.Border, p.Text, 0.10)
	tk.BorderBg = surface
	tk.Split = mui.RGBA(51, 49, 45, 0.08)
	tk.Shadow = mui.RGBA(51, 41, 31, 0.12)

	tk.Text = p.Text
	tk.TextBase = lobetheme.Mix(p.Text, uiRGB(0, 0, 0), 0.16)
	tk.TextHeading = tk.TextBase
	tk.TextLabel = lobetheme.Mix(p.Text, p.TextMuted, 0.42)
	tk.TextSecondary = p.TextMuted
	// 说明/三级文字不仅出现在暖白面板上，也会落在主色淡底的选中行和输入底上。
	// 比原值压深一档，使这些最常见的背景上都留出 4.5:1 的余量（约 4.67–5.98:1）。
	tk.TextDescription = mui.Hex("#5E5D54")
	tk.TextTertiary = mui.Hex("#5F5E55")
	tk.TextPlaceholder = p.TextMuted
	tk.TextQuaternary = mui.Hex("#8E8B82")
	tk.TextDisabled = lobetheme.Mix(p.TextMuted, surface, 0.48)
	tk.TextLightSolid = uiRGB(255, 255, 255)
	tk.Icon = p.TextMuted
	tk.IconHover = p.Text
	tk.White = uiRGB(255, 255, 255)

	tk.BorderRadiusXS = 4
	tk.BorderRadiusSM = 6
	tk.BorderRadius = 8
	tk.BorderRadiusLG = 12
	tk.ControlHeightXS = 20
	tk.ControlHeightSM = 28
	tk.ControlHeight = 36
	tk.ControlHeightLG = 44
	tk.FontSize = 14
	tk.FontSizeSM = 12
	tk.FontSizeLG = 16
	tk.FontWeightStrong = 600
}

// applyDarkStructure 设置暖炭色暗色层次。层与层之间按 Onevra 原调色板依次变亮,
// 文字使用被抬亮的陶土色/奶油白,不使用纯黑纯白。
func applyDarkStructure(tk *lobetheme.Tokens, p *mui.Theme) {
	// 暗色外部区域压深、对话卡抬亮一档,层次差与浅色同口径。
	layout := mui.Hex("#161412")
	surface := lobetheme.Mix(p.Surface, uiRGB(255, 255, 255), 0.04)
	tk.Dark = true
	tk.BgLayout = layout
	tk.BgContainer = surface
	tk.BgBase = lobetheme.Mix(layout, uiRGB(0, 0, 0), 0.18)
	tk.BgContainerSecondary = lobetheme.Mix(layout, surface, 0.42)
	tk.BgElevated = lobetheme.Mix(surface, p.SurfaceHover, 0.28)
	tk.BgSpotlight = p.SurfaceHover
	tk.BgSolid = mui.Hex("#F4EFE6")
	tk.BgSolidHover = uiRGB(255, 252, 246)
	tk.BgSolidActive = mui.Hex("#E5DED2")
	tk.BgContainerDisabled = p.SurfaceHover
	tk.BgMask = mui.RGBA(0, 0, 0, 0.46)

	tk.FillQuaternary = lobetheme.Mix(surface, p.Text, 0.035)
	tk.FillTertiary = p.SurfaceHover
	tk.FillSecondary = p.SurfacePressed
	tk.Fill = p.SurfacePressed
	tk.FillAlter = lobetheme.Mix(surface, p.Text, 0.025)
	tk.FillContent = lobetheme.Mix(surface, p.Text, 0.105)
	tk.FillContentHover = lobetheme.Mix(surface, p.Text, 0.16)
	tk.BgBlur = mui.RGBA(22, 20, 18, 0.85)

	tk.Border = p.Border
	tk.BorderSecondary = lobetheme.Mix(surface, p.Border, 0.55)
	tk.BorderDisabled = lobetheme.Mix(p.Border, p.Text, 0.12)
	tk.BorderBg = surface
	tk.Split = mui.RGBA(238, 234, 226, 0.09)
	tk.Shadow = mui.RGBA(0, 0, 0, 0.34)

	tk.Text = p.Text
	tk.TextBase = lobetheme.Mix(p.Text, uiRGB(255, 255, 255), 0.18)
	tk.TextHeading = tk.TextBase
	tk.TextLabel = lobetheme.Mix(p.Text, p.TextMuted, 0.45)
	tk.TextSecondary = p.TextMuted
	// 暗色下选中的主色淡底会被抬亮（尤其青碧/松绿/琥珀），次级说明色随之
	// 抬到比原生 TextMuted 更亮一档，保证所有主色淡底上仍 ≥5:1。
	tk.TextDescription = mui.Hex("#C4BDB1")
	tk.TextTertiary = mui.Hex("#C4BDB1")
	tk.TextPlaceholder = mui.Hex("#AFA89B")
	tk.TextQuaternary = mui.Hex("#938C81")
	tk.TextDisabled = mui.Hex("#827B70")
	tk.TextLightSolid = uiRGB(255, 255, 255)
	tk.Icon = p.TextMuted
	tk.IconHover = p.Text
	tk.White = uiRGB(255, 255, 255)

	tk.BorderRadiusXS = 4
	tk.BorderRadiusSM = 6
	tk.BorderRadius = 8
	tk.BorderRadiusLG = 12
	tk.ControlHeightXS = 20
	tk.ControlHeightSM = 28
	tk.ControlHeight = 36
	tk.ControlHeightLG = 44
	tk.FontSize = 14
	tk.FontSizeSM = 12
	tk.FontSizeLG = 16
	tk.FontWeightStrong = 600
}

type statusSeed struct{ error, success, warning string }

type statusPalette struct {
	base, active, hover mui.Color
}

// applyStatuses 为 error / success / warning / info 四组状态角色填入协调的
// 主色、悬停/按下三态、文字色、柔和底、边框与透明填充。
func applyStatuses(tk *lobetheme.Tokens, dark bool, seed statusSeed) {
	bg := tk.BgContainer
	base := func(s string) mui.Color { return mui.Hex(s) }
	// 暗色下 active 略向亮处走,浅色下向深处走:两种模式都保持对比度。
	shade := func(c mui.Color, active bool) mui.Color {
		if dark {
			if active {
				return lobetheme.Mix(c, uiRGB(255, 255, 255), 0.16)
			}
			return lobetheme.Mix(c, uiRGB(255, 255, 255), 0.08)
		}
		if active {
			return lobetheme.Mix(c, uiRGB(0, 0, 0), 0.18)
		}
		return lobetheme.Mix(c, uiRGB(255, 255, 255), 0.10)
	}
	alphaBase := func(c mui.Color, a float32) mui.Color { return c.Alpha(a) }

	// Error / Danger
	e := statusPalette{base(seed.error), shade(base(seed.error), true), shade(base(seed.error), false)}
	tk.Error, tk.ErrorActive, tk.ErrorHover = e.base, e.active, e.hover
	tk.ErrorText, tk.ErrorTextActive, tk.ErrorTextHover = e.base, e.active, e.hover
	tk.ErrorAffix = e.base
	tk.ErrorBg = lobetheme.Mix(bg, e.base, 0.085)
	tk.ErrorBgHover = lobetheme.Mix(bg, e.base, 0.15)
	tk.ErrorBgActive = lobetheme.Mix(bg, e.base, 0.22)
	tk.ErrorBgFilledHover = lobetheme.Mix(bg, e.base, 0.18)
	tk.ErrorBorder = lobetheme.Mix(bg, e.base, 0.28)
	tk.ErrorBorderHover = lobetheme.Mix(bg, e.base, 0.42)
	tk.ErrorOutline = lobetheme.Mix(bg, e.base, 0.14)
	tk.ErrorFill = alphaBase(e.base, 0.34)
	tk.ErrorFillSecondary = alphaBase(e.base, 0.22)
	tk.ErrorFillTertiary = alphaBase(e.base, 0.14)
	tk.ErrorFillQuaternary = alphaBase(e.base, 0.07)

	// Success
	s := statusPalette{base(seed.success), shade(base(seed.success), true), shade(base(seed.success), false)}
	tk.Success, tk.SuccessActive, tk.SuccessHover = s.base, s.active, s.hover
	tk.SuccessText, tk.SuccessTextActive, tk.SuccessTextHover = s.base, s.active, s.hover
	tk.SuccessBg = lobetheme.Mix(bg, s.base, 0.085)
	tk.SuccessBgHover = lobetheme.Mix(bg, s.base, 0.15)
	tk.SuccessBorder = lobetheme.Mix(bg, s.base, 0.28)
	tk.SuccessBorderHover = lobetheme.Mix(bg, s.base, 0.42)
	tk.SuccessFill = alphaBase(s.base, 0.32)
	tk.SuccessFillSecondary = alphaBase(s.base, 0.20)
	tk.SuccessFillTertiary = alphaBase(s.base, 0.13)
	tk.SuccessFillQuaternary = alphaBase(s.base, 0.065)

	// Warning
	w := statusPalette{base(seed.warning), shade(base(seed.warning), true), shade(base(seed.warning), false)}
	tk.Warning, tk.WarningActive, tk.WarningHover = w.base, w.active, w.hover
	tk.WarningText, tk.WarningTextActive, tk.WarningTextHover = w.base, w.active, w.hover
	tk.WarningAffix = w.base
	tk.WarningBg = lobetheme.Mix(bg, w.base, 0.085)
	tk.WarningBgHover = lobetheme.Mix(bg, w.base, 0.15)
	tk.WarningBorder = lobetheme.Mix(bg, w.base, 0.28)
	tk.WarningBorderHover = lobetheme.Mix(bg, w.base, 0.42)
	tk.WarningOutline = lobetheme.Mix(bg, w.base, 0.14)
	tk.WarningFill = alphaBase(w.base, 0.34)
	tk.WarningFillSecondary = alphaBase(w.base, 0.22)
	tk.WarningFillTertiary = alphaBase(w.base, 0.14)
	tk.WarningFillQuaternary = alphaBase(w.base, 0.07)

}

func uiRGB(r, g, b uint8) mui.Color { return mui.RGB(r, g, b) }

// ControlBorder 是输入框、描边按钮等可交互控件专用的边界色。它与装饰性
// 分隔线/卡片边（tk.Border，保持 Onevra 的轻柔原值）分开：控件边界在暖白、
// 侧栏底、主色淡底与暗色表面上都达到或超过非文本对比 3:1，低视力用户也能
// 稳定识别「这里可以输入/点击」。
func ControlBorder(tk *lobetheme.Tokens) mui.Color {
	if info, ok := skinInfoForTokens(tk); ok {
		return info.border
	}
	if tk != nil && tk.Dark {
		return mui.Hex("#A8A196")
	}
	return mui.Hex("#7E7B71")
}

// ControlBorderHover 是控件悬停时的加深边界；聚焦仍由主色描边表达。
func ControlBorderHover(tk *lobetheme.Tokens) mui.Color {
	if info, ok := skinInfoForTokens(tk); ok {
		return info.hover
	}
	if tk != nil && tk.Dark {
		return mui.Hex("#C4BDB1")
	}
	return mui.Hex("#6F6C64")
}

// DisabledActionSurface 是禁用圆形主按钮（例如空输入时的发送键）的暖中性
// 轨道：比页面底深约 10%，配合 tk.TextTertiary 图标仍清晰可辨，但明确没有
// 主色那么醒目。不直接把主色整体降透明度，避免浅色下白色箭头几乎消失。
func DisabledActionSurface(tk *lobetheme.Tokens) mui.Color {
	if tk == nil {
		return mui.Hex("#ECEAE4")
	}
	return lobetheme.Mix(tk.BgContainer, tk.Text, 0.10)
}

func configForSpec(spec accentSpec) *lobetheme.Config {
	light, dark := baseTokens()
	applyAccent(&light, spec.light)
	applyAccent(&dark, spec.dark)
	return lobetheme.NewConfig(light, dark)
}

// applyAccent 把主色四态写进一套令牌,同时派生柔和的选中底/悬停底。
// PrimaryBg/PrimaryBgHover 取主色与容器底的低比例混合,让开关、选中项、头像
// 在浅色/暗色下都保留一点主色调,而不是永远中性灰。
func applyAccent(tk *lobetheme.Tokens, c [4]string) {
	tk.Primary = mui.Hex(c[0])
	tk.PrimaryHover = mui.Hex(c[1])
	tk.PrimaryActive = mui.Hex(c[2])
	tk.PrimaryForeground = mui.Hex(c[3])
	tk.PrimaryText = tk.Primary
	tk.PrimaryTextHover = tk.PrimaryHover
	tk.PrimaryTextActive = tk.PrimaryActive
	tk.Link = tk.Primary
	tk.LinkHover = tk.PrimaryHover
	tk.LinkActive = tk.PrimaryActive
	tk.Highlight = tk.Primary
	if tk.Dark {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.16)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.24)
		tk.PrimaryBorder = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.55)
		tk.PrimaryBorderHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.72)
	} else {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.10)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.16)
		tk.PrimaryBorder = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.42)
		tk.PrimaryBorderHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.62)
	}
	tk.PrimaryFill = tk.Primary.Alpha(0.36)
	tk.PrimaryFillSecondary = tk.Primary.Alpha(0.24)
	tk.PrimaryFillTertiary = tk.Primary.Alpha(0.18)
	tk.PrimaryFillQuaternary = tk.Primary.Alpha(0.11)

	// Info 不另引入第二种品牌色:Onevra 的提示/进行中等信息态沿用强调色,
	// 与 success / warning / danger 三种语义色区分。插件拿到的 info/infoBg
	// 也会随主色调一起变化,而不是固定在某个蓝色上。
	tk.Info, tk.InfoActive, tk.InfoHover = tk.Primary, tk.PrimaryActive, tk.PrimaryHover
	tk.InfoText, tk.InfoTextActive, tk.InfoTextHover = tk.Primary, tk.PrimaryActive, tk.PrimaryHover
	tk.InfoBg = tk.PrimaryBg
	tk.InfoBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, mixAlpha(tk.Dark, 0.22))
	tk.InfoBorder = tk.PrimaryBorder
	tk.InfoBorderHover = tk.PrimaryBorderHover
	tk.InfoFill = tk.PrimaryFill
	tk.InfoFillSecondary = tk.PrimaryFillSecondary
	tk.InfoFillTertiary = tk.PrimaryFillTertiary
	tk.InfoFillQuaternary = tk.PrimaryFillQuaternary
}

func mixAlpha(dark bool, light float32) float32 {
	if dark {
		return light + 0.07
	}
	return light
}

// AccentSurface 是头像/图标底板用的主色淡底:与机器人头像的 14% 同色底同一手法。
func AccentSurface(tk *lobetheme.Tokens) mui.Color { return tk.Primary.Alpha(0.14) }

// 消息三档色阶(设计稿):用户气泡最深、汇报卡白底抬升、状态行中性暖灰,
// 三者不再共用同一档 PrimaryFillQuaternary。全部由现有令牌派生,换主色/
// 皮肤时跟随,不写死赤陶色值;深浅同口径。
//
// UserBubbleSurface 是用户气泡底与描边:主色与对话卡混合,浅色约
// #F4DCC8/#E3B894(赤陶),深色约 #5A3626 一档。
func UserBubbleSurface(tk *lobetheme.Tokens) (bg, border mui.Color) {
	if tk.Dark {
		return lobetheme.Mix(tk.BgContainer, tk.Primary, 0.30),
			lobetheme.Mix(tk.BgContainer, tk.Primary, 0.48)
	}
	return lobetheme.Mix(tk.BgContainer, tk.Primary, 0.17),
		lobetheme.Mix(tk.BgContainer, tk.Primary, 0.38)
}

// ReportSurface 是汇报卡底:抬升面(浅色近白、深色约 #38332B),
// 配左侧主色竖条与描边,与对话卡拉开一档。
func ReportSurface(tk *lobetheme.Tokens) mui.Color { return tk.BgElevated }

// StatusSurface 是机器人模式状态行底:中性暖灰(浅色约 #F2EEE3、
// 深色约 #24211D),不带主色,与气泡/汇报一眼区分。
func StatusSurface(tk *lobetheme.Tokens) mui.Color {
	if tk.Dark {
		return lobetheme.Mix(tk.BgLayout, tk.BgContainer, 0.45)
	}
	return lobetheme.Mix(tk.BgLayout, tk.BgContainer, 0.80)
}

// 间距基线:2px 步进为主,常用 8/12/16;沿用 Onevra 的 4 DIP 基准节奏。
const (
	SpaceXS  float32 = 2
	SpaceSM  float32 = 4
	SpaceMD  float32 = 6
	SpaceLG  float32 = 8
	Space10  float32 = 10
	SpaceXL  float32 = 12
	Space2XL float32 = 16
	Space20  float32 = 20
	Space3XL float32 = 24
	Space4XL float32 = 32
)

// 字号基线:Onevra 的标准正文字号 14,辅助文字 12/13,标题 16/18/22。
const (
	FontCaption float32 = 12
	FontLabel   float32 = 13
	FontBody    float32 = 14
	FontTitle   float32 = 16
	FontHeading float32 = 18
	// FontPageTitle 是设置等弹窗右栏的页面标题;比区块标题大一号,与正文拉开层级。
	FontPageTitle float32 = 22
)

// 圆角基线:Onevra 以 8 为控件基准,12 用于徽章/卡片,模态与气泡为 16。
const (
	RadiusSmall   float32 = 6
	RadiusControl float32 = 8
	RadiusCard    float32 = 12
	RadiusDialog  float32 = 16
)
