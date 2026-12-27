package ui

import (
	"github.com/egoist/mygo"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/theme"
	components "ada_chat/internal/onevra"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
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
		BackgroundColor: "light-dark(#fcfbf9, #211f1c)",
		Content:         mui.View(v.Root),
	}
}

// SetOpenPluginWindow 由桌面宿主注入：主窗口点击 window.main 插件时打开或
// 聚焦该插件的独立窗口。返回 false 表示宿主无法创建窗口。
func (u *UI) SetOpenPluginWindow(fn func(pluginID string) bool) {
	if u != nil {
		u.openPluginWindow = fn
	}
}

// pluginWindowRoot 是独立插件窗口的完整根：只发布快照、下发主题并画该插件
// 的 window.main 组件；不画主窗口的侧栏、对话与标题栏，也不吞主窗口快捷键。
func (u *UI) pluginWindowRoot(c *mui.Context, tk *theme.Tokens) {
	// 必须在画插件组件前发布快照：插件 setup/点击同步调用 host.pty.open，
	// 它会用当前快照解析活动会话的默认工作区；放进 Children 回调就晚了一拍。
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
		u.Plugins.SyncAsk()
		// 插件界面拿不到窗口尺寸：尺寸变化时发 window.resize，PTY 控制台
		// 据此估算列行并调 pty.resize。只发给窗口所属插件。
		if w, h := c.Size(); w != u.pluginWinW || h != u.pluginWinH {
			u.pluginWinW, u.pluginWinH = w, h
			u.Plugins.NotifyWindowSize(u.standalonePlugin, w, h)
		}
	}
	page := mui.Column(c).Fill()
	if !c.Vibrancy() {
		page.Background(tk.BgLayout)
	}
	page.Children(func() {
		// 与主窗口的整页容器同形：给插件的根 Column fill 一个确定的剩余高度，
		// 否则它的 Scroll/grow 只按内容高度计算，内容会缩在窗口中间。
		mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			if u.Plugins == nil {
				mui.Text(c, "插件宿主未就绪").FontSize(13).TextColor(tk.TextSecondary).Padding(16)
				return
			}
			if !u.Plugins.DrawOwned(c, plugins.SlotWindowMain, u.standalonePlugin) {
				mui.Text(c, "此插件没有可用的独立窗口组件").FontSize(13).
					TextColor(tk.TextSecondary).Padding(16)
			}
		})
		components.Toasts(c, components.ToastOptions{Placement: components.ToastTop})
	})
}
