package ui

import (
	"runtime"

	"github.com/egoist/mygo"

	"ada_chat/internal/hostui"
)

// WindowOptions 是打开窗口时的参数：尺寸、自绘标题栏和画这一页的视图。
func WindowOptions(v *UI) mygo.WindowOptions {
	o := mygo.WindowOptions{
		Title:  "A哒",
		Width:  1180,
		Height: 780,
		// 窄于 900 侧栏收成图标轨,主区仍可读;最小宽给到 640,
		// 与设置窗同口径,不再把窗口卡在完整侧栏宽度上。
		MinWidth:        640,
		MinHeight:       560,
		StateKey:        "ada-chat-main",
		BackgroundColor: "light-dark(#f5f5f6, #16171a)", // 与 BgLayout 同值,切换不闪暖色
		Content:         hostui.View(v.Root()),
	}
	if runtime.GOOS == "windows" {
		// A frameless window lets MyGo cover Windows 10's visible white
		// non-client border, which a hidden title bar keeps. The title bar
		// draws its own minimize/maximize/close buttons.
		o.Frameless = true
		o.CornerRadius = 8
	} else {
		o.TitleBarStyle = mygo.TitleBarHidden
		o.TitleBarHeight = TitleBarHeight
	}
	return o
}

// SettingsWindowOptions 是独立「常规设置」窗口的参数：与主窗口同样的自绘
// 标题栏/Windows 圆角与主题背景，但尺寸更紧凑、记住独立的位置尺寸，标题
// 明确为「A哒 · 设置」。最小 640×560,设置页窄屏断点 760
// 使 640-760 区间分类选择器可达(UI v2 批2)。
func SettingsWindowOptions(v *UI) mygo.WindowOptions {
	o := WindowOptions(v)
	o.Title = "A哒 · 设置"
	o.Width = 1060
	o.Height = 860
	o.MinWidth = 640
	o.MinHeight = 560
	o.StateKey = "ada-chat-settings"
	return o
}
