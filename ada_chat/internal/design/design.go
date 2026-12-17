// Package design 是桌面宿主的单一设计令牌入口。
//
// 它做三件事:
//   - 在 lobe-mygo 的 Lobe UI 令牌上做「可访问性覆盖」:绿/黄/红/蓝只在浅色下
//     过亮,直接把语义色和文字色抬到 WCAG AA 需要的对比度;暗色只补占位符与灰色标签;
//   - 按用户选择的主色调生成一组明/暗主题。每个预设都在浅色用深色填充、暗色用浅色
//     填充,并校验按钮文字对比度;主色同时驱动按钮、选中标记、头像底色与插件 accent;
//   - 把这些令牌交给 ada_t/lobe 的扁平映射(FlatTokens),UI 与 UI 插件读同一张表,
//     不再维护第二份 tokensOf;
//   - 给出间距/字号/圆角的命名常量,新代码不再写 8/10/14 这类裸数字。
package design

import (
	mui "github.com/egoist/mygo/ui"
	adat "github.com/issueye/ada_t/lobe"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"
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

// accentSpecs 是全部预设。默认第一项是墨黑:保留 Lobe UI 原本的无彩色主按钮。
// 其余预设按可读性挑选:浅色填充都 ≥5:1(白字),暗色浅填充配深字 ≥5:1。
var accentSpecs = []accentSpec{
	{
		AccentPreset{"ink", "墨黑"},
		[4]string{"#222222", "#333333", "#111111", "#F8F8F8"},
		[4]string{"#EEEEEE", "#FFFFFF", "#CCCCCC", "#000000"},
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

// DefaultAccent 是没有保存偏好时的主色调(墨黑)。
const DefaultAccent = "ink"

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

// Presets 返回可选主色调(按展示顺序)。
func Presets() []AccentPreset {
	out := make([]AccentPreset, len(accentSpecs))
	for i, s := range accentSpecs {
		out[i] = s.AccentPreset
	}
	return out
}

// NormalizeAccent 把空串/未知值归一成默认主色调;保存与渲染都用它。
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

// AccentHex 返回该预设在当前明暗下的主色十六进制值（用于设置页主题色的
// 色值读数）。值随明暗模式取对应的可读变体，与 Swatch 返回的填充色一致。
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
	return mui.Hex("#222222"), mui.Hex("#FFFFFF")
}

// ThemeFor 返回指定主色调的主题;空串/未知值回落到墨黑。
func ThemeFor(accent string) *adat.Theme { return themes[NormalizeAccent(accent)] }

// ConfigFor 返回指定主色调的 lobe-mygo 配置,供 c.SetTheme / TokensOf 使用。
func ConfigFor(accent string) *lobetheme.Config { return ThemeFor(accent).Config() }

// Theme 返回默认(墨黑)主题。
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
	return FlatTokensFor(AccentOf(tk), dark)
}

// baseTokens 是各主色调共用的可访问性覆盖后的明/暗基础令牌。
//
// 原则:语义色同时用于「文字/标签」「状态点」「边框」三处。Lobe 原值只在暗色下
// 合格,浅色下 Warning 1.79:1、Success 3.44:1、Info 4.47:1,TagError 3.03:1。
// 这里选的是能同时服务文字的深色;底色仍由 *Bg / *Fill 令牌保持柔和。
func baseTokens() (light, dark lobetheme.Tokens) {
	light, dark = *lobetheme.Light(), *lobetheme.Dark()

	// 浅色文字:三级字原本 3.25:1,是所有小字/时间戳的主色。
	light.TextTertiary = mui.Hex("#6E6E6E")    // 4.80:1 on #F8F8F8
	light.TextPlaceholder = mui.Hex("#6F6F6F") // 4.73:1 on #F8F8F8 / 5.0:1 on #FFFFFF

	// 浅色语义色:同一 token 还要当标签文字,不能继续用 1.7–4.4:1 的亮色。
	light.Error = mui.Hex("#B93B12") // 5.35:1 on #F8F8F8 / 标签底 5.13
	light.ErrorText = mui.Hex("#B93B12")
	light.ErrorActive = mui.Hex("#9F2F0C")
	light.ErrorHover = mui.Hex("#CE461E")
	light.Success = mui.Hex("#067647") // 5.4:1 on page / 标签底 5.14
	light.SuccessText = mui.Hex("#067647")
	light.Warning = mui.Hex("#B54708") // 5.1:1 on page / 标签底 4.92
	light.WarningText = mui.Hex("#B54708")
	light.Info = mui.Hex("#175CD3") // 5.6:1 / 标签底 5.41
	light.InfoText = mui.Hex("#175CD3")

	// 浅色命名色:TagBlue/TagGold 也是 12px 文字,把 active 色压到 5:1 以上。
	light.BlueActive = mui.Hex("#0B69C7")
	light.GoldActive = mui.Hex("#8F5B00")

	// 暗色:正文/次级/三级本来已过,只补占位符、灰色标签和错误文字。
	dark.TextPlaceholder = mui.Hex("#8F8F8F") // 5.4–6.0:1
	dark.GrayActive = mui.Hex("#B4B4B4")      // TagGray 文字 8.0:1 以上
	dark.Error = mui.Hex("#FF8A73")           // 6.9:1 on error tag bg
	dark.ErrorText = mui.Hex("#FF8A73")
	dark.ErrorActive = mui.Hex("#FFB3A0")
	dark.ErrorHover = mui.Hex("#FFB3A0")
	return light, dark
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
	if tk.Dark {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.16)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.24)
	} else {
		tk.PrimaryBg = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.08)
		tk.PrimaryBgHover = lobetheme.Mix(tk.BgContainer, tk.Primary, 0.14)
	}
}

// AccentSurface 是头像/图标底板用的主色淡底:与机器人头像的 14% 同色底同一手法。
func AccentSurface(tk *lobetheme.Tokens) mui.Color { return tk.Primary.Alpha(0.14) }

// 间距基线:2px 步进为主,常用 8/12/16;新代码从这里取,不写裸数字。
const (
	Space0   float32 = 0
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

// 字号基线:Lobe 的 12/14/16/20 + 面板标题常用的 13/18。
const (
	FontCaption float32 = 12
	FontLabel   float32 = 13
	FontBody    float32 = 14
	FontTitle   float32 = 16
	FontHeading float32 = 18
	// FontPageTitle 是设置等弹窗右栏的页面标题；比区块标题大一号，与正文拉开层级。
	FontPageTitle float32 = 22
)

// 圆角基线:小控件 6、输入/按钮 8、卡片 12。
const (
	RadiusSmall   float32 = 6
	RadiusControl float32 = 8
	RadiusCard    float32 = 12
)
