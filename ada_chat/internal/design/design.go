// Package design 是桌面宿主的单一设计令牌入口。
//
// 去 AI 味基线(设计稿 design-plain-*):
//   - 中性灰阶五档(side/main/border/text/sec/ter),不再整屏暖砂/赤陶;
//   - 单一强调色(默认靛蓝 #5E6AD2 / 暗色 #828FFF)只绑模式标识、未读、
//     运行点与结论脊线等小信号;hover/选中走中性灰(FillTertiary/
//     FillSecondary),主操作按钮用中性实心(BgSolid),不靠色块分层;
//   - 去卡片化:分隔线与留白分层,圆角上限 6px,零阴影(覆盖抽屉靠
//     遮罩与发丝线分层;pet 插件的圆润外观单列豁免,见插件守卫批);
//   - 保留主色调个性化预设(含旧赤陶,已保存偏好不迁移);皮肤包保留作者
//     palette/accent/圆角,只有默认原生外观走这套灰阶。
package design

import (
	"fmt"
	"github.com/egoist/mygo/style"

	lobetheme "ada_chat/internal/theme"
	adat "github.com/issueye/ada_t/lobe"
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

// accentSpecs 是全部预设。第一项靛蓝是去 AI 味设计稿的单一强调色,是默认主色。
// 其余预设(含旧默认赤陶)保留为个性化选项:已保存的偏好不迁移,底面统一灰阶。
var accentSpecs = []accentSpec{
	{
		AccentPreset{"indigo", "靛蓝"},
		[4]string{"#5E6AD2", "#4F5AC0", "#434FA8", "#FFFFFF"},
		[4]string{"#828FFF", "#9AA5FF", "#6E7CF2", "#10121F"},
	},
	{
		AccentPreset{"terracotta", "赤陶"},
		[4]string{"#BD481B", "#A63F18", "#8E3614", "#FFFFFF"},
		[4]string{"#ED986E", "#EFA47F", "#D18661", "#291B14"},
	},
	{
		AccentPreset{"blue", "蓝色"},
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

// DefaultAccent 是没有保存偏好时的主色调:设计稿的靛蓝强调色。
const DefaultAccent = "indigo"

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
// 旧版本保存的 "ink" 也归一到靛蓝,升级后自然切换到灰阶外观。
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
func Swatch(key string, dark bool) (bg, fg style.Color) {
	key = NormalizeAccent(key)
	for _, s := range accentSpecs {
		if s.Key != key {
			continue
		}
		colors := s.light
		if dark {
			colors = s.dark
		}
		return style.Hex(colors[0]), style.Hex(colors[3])
	}
	return style.Hex("#5E6AD2"), style.Hex("#FFFFFF")
}

// ThemeFor 返回指定主色调的主题;空串/未知值回落到靛蓝。
func ThemeFor(accent string) *adat.Theme { return themes[NormalizeAccent(accent)] }

// ConfigFor 返回指定主色调的 lobe-mygo 配置,供 c.SetTheme / TokensOf 使用。
func ConfigFor(accent string) *lobetheme.Config { return ThemeFor(accent).Config() }

// Theme 返回默认(靛蓝)主题。
func Theme() *adat.Theme { return ThemeFor(DefaultAccent) }

// Config 返回默认配置。
func Config() *lobetheme.Config { return ConfigFor(DefaultAccent) }

// FlatTokens 返回默认主色调下 UI 插件读的扁平令牌表。
func FlatTokens(dark bool) map[string]any { return FlatTokensFor(DefaultAccent, dark) }

// FlatTokensFor 返回指定主色调下 UI 插件读的扁平令牌表。
func FlatTokensFor(accent string, dark bool) map[string]any {
	tk := ConfigFor(accent).Tokens(dark)
	return withControlBorder(ThemeFor(accent).FlatTokens(dark), tk)
}

// hexOf 把颜色转为扁平令牌表的 #rrggbb 形式(忽略 alpha)。
func hexOf(c style.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// withControlBorder 把控件边界色按当前令牌(含皮肤)覆盖进扁平表:
// ada_t/lobe 只给原生默认值,皮肤包的边界色只有宿主知道。
func withControlBorder(flat map[string]any, tk *lobetheme.Tokens) map[string]any {
	flat["controlBorder"] = hexOf(ControlBorder(tk))
	flat["controlBorderHover"] = hexOf(ControlBorderHover(tk))
	return flat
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
		if style.Hex(colors[0]) == tk.Primary {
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
			return withControlBorder(v.(*adat.Theme).FlatTokens(dark), tk)
		}
	}
	return FlatTokensFor(AccentOf(tk), dark)
}

// baseTokens 是去 AI 味的中性灰阶令牌表:side/main/border/text/sec/ter
// 五档为锚,其余角色(填充/悬停/选中/语义底)在灰阶上派生,不引入暖色面。
// 皮肤包在 buildSkinConfig 里用作者 palette 覆盖这些角色,口径见 skins.go。
func baseTokens() (light, dark lobetheme.Tokens) {
	light, dark = *lobetheme.Light(), *lobetheme.Dark()
	applyLightStructure(&light)
	applyDarkStructure(&dark)

	applyStatuses(&light, false,
		statusSeed{error: "#C62F3B", success: "#1F7A4D", warning: "#9A6206"})
	applyStatuses(&dark, true,
		statusSeed{error: "#E58F95", success: "#6FCF97", warning: "#E0B15C"})

	light.BlueActive = style.Hex("#0B69C7")
	light.GoldActive = style.Hex("#8F5B00")
	light.GrayActive = style.Hex("#62626A")
	dark.GrayActive = style.Hex("#C9C9D1")
	dark.BlueActive = style.Hex("#78B7F5")
	dark.GoldActive = style.Hex("#F2BE68")
	return light, dark
}

// applyLightStructure 设置浅色灰阶:侧栏 #F5F5F6、主区纯白、边框 #E4E4E7、
// 正文 #1B1B1E、次级 #62626A、四级 #64646C(UED 批4 再压一档:
// 旧 #6E6E76 落在面板/hover/选中底只有 4.44/4.28/3.91:1,
// 压深后对全部灰阶底面(含选中/用户气泡 #E2E2E6)≥4.5:1)。
func applyLightStructure(tk *lobetheme.Tokens) {
	side, main := style.Hex("#F5F5F6"), style.Hex("#FFFFFF")
	tk.BgLayout = side
	tk.BgContainer = main
	tk.BgBase = main
	tk.BgContainerSecondary = style.Hex("#F0F0F2")
	tk.BgElevated = main
	tk.BgSpotlight = style.Hex("#E9E9ED")
	tk.BgSolid = style.Hex("#1B1B1E")
	tk.BgSolidHover = style.Hex("#2E2E33")
	tk.BgSolidActive = style.Hex("#000000")
	tk.BgContainerDisabled = style.Hex("#F0F0F2")
	tk.BgMask = style.RGBA(27, 27, 30, 0.36)

	tk.FillQuaternary = style.Hex("#F7F7F8")
	tk.FillTertiary = style.Hex("#ECECEE")  // hover 中性灰(设计稿 v2)
	tk.FillSecondary = style.Hex("#E2E2E6") // 选中中性灰(设计稿 v2)
	tk.Fill = style.Hex("#DEDEE3")
	tk.FillAlter = style.Hex("#FAFAFB")
	tk.FillContent = style.Hex("#E4E4E7")
	tk.FillContentHover = style.Hex("#DEDEE3")
	tk.BgBlur = style.RGBA(245, 245, 246, 0.88)

	tk.Border = style.Hex("#E4E4E7")
	tk.BorderSecondary = style.Hex("#E9E9ED")
	tk.BorderDisabled = style.Hex("#DEDEE3")
	tk.BorderBg = main
	tk.Split = style.RGBA(27, 27, 30, 0.08)
	tk.Shadow = style.Transparent

	tk.Text = style.Hex("#1B1B1E")
	tk.TextBase = style.Hex("#111113")
	tk.TextHeading = tk.TextBase
	tk.TextLabel = style.Hex("#3D3D44")
	tk.TextSecondary = style.Hex("#62626A")
	// 说明/三级文字落在侧栏底与选中淡底上仍保持 AA,比 sec 再压一档。
	tk.TextDescription = style.Hex("#5C5C64")
	tk.TextTertiary = style.Hex("#5C5C64")
	tk.TextPlaceholder = style.Hex("#62626A")
	tk.TextQuaternary = style.Hex("#64646C")
	tk.TextDisabled = style.Hex("#B8B8BE")
	tk.TextLightSolid = uiRGB(255, 255, 255)
	tk.Icon = style.Hex("#62626A")
	tk.IconHover = tk.Text
	tk.White = uiRGB(255, 255, 255)
	applyGeometry(tk)
}

// applyDarkStructure 设置暗色灰阶(深色设计稿 design-dark-*):
// 背景三档侧栏 #16171A / 主区 #111214 / 面板 #202226,抬升面
// (用户气泡/行内代码 chip/弹窗)#26282E;正文近白灰 #D7D9DE,
// 标题再亮一档,次要两档 #A7ABB3(说明/折叠摘要)与
// #9BA0A8(四级元信息,设计稿 v2;旧 #7D828C 对面板档
// 不足 4.5:1),强调 #828FFF(applyAccent 写入)。
// 正文不用次要色:汇报结论/段落行走 tk.Text,次要色只给
// 元信息与折叠摘要,层级靠明度差而不是整段压暗。
func applyDarkStructure(tk *lobetheme.Tokens) {
	side, main := style.Hex("#16171A"), style.Hex("#111214")
	tk.Dark = true
	tk.BgLayout = side
	tk.BgContainer = main
	tk.BgBase = style.Hex("#0D0E10")
	tk.BgContainerSecondary = style.Hex("#202226")
	tk.BgElevated = style.Hex("#26282E")
	tk.BgSpotlight = style.Hex("#282A30")
	tk.BgSolid = style.Hex("#F2F2F4")
	tk.BgSolidHover = uiRGB(255, 255, 255)
	tk.BgSolidActive = style.Hex("#DEDEE3")
	tk.BgContainerDisabled = style.Hex("#232428")
	tk.BgMask = style.RGBA(0, 0, 0, 0.5)

	tk.FillQuaternary = style.Hex("#1A1B1F")
	tk.FillTertiary = style.Hex("#22242A")  // hover 中性灰(设计稿 v2)
	tk.FillSecondary = style.Hex("#2A2C33") // 选中中性灰(设计稿 v2)
	tk.Fill = style.Hex("#2E3036")
	tk.FillAlter = style.Hex("#17181C")
	tk.FillContent = lobetheme.Mix(main, uiRGB(255, 255, 255), 0.12)
	tk.FillContentHover = style.Hex("#2E3036")
	tk.BgBlur = style.RGBA(22, 23, 26, 0.88)

	tk.Border = style.Hex("#28292E")
	tk.BorderSecondary = style.Hex("#1F2024")
	tk.BorderDisabled = style.Hex("#2E3036")
	tk.BorderBg = main
	tk.Split = style.RGBA(215, 217, 222, 0.08)
	tk.Shadow = style.Transparent

	tk.Text = style.Hex("#D7D9DE")
	tk.TextBase = style.Hex("#F2F3F5")
	tk.TextHeading = tk.TextBase
	tk.TextLabel = style.Hex("#C9CCD3")
	tk.TextSecondary = style.Hex("#A7ABB3")
	tk.TextDescription = style.Hex("#A7ABB3")
	tk.TextTertiary = style.Hex("#A7ABB3")
	tk.TextPlaceholder = style.Hex("#A7ABB3")
	tk.TextQuaternary = style.Hex("#9BA0A8")
	tk.TextDisabled = style.Hex("#55585F")
	tk.TextLightSolid = uiRGB(255, 255, 255)
	tk.Icon = style.Hex("#A7ABB3")
	tk.IconHover = tk.Text
	tk.White = uiRGB(255, 255, 255)
	applyGeometry(tk)
}

// applyGeometry 是去 AI 味几何基线:圆角上限 6px,控件高度收紧一档,
// 信息密度上来。
func applyGeometry(tk *lobetheme.Tokens) {
	tk.BorderRadiusXS = 4
	tk.BorderRadiusSM = 6
	tk.BorderRadius = 6
	tk.BorderRadiusLG = 6
	tk.ControlHeightXS = 20
	tk.ControlHeightSM = 26
	tk.ControlHeight = 32
	tk.ControlHeightLG = 40
	tk.FontSize = 14
	tk.FontSizeSM = 12
	tk.FontSizeLG = 16
	tk.FontWeightStrong = 600
}

type statusSeed struct{ error, success, warning string }

type statusPalette struct {
	base, active, hover style.Color
}

// applyStatuses 为 error / success / warning / info 四组状态角色填入协调的
// 主色、悬停/按下三态、文字色、柔和底、边框与透明填充。
func applyStatuses(tk *lobetheme.Tokens, dark bool, seed statusSeed) {
	bg := tk.BgContainer
	base := func(s string) style.Color { return style.Hex(s) }
	// 暗色下 active 略向亮处走,浅色下向深处走:两种模式都保持对比度。
	shade := func(c style.Color, active bool) style.Color {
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
	alphaBase := func(c style.Color, a float32) style.Color { return c.Alpha(a) }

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

func uiRGB(r, g, b uint8) style.Color { return style.RGB(r, g, b) }

// ControlBorder 是输入框、描边按钮等可交互控件专用的边界色。它与装饰性
// 分隔线（tk.Border 发丝线）分开：控件边界在主区、侧栏底、选中淡底与
// 暗色表面上都达到或超过非文本对比 3:1。
func ControlBorder(tk *lobetheme.Tokens) style.Color {
	if info, ok := skinInfoForTokens(tk); ok {
		return info.border
	}
	if tk != nil && tk.Dark {
		return style.Hex("#8A8A92")
	}
	return style.Hex("#8A8A92")
}

// ControlBorderHover 是控件悬停时的加深边界；聚焦仍由主色描边表达。
func ControlBorderHover(tk *lobetheme.Tokens) style.Color {
	if info, ok := skinInfoForTokens(tk); ok {
		return info.hover
	}
	if tk != nil && tk.Dark {
		return style.Hex("#B0B0B8")
	}
	return style.Hex("#62626A")
}

// DisabledActionSurface 是禁用主按钮（例如空输入时的发送键）的中性灰
// 轨道：比页面底深约 10%，配合 tk.TextTertiary 图标仍清晰可辨，但明确没有
// 主色那么醒目。不直接把主色整体降透明度，避免浅色下白色箭头几乎消失。
func DisabledActionSurface(tk *lobetheme.Tokens) style.Color {
	if tk == nil {
		return style.Hex("#F0F0F2")
	}
	return lobetheme.Mix(tk.BgContainer, tk.Text, 0.10)
}

func configForSpec(spec accentSpec) *lobetheme.Config {
	light, dark := baseTokens()
	applyAccent(&light, spec.light)
	applyAccent(&dark, spec.dark)
	return lobetheme.NewConfig(light, dark)
}

// applyAccent 把强调色四态写进一套令牌。设计稿 v2 口径:强调色只绑
// 模式标识/未读/运行点/结论脊线与焦点/链接,选中与悬停底走中性灰
// (FillTertiary/FillSecondary);PrimaryBg/PrimaryFill* 只保留给开关、
// 计数徽标等小信号与插件令牌,不再整行染色(宿主守卫测试拦截)。
func applyAccent(tk *lobetheme.Tokens, c [4]string) {
	tk.Primary = style.Hex(c[0])
	tk.PrimaryHover = style.Hex(c[1])
	tk.PrimaryActive = style.Hex(c[2])
	tk.PrimaryForeground = style.Hex(c[3])
	tk.PrimaryText = tk.Primary
	tk.PrimaryTextHover = tk.PrimaryHover
	tk.PrimaryTextActive = tk.PrimaryActive
	tk.Link = tk.Primary
	tk.LinkHover = tk.PrimaryHover
	tk.LinkActive = tk.PrimaryActive
	tk.Highlight = tk.Primary
	if tk.Dark {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.10)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.16)
		tk.PrimaryBorder = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.55)
		tk.PrimaryBorderHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.72)
	} else {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.06)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.10)
		tk.PrimaryBorder = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.42)
		tk.PrimaryBorderHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.62)
	}
	tk.PrimaryFill = tk.Primary.Alpha(0.36)
	tk.PrimaryFillSecondary = tk.Primary.Alpha(0.24)
	tk.PrimaryFillTertiary = tk.Primary.Alpha(0.18)
	tk.PrimaryFillQuaternary = tk.Primary.Alpha(0.11)

	// Info 不另引入第二种品牌色:提示/进行中等信息态沿用强调色,
	// 与 success / warning / danger 三种语义色区分。插件拿到的 info/infoBg
	// 也会随强调色一起变化。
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
func AccentSurface(tk *lobetheme.Tokens) style.Color { return tk.Primary.Alpha(0.14) }

// 去 AI 味消息面:用户与机器人回复都是无描边灰底气泡,靠左右
// 位置与一档灰阶深浅区分。函数保留给皮肤包口径:皮肤下气泡仍
// 由皮肤令牌派生,颜色跟随皮肤。

// UserBubbleSurface 是用户气泡底(UED 批4 设计稿定档):浅色
// #E2E2E6(选中档)、深色 #2A2C33(选中档),对主区表面对比
// 1.29/1.35:1,轮廓可辨;第二个返回值保留兼容旧调用,恒为
// 透明(无描边)。皮肤下 FillSecondary 由皮肤派生,自动跟随。
func UserBubbleSurface(tk *lobetheme.Tokens) (bg, border style.Color) {
	return tk.FillSecondary, style.Transparent
}

// BotBubbleSurface 是机器人回复气泡底:灰底无边框,比用户气泡
// 浅一档(UED 批4:浅色 #EEEEF0 对 #E2E2E6、深色 #202226 对
// #2A2C33,两档表面对比 ≥1.11:1;旧浅色 #F7F7F8 对白底仅
// 1.07:1 几乎看不见)。皮肤下按主区→选中档混色派生同等步进。
func BotBubbleSurface(tk *lobetheme.Tokens) style.Color {
	if _, ok := skinInfoForTokens(tk); ok {
		return lobetheme.Mix(tk.BgContainer, tk.FillSecondary, 0.6)
	}
	if tk.Dark {
		return tk.BgContainerSecondary
	}
	return style.Hex("#EEEEF0")
}

// CodeChipSurface 是行内代码 chip 的底与字色。底走中性抬升面
// (深色 #26282E 一档),不取 PrimaryBg:PrimaryBg 是强调色淡底,
// 皮肤/浅色强调下会变成刺眼的彩色浅块,且与气泡/选中行抢层级。
// 字色取可读强调档(深色悬停档的浅靛蓝、浅色按下档),皮肤下
// PrimaryText* 已按可读性校准,chip 上仍保持 AA。
func CodeChipSurface(tk *lobetheme.Tokens) (bg, fg style.Color) {
	if tk.Dark {
		return tk.BgElevated, tk.PrimaryTextHover
	}
	return tk.FillTertiary, tk.PrimaryTextActive
}

// SelectedSurface 是选中行的一档中性灰底(浅色 #E2E2E6 / 深色
// #2A2C33,设计稿 v2),不再白底 pill + 主色竖条。
func SelectedSurface(tk *lobetheme.Tokens) style.Color { return tk.FillSecondary }

// HoverSurface 是悬停的一档中性灰底(浅色 #ECECEE / 深色 #22242A,
// 设计稿 v2),比选中浅一档。
func HoverSurface(tk *lobetheme.Tokens) style.Color { return tk.FillTertiary }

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

// 圆角基线:去 AI 味上限 6px;圆形件(状态点/徽标/色点)半径取
// 直径一半不算越界,pet 插件外观单列豁免。
const (
	RadiusSmall   float32 = 4
	RadiusControl float32 = 6
	RadiusCard    float32 = 6
	RadiusDialog  float32 = 6
)
