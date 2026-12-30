package ui

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// NewPluginWindow 创建只承载一个插件 window.main 组件的独立原生窗口视图。
// 它和主窗口共享同一个 App 与插件宿主；窗口关闭后会话由管理器继续保留，
// 重新打开可以回放原输出，只有显式关闭标签或退出宿主才结束进程。
func NewPluginWindow(a *app.App, owner string) *UI {
	u := New(a)
	u.standalonePlugin = owner
	return u
}

// PluginWindowOptions 是独立插件窗口的原生窗口参数。它使用系统标题栏，
// 因为主窗口的自绘标题栏绑定着侧栏/设置等主界面状态，不适合复用。
func PluginWindowOptions(v *UI, title, owner string) mygo.WindowOptions {
	if title == "" {
		title = "A哒 · 插件"
	}
	return mygo.WindowOptions{
		Title:           title,
		Width:           1060,
		Height:          720,
		MinWidth:        720,
		MinHeight:       480,
		StateKey:        "ada-chat-plugin-window-" + owner,
		BackgroundColor: "light-dark(#f5f5f6, #16171a)", // 与 BgLayout 同值,切换不闪暖色
		Content:         hostui.View(v.Root()),
	}
}

// SetOpenPluginWindow 由桌面宿主注入：主窗口点击 window.main 插件时打开或
// 聚焦该插件的独立窗口。返回 false 表示宿主无法创建窗口。
func (u *UI) SetOpenPluginWindow(fn func(pluginID string) bool) {
	if u != nil {
		u.openPluginWindow = fn
	}
}

// SetClosePluginWindow 由桌面宿主注入停用时关独立窗口的回调。
func (u *UI) SetClosePluginWindow(fn func(pluginID string)) {
	if u != nil {
		u.closePluginWindow = fn
	}
}

// pluginWindowFrame 是独立插件窗口帧:发布快照、下发主题、
// 尺寸变化通知插件(PTY 控制台据此估算列行);不吞主窗口快捷键。
func (u *UI) pluginWindowFrame(c *hostui.Context, tk *theme.Tokens) {
	if !c.Vibrancy() {
		c.SetRootBackground(tk.BgLayout)
	}
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
		u.Plugins.SyncAsk()
		u.Plugins.SyncA2UI()
		if w, h := c.Size(); w != u.pluginWinW || h != u.pluginWinH {
			u.pluginWinW, u.pluginWinH = w, h
			u.Plugins.NotifyWindowSize(u.standalonePlugin, w, h)
		}
	}
}

// pluginWindowMount 挂独立插件窗口组件;未装载时明示空态。
func (u *UI) pluginWindowMount() {
	tk := u.frameTkSig()
	// 给插件根一个确定的剩余高度,否则 Scroll/grow 只按内容高。
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return u.ownedSlotPresent(plugins.SlotWindowMain, u.standalonePlugin) },
			func() { u.ownedSlotMount(plugins.SlotWindowMain, u.standalonePlugin) },
			func() {
				msg := "此插件没有可用的独立窗口组件"
				if u.Plugins == nil {
					msg = "插件宿主未就绪"
				} else if u.App != nil && !u.App.PluginSlotEnabled(u.standalonePlugin, plugins.SlotWindowMain) {
					msg = "此插件的独立窗口槽位已停用，可在插件列表重新启用"
				} else if u.App != nil {
					for _, id := range u.App.DisabledPluginIDs() {
						if id == u.standalonePlugin {
							msg = "此插件已停用，可在插件列表重新启用"
						}
					}
				}
				ui.Text(msg).Style(s.FontSize(13), s.Padding(16),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
	})
}
