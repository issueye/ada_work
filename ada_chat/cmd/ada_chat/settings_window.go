package main

import (
	"log"

	"github.com/egoist/mygo"

	"ada_chat/internal/ui"
)

// openSettingsWindow 打开或聚焦独立的「A哒 · 设置」窗口。它使用共享的
// App 状态但拥有自己的 UI 视图、原生窗口、位置尺寸记忆与关闭生命周期；
// 主窗口保持原样，保存成功后只刷新主窗口，不把主窗口重新创建一次。
func (a *trayApp) openSettingsWindow() {
	if a == nil || a.state == nil {
		return
	}
	if a.settingsWin != nil && !a.settingsWin.IsDestroyed() {
		if a.settingsWin.IsMinimized() {
			a.settingsWin.Restore()
		}
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()
		return
	}
	sv := ui.NewSettingsWindow(a.state)
	if a.view != nil {
		// 插件设置分类只在宿主挂接时出现；独立窗与主窗共享同一个插件宿主。
		sv.SetPlugins(a.view.Plugins)
	}
	sw := mygo.NewWindow(ui.SettingsWindowOptions(sv))
	sv.SetWindow(sw)
	if err := sw.SetIcon(ui.AppIcon()); err != nil {
		log.Printf("设置窗口图标失败: %v", err)
	}
	// 目录/文件选择器在后台 goroutine 完成，经本窗自己的 Update 回到 UI
	// 线程并重绘本窗，不再落进主窗的调度队列或阻塞 UI 帧。
	sv.SetDispatch(func(fn func()) {
		if !sw.IsDestroyed() {
			sw.Update(fn)
		}
	})
	sv.SetSettingsApplied(func() {
		if a.view != nil {
			a.view.NotifySettingsSaved()
		}
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Invalidate()
		}
	})
	sv.SetSettingsLiveApplied(func() {
		// 立即生效的开关/主题/皮肤只让主窗重绘；不产生「设置已保存」提示。
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Invalidate()
		}
	})
	sv.SetRerunOnboarding(func() {
		if a.view != nil {
			a.view.RerunOnboarding()
			a.showMainWindow()
		}
	})
	// 原生标题栏 X/Esc 关闭时若有未保存修改，先弹出设置视图里的放弃确认；
	// 干净关闭不写盘。真正确认放弃或保存成功后 finishSettingsExit 会关闭本窗。
	sw.OnClose(func(e *mygo.CloseEvent) {
		if a.shouldInterceptSettingsClose(sv) {
			e.PreventDefault()
			sw.Invalidate()
		}
	})
	sw.OnClosed(func() {
		if a.settingsWin == sw {
			a.settingsWin = nil
			a.settingsView = nil
		}
	})
	a.settingsWin, a.settingsView = sw, sv
	sw.Show()
	sw.Focus()
}
