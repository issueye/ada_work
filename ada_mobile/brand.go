package main

import (
	"github.com/Cyenoch/mygoui/uiarc"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 品牌色直接取自应用图标（resources/icon.png）：宣纸米白 #F7F2E8 与熊猫墨色
// #1C1816。整体以米白承载内容、墨色作为主要操作色；不再使用 UIArc 默认紫罗兰。
// 深色模式保持同一组墨/纸关系反转：暖墨背景上使用米白强调与文字。
const (
	brandIvory     = "#F7F2E8" // 图标背景主色
	brandInk       = "#1C1816" // 图标熊猫主墨色
	brandInkButton = "#2A211B" // 按钮用略浅墨色，保留图标墨色相
)

// 头部使用品牌色带：浅色为图标米白的同色系暖砂，深色为深墨褐；文字与图标
// 均来自图标里的墨/纸两色，保证头部与系统状态栏视觉连续。
var (
	brandHeaderBg       = s.LightDark(s.Hex("#EFE4D2"), s.Hex("#2A211B"))
	brandHeaderFg       = s.LightDark(s.Hex("#1C1816"), s.Hex("#F7F2E8"))
	brandHeaderSubtitle = s.LightDark(s.Hex("#625142"), s.Hex("#D8C9B3"))
	brandHeaderHover    = s.LightDark(s.Hex("#E5D6BF"), s.Hex("#3A2C23"))
	brandHeaderPressed  = s.LightDark(s.Hex("#DBC9AE"), s.Hex("#211915"))
	brandHeaderBorder   = s.LightDark(s.Hex("#DDCFB8"), s.Hex("#3D3027"))
)

// brandTokens 从 UIArc 的中性骨架派生完整 Token；语义色保留绿/琥珀/红，
// 但都调成在暖纸背景上可读的深色调。
func brandTokens(dark bool) uiarc.Tokens {
	t := uiarc.Palette(dark, uiarc.Neutral)
	if dark {
		t.Background = s.Hex("#181411")
		t.Surface = s.Hex("#221C18")
		t.SurfaceRaised = s.Hex("#2B231E")
		t.SurfaceMuted = s.Hex("#302720")
		t.SurfaceHover = s.Hex("#352B24")
		t.BorderSubtle = s.Hex("#2E2520")
		t.Border = s.Hex("#453930")
		t.BorderStrong = s.Hex("#6B5849")
		t.Foreground = s.Hex(brandIvory)
		t.TextSecondary = s.Hex("#D9CDBB")
		t.TextMuted = s.Hex("#B5A591")
		t.Accent = s.Hex("#F2E6D0")
		t.AccentStrong = s.Hex("#FFF7E8")
		t.AccentSubtle = s.Hex("#3A2F26")
		t.AccentForeground = s.Hex("#231B16")
		t.AccentBorder = s.Hex("#78664F")
		t.Focus = s.Hex("#F2E6D0").Alpha(.62)
		t.Success = s.Hex("#6FD0A0")
		t.Warning = s.Hex("#F0B45E")
		t.Danger = s.Hex("#FF8A7A")
		t.Info = s.Hex("#E2D2B8")
		return t
	}
	t.Background = s.Hex(brandIvory)
	t.Surface = s.Hex("#FBF7EF")
	t.SurfaceRaised = s.Hex("#FFFCF5")
	t.SurfaceMuted = s.Hex("#EFE7D8")
	t.SurfaceHover = s.Hex("#EEE4D3")
	t.BorderSubtle = s.Hex("#EDE3D2")
	t.Border = s.Hex("#DED0B9")
	t.BorderStrong = s.Hex("#BCA98F")
	t.Foreground = s.Hex("#211A16")
	t.TextSecondary = s.Hex("#534336")
	t.TextMuted = s.Hex("#705F51")
	t.Accent = s.Hex(brandInkButton)
	t.AccentStrong = s.Hex("#3B2C23")
	t.AccentSubtle = s.Hex("#EADDC9")
	t.AccentForeground = s.Hex("#FFF9EE")
	t.AccentBorder = s.Hex("#C8B79F")
	t.Focus = s.Hex(brandInkButton).Alpha(.55)
	t.Success = s.Hex("#1B6E4B")
	t.Warning = s.Hex("#8F5514")
	t.Danger = s.Hex("#B42318")
	t.Info = s.Hex("#594737")
	return t
}

// brandTheme 把手势/控件库共用的 ui.Theme 也换成品牌调色板；UIArc 控件随后
// 通过 TokensOf 还原出的 Accent/Surface/Text 等与上方 Token 一致。
func brandTheme(dark bool) *ui.Theme {
	t := brandTokens(dark)
	theme := t.Theme()
	theme.Spacing = 4
	// 菜单/下拉高亮走中性悬停面(beta.17 新增字段,留空回退强调色满填)。
	theme.MenuHighlight = theme.SurfaceHover
	theme.MenuHighlightText = theme.Text
	if dark {
		theme.Accent = s.Hex("#F2E6D0")
		theme.AccentHover = s.Hex("#FFF7E8")
		theme.AccentPressed = s.Hex("#DDD0B9")
		theme.AccentText = s.Hex("#231B16")
		theme.InactiveAccent = s.Hex("#9B8D7C")
		theme.Selection = s.Hex("#F2E6D0").Alpha(.24)
		theme.Focus = s.Hex("#F2E6D0").Alpha(.64)
		return theme
	}
	theme.Accent = s.Hex(brandInkButton)
	theme.AccentHover = s.Hex("#3B2C23")
	theme.AccentPressed = s.Hex("#15100D")
	theme.AccentText = s.Hex("#FFF9EE")
	theme.InactiveAccent = s.Hex("#9A8874")
	theme.Selection = s.Hex(brandInkButton).Alpha(.18)
	theme.Focus = s.Hex(brandInkButton).Alpha(.55)
	return theme
}

type brandThemeKey struct {
	mode         int
	highContrast bool
	textScale    float32
	spacing      float32
}

// brandProvider 是移动端的主题根：外观三态（跟随系统/浅色/深色）使用从
// LOGO 提取的品牌 Token。跟随系统走 Context.SetThemes(浅, 深)，系统外观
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
