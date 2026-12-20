package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
)

// NewSettingsWindow 创建只承载「常规设置」的独立视图，与主窗口共享同一个
// App 状态。宿主为它新建原生窗口并 SetWindow；保存写回共享偏好后由
// settingsApplied 回调刷新/通知主窗口，随后关闭本窗口。无头测试可直接
// 挂到 mui.Tester 上验证独立根布局。
func NewSettingsWindow(a *app.App) *UI {
	u := New(a)
	u.standaloneSettings = true
	u.openSettingsWindow = nil
	u.settingsApplied = nil
	u.openSettings()
	return u
}

// SetOpenSettingsWindow 由桌面宿主注入：主窗口点击齿轮/Ctrl+,/用户菜单
// 「常规设置」时改为打开或聚焦独立设置窗口；未注入时保持旧的内嵌整页，
// 便于无头测试与嵌入场景。
func (u *UI) SetOpenSettingsWindow(fn func()) {
	if u != nil {
		u.openSettingsWindow = fn
	}
}

// SetSettingsApplied 由宿主注入：独立设置窗口成功写盘后调用，用来刷新
// 主窗口并在主窗口提示「设置已保存」；失败时设置窗口保持打开供修正。
func (u *UI) SetSettingsApplied(fn func()) {
	if u != nil {
		u.settingsApplied = fn
	}
}

// SetSettingsLiveApplied 由宿主注入独立设置视图：立即生效项（主题、主色、
// 皮肤、开关）写盘成功后只请求主窗重绘，不触发「设置已保存」提示。
func (u *UI) SetSettingsLiveApplied(fn func()) {
	if u != nil {
		u.settingsLiveApplied = fn
	}
}

// SetSharedPrefsChanged 由宿主注入主视图：主窗切换明暗等外部写入后，
// 请求已经打开的独立设置窗重绘并同步未编辑的外观字段。
func (u *UI) SetSharedPrefsChanged(fn func()) {
	if u != nil {
		u.sharedPrefsChanged = fn
	}
}

// SetRerunOnboarding 由宿主注入独立设置视图：「重新运行设置向导」交给
// 主窗口显示，当前设置窗在草稿清理后正常关闭。
func (u *UI) SetRerunOnboarding(fn func()) {
	if u != nil {
		u.rerunOnboarding = fn
	}
}

// requestOpenSettings 是用户点击设置入口的统一分流点。
func (u *UI) requestOpenSettings() {
	if u.openSettingsWindow != nil {
		u.openSettingsWindow()
		return
	}
	u.openSettings()
}

// settingsWindowRoot 是独立设置窗口的完整根视图：标题栏（含动态保存/放弃
// 动作）、居中限宽的原生 Onevra Settings、放弃确认与反馈层；不绘制主窗口
// 的侧栏、对话、插件或托盘，也跳过主窗口的全局快捷键。
func (u *UI) settingsWindowRoot(c *mui.Context, tk *theme.Tokens) {
	// 先与共享偏好对齐，再绘制页签与草稿；插件设置页依赖与主窗相同的
	// 发布快照和皮肤主题，不能因为入口换到独立窗口而丢失插件宿主。
	u.syncExternalSettings()
	if u.Plugins != nil {
		u.Plugins.Publish(u.App)
		u.Plugins.SyncTheme(tk)
	}
	page := mui.Column(c).Fill()
	if !c.Vibrancy() {
		page.Background(tk.BgLayout)
	}
	page.Children(func() {
		u.titleBar(c)
		if u.settingsPageOpen {
			u.settingsPageView(c, tk)
		}
		u.settingsLeaveDialog(c)
		components.Toasts(c, components.ToastOptions{Placement: components.ToastTop})
	})
}

// finishSettingsExit 统一收尾：内嵌形态恢复主工作区；独立形态关闭自己的
// 原生窗口（宿主 OnClosed 回调再清理引用）。保存成功、干净返回/放弃确认
// 都走这里。
func (u *UI) finishSettingsExit() {
	u.settingsPageOpen = false
	u.settingsLeaveConfirm = false
	u.settingsEditing = ""
	u.settingsEditErr = ""
	if u.standaloneSettings && u.win != nil && !u.win.IsDestroyed() {
		u.win.Close()
	}
}

// ownWindowClosed 报告所属原生窗口是否已销毁；无窗口的无头测试返回 false。
func (u *UI) ownWindowClosed() bool {
	return u != nil && u.win != nil && u.win.IsDestroyed()
}

// invalidateOwnWindow 在后台结果回到 UI 线程后请求重绘结果所属的窗口。
// 独立设置窗不能依赖主窗的调度顺带刷新；无头测试可注入 redraw 观察调用。
func (u *UI) invalidateOwnWindow() {
	if u == nil || u.ownWindowClosed() {
		return
	}
	if u.redraw != nil {
		u.redraw()
		return
	}
	if u.win != nil {
		u.win.Invalidate()
	}
}

// InterceptSettingsWindowClose 供宿主原生 OnClose 调用。独立窗口的新交互
// 没有全局待保存草稿：立即生效项已经写盘，显式编辑项未点保存的文本只是
// 单项临时输入，关窗即丢弃。因此始终放行；确认框只保留给旧内嵌路径。
func (u *UI) InterceptSettingsWindowClose() bool {
	return false
}

// NotifySettingsSaved 由宿主在独立设置保存成功后的回调里调用，使主窗口下一
// 帧显示一次「设置已保存」；主窗口本身同时被 Invalidate 重绘应用新皮肤。
func (u *UI) NotifySettingsSaved() {
	if u != nil {
		u.settingsSavedPending = true
	}
}
