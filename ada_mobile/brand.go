package main

import (
	"github.com/Cyenoch/mygoui/uiarc"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 内容令牌与头部色带跟随桌面灰阶(UED 批5,拍板默认跟随):
// 中性灰阶五档+单一靛蓝强调(#5E6AD2/深色 #828FFF),hover/
// 选中中性灰,四级文字压到 4.5:1,与桌面 design.baseTokens
// 同值。旧暖纸头部(暖砂/深墨褐+图标米白/墨色)已改中性,
// 如需回退暖纸只还原下方 brandHeader* 六个色值即可。
const (
	brandIvory = "#F7F2E8" // 图标背景主色(仅图标资产,头部不再取色)
	brandInk   = "#1C1816" // 图标熊猫主墨色(仅图标资产,头部不再取色)
)

// 头部色带:浅色侧栏灰 #F5F5F6/深色抬升面 #202226,文字与
// 副标题走桌面文字档,hover/pressed 走中性灰阶,边框发丝线。
var (
	brandHeaderBg       = s.LightDark(s.Hex("#F5F5F6"), s.Hex("#202226"))
	brandHeaderFg       = s.LightDark(s.Hex("#1B1B1E"), s.Hex("#D7D9DE"))
	brandHeaderSubtitle = s.LightDark(s.Hex("#62626A"), s.Hex("#A7ABB3"))
	brandHeaderHover    = s.LightDark(s.Hex("#ECECEE"), s.Hex("#22242A"))
	brandHeaderPressed  = s.LightDark(s.Hex("#E2E2E6"), s.Hex("#26282E"))
	brandHeaderBorder   = s.LightDark(s.Hex("#E4E4E7"), s.Hex("#28292E"))
)

// brandTokens 从 UIArc 的中性骨架派生完整 Token,色值对齐桌面
// 灰阶令牌(ada_chat/internal/design):浅色侧栏灰 #F5F5F6/主区白/
// 面板 #F0F0F2、深色 #16171A/#202226/#26282E,边框发丝线,文字
// 四级 #64646C(浅,UED 批4 与桌面同压一档)/#9BA0A8(深)对各底面 ≥4.5:1;强调只用靛蓝
// 小信号(开关/选中点/链接),语义色与桌面 statusSeed 同值。
// 圆角仍 UIArc 档位(移动端触控形态,未随桌面 6 收紧),浮卡阴影已去(零阴影口径),44px 命中区不变。
func brandTokens(dark bool) uiarc.Tokens {
	t := uiarc.Palette(dark, uiarc.Neutral)
	if dark {
		t.Background = s.Hex("#16171A")
		t.Surface = s.Hex("#202226")
		t.SurfaceRaised = s.Hex("#26282E")
		t.SurfaceMuted = s.Hex("#1A1B1F")
		t.SurfaceHover = s.Hex("#22242A")
		t.BorderSubtle = s.Hex("#1F2024")
		t.Border = s.Hex("#28292E")
		t.BorderStrong = s.Hex("#8A8A92")
		t.Foreground = s.Hex("#D7D9DE")
		t.TextSecondary = s.Hex("#A7ABB3")
		t.TextMuted = s.Hex("#9BA0A8")
		t.Accent = s.Hex("#828FFF")
		t.AccentStrong = s.Hex("#9AA5FF")
		t.AccentSubtle = s.Hex("#828FFF").Alpha(.16)
		t.AccentForeground = s.Hex("#10121F")
		t.AccentBorder = s.Hex("#828FFF").Alpha(.45)
		t.Focus = s.Hex("#828FFF").Alpha(.64)
		t.Success = s.Hex("#6FCF97")
		t.Warning = s.Hex("#E0B15C")
		t.Danger = s.Hex("#E58F95")
		t.Info = s.Hex("#9AA5FF")
		t.Control.On = s.Hex("#828FFF")
		t.Control.Fill = s.Hex("#828FFF")
		t.Control.OnSubtle = s.Hex("#828FFF").Alpha(.16)
		t.Control.Glyph = s.Hex("#10121F")
		t.Control.ThumbOn = s.Hex("#10121F")
		return t
	}
	t.Background = s.Hex("#F5F5F6")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceRaised = s.Hex("#FFFFFF")
	t.SurfaceMuted = s.Hex("#F0F0F2")
	t.SurfaceHover = s.Hex("#ECECEE")
	t.BorderSubtle = s.Hex("#E9E9ED")
	t.Border = s.Hex("#E4E4E7")
	t.BorderStrong = s.Hex("#8A8A92")
	t.Foreground = s.Hex("#1B1B1E")
	t.TextSecondary = s.Hex("#62626A")
	t.TextMuted = s.Hex("#64646C")
	t.Accent = s.Hex("#5E6AD2")
	t.AccentStrong = s.Hex("#4F5AC0")
	t.AccentSubtle = s.Hex("#5E6AD2").Alpha(.10)
	t.AccentForeground = s.Hex("#FFFFFF")
	t.AccentBorder = s.Hex("#5E6AD2").Alpha(.35)
	t.Focus = s.Hex("#5E6AD2").Alpha(.55)
	t.Success = s.Hex("#1F7A4D")
	t.Warning = s.Hex("#9A6206")
	t.Danger = s.Hex("#C62F3B")
	t.Info = s.Hex("#4653B8")
	t.Control.On = s.Hex("#5E6AD2")
	t.Control.Fill = s.Hex("#5E6AD2")
	t.Control.OnSubtle = s.Hex("#5E6AD2").Alpha(.10)
	t.Control.Glyph = s.Hex("#FFFFFF")
	t.Control.ThumbOn = s.Hex("#FFFFFF")
	return t
}

// brandTheme 把手势/控件库共用的 ui.Theme 也换成灰阶+靛蓝调色板；UIArc 控件随后
// 通过 TokensOf 还原出的 Accent/Surface/Text 等与上方 Token 一致。
func brandTheme(dark bool) *ui.Theme {
	t := brandTokens(dark)
	theme := t.Theme()
	theme.Spacing = 4
	// 菜单/下拉高亮走中性悬停面(beta.17 新增字段,留空回退强调色满填)。
	theme.MenuHighlight = theme.SurfaceHover
	theme.MenuHighlightText = theme.Text
	// 强调单一靛蓝(与桌面 accentSpecs 靛蓝档同值);选中走中性灰
	// (FillSecondary),不再强调色淡底整行。
	if dark {
		theme.Accent = s.Hex("#828FFF")
		theme.AccentHover = s.Hex("#9AA5FF")
		theme.AccentPressed = s.Hex("#6E7CF2")
		theme.AccentText = s.Hex("#10121F")
		theme.InactiveAccent = s.Hex("#55585F")
		theme.Selection = s.Hex("#2A2C33")
		theme.Focus = s.Hex("#828FFF").Alpha(.64)
		return theme
	}
	theme.Accent = s.Hex("#5E6AD2")
	theme.AccentHover = s.Hex("#4F5AC0")
	theme.AccentPressed = s.Hex("#434FA8")
	theme.AccentText = s.Hex("#FFFFFF")
	theme.InactiveAccent = s.Hex("#B8B8BE")
	theme.Selection = s.Hex("#E2E2E6")
	theme.Focus = s.Hex("#5E6AD2").Alpha(.55)
	return theme
}

type brandThemeKey struct {
	mode         int
	highContrast bool
	textScale    float32
	spacing      float32
}

// brandProvider 是移动端的主题根：外观三态（跟随系统/浅色/深色）使用
// 桌面灰阶对齐的 Token（窗口底色即 Background 令牌）。跟随系统走 Context.SetThemes(浅, 深)，系统外观
// 变化时 mygo 自动切换；浅/深走 SetTheme 强制。appearance.Dark 同步为
// 当前实际深色，供系统栏图标明暗与旧字段落盘使用。
func (a *app) brandProvider(content func()) ui.Element {
	window := ui.Current()
	ui.Watch(a.appearance.ReduceMotion.Get, func(reduce, _ bool) {
		mode := ui.MotionSystem
		if reduce {
			mode = ui.MotionReduced
		}
		window.SetMotion(mode)
	})
	ui.Watch(func() brandThemeKey {
		preferences := window.Preferences()
		spacing := float32(4)
		if a.appearance.Spacing != nil {
			spacing = a.appearance.Spacing.Get()
		}
		return brandThemeKey{
			mode: a.themeMode.Get(), highContrast: preferences.HighContrast,
			textScale: preferences.TextScale, spacing: spacing,
		}
	}, func(key, _ brandThemeKey) {
		prefs := ui.Preferences{HighContrast: key.highContrast, TextScale: key.textScale}
		makeTheme := func(dark bool) *ui.Theme {
			theme := brandTheme(dark)
			theme.Spacing = key.spacing
			return theme.WithPreferences(prefs)
		}
		switch key.mode {
		case themeLight:
			window.SetTheme(makeTheme(false))
		case themeDark:
			window.SetTheme(makeTheme(true))
		default:
			window.SetThemes(makeTheme(false), makeTheme(true))
		}
	})
	// 实际深色变化（含跟随系统时系统切换）同步 appearance.Dark 与系统栏。
	ui.Watch(func() bool {
		t := window.Theme()
		return t != nil && t.Dark
	}, func(dark, _ bool) {
		if a.appearance.Dark.Peek() != dark {
			a.appearance.Dark.Set(dark)
		}
		if mygo.App.IsReady() {
			if dark {
				mygo.SystemBars.SetStyle(mygo.BarStyleLight)
			} else {
				mygo.SystemBars.SetStyle(mygo.BarStyleDark)
			}
		}
	})
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(content)
}
