package main

// 桌面宠物窗口：主窗口最小化时在桌面工作区右下角显示一只透明置顶的小宠；
// 主窗口还原/从托盘回来时隐藏。窗口大小在收起态（头像 + 气泡）与展开态
// （精简对话面板）之间切换，底边保持在原位置附近，视觉上向上展开。
//
// 边界：窗口本身不持有会话状态；宠物组件经 host.chat.* 读写 App 会话，
// 经 host.window.* 请求还原主窗与切换面板尺寸。所有窗口操作都在 UI 主线程。

import (
	"log"

	"github.com/egoist/mygo"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// petWindowGap 是宠物窗口与桌面工作区右下边缘的间距（DIP）。
const petWindowGap = 24

// showDesktopPet 在主窗口最小化后显示桌面宠物窗口；首次调用时创建透明置顶窗口。
func (a *trayApp) showDesktopPet() {
	if a == nil || a.state == nil || a.view == nil || a.view.Plugins == nil {
		return
	}
	if !a.view.Plugins.Has(plugins.SlotWindowPet) {
		return
	}
	a.pluginWinMu.Lock()
	w := a.petWin
	expanded := a.petExpanded
	a.pluginWinMu.Unlock()

	if w == nil || w.IsDestroyed() {
		v := ui.NewDesktopPetWindow(a.state)
		v.SetPlugins(a.view.Plugins)
		w = mygo.NewWindow(ui.DesktopPetWindowOptions(v))
		v.SetWindow(w)
		if err := w.SetIcon(ui.AppIcon()); err != nil {
			log.Printf("桌面宠物窗口图标失败: %v", err)
		}
		v.SetDispatch(func(fn func()) {
			if !w.IsDestroyed() {
				w.Update(fn)
			}
		})
		w.OnClosed(func() {
			a.pluginWinMu.Lock()
			if a.petWin == w {
				a.petWin = nil
				a.petView = nil
			}
			a.pluginWinMu.Unlock()
			if a.view != nil && a.view.Plugins != nil {
				a.view.Plugins.NotifyWindowClosed(plugins.PetPluginID)
			}
		})
		a.pluginWinMu.Lock()
		a.petWin, a.petView = w, v
		a.petExpanded = false
		a.pluginWinMu.Unlock()
		expanded = false
	}
	a.applyPetWindowBounds(w, expanded)
	// 不抢当前前台窗口的焦点，只把宠物显示到桌面右下角。
	w.ShowInactive()
	w.Invalidate()
	// 通知宠物组件窗口已可见：刷新机器人/消息并开始轻量轮询。
	_ = a.view.Plugins.Open(plugins.PetPluginID)
}

// hideDesktopPet 隐藏桌面宠物窗口并通知插件停止轮询；窗口对象保留供下次复用。
func (a *trayApp) hideDesktopPet() {
	if a == nil {
		return
	}
	a.pluginWinMu.Lock()
	w := a.petWin
	a.pluginWinMu.Unlock()
	if w == nil || w.IsDestroyed() {
		return
	}
	w.Hide()
	if a.view != nil && a.view.Plugins != nil {
		a.view.Plugins.NotifyWindowClosed(plugins.PetPluginID)
	}
}

// setPetPanelOpen 按宠物面板展开/收起调整窗口尺寸；由 host.window.setPetPanel 调用。
func (a *trayApp) setPetPanelOpen(open bool) bool {
	if a == nil {
		return false
	}
	a.pluginWinMu.Lock()
	a.petExpanded = open
	w := a.petWin
	a.pluginWinMu.Unlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	a.applyPetWindowBounds(w, open)
	w.Invalidate()
	return true
}

// applyPetWindowBounds 把窗口放到主显示器工作区右下角（留 petWindowGap 边距），
// 并按目的地尺寸计算左上角，使收起/展开切换时底边保持稳定。
func (a *trayApp) applyPetWindowBounds(w *mygo.Window, expanded bool) {
	width, height := ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight
	if expanded {
		width, height = ui.PetWindowExpandedWidth, ui.PetWindowExpandedHeight
	}
	area := mygo.Screen.PrimaryDisplay().WorkArea
	x := area.X + area.Width - width - petWindowGap
	y := area.Y + area.Height - height - petWindowGap
	if x < area.X {
		x = area.X
	}
	if y < area.Y {
		y = area.Y
	}
	w.SetBounds(mygo.Rectangle{X: x, Y: y, Width: width, Height: height})
}
