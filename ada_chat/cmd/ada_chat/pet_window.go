package main

// 桌面宠物窗口：应用启动后在桌面工作区右下角显示一只透明置顶的小宠；
// 不依赖主窗口最小化，主窗口显示/还原也不会隐藏它。窗口大小在收起态
// （头像 + 气泡）与展开态（精简对话面板）之间切换，默认保持底边位置；
// 用户可以拖动窗口并记住位置，之后尺寸变化会保留左上角并约束在工作区内。
//
// 边界：窗口本身不持有会话状态；宠物组件经 host.chat.* 读写 App 会话，
// 经 host.window.* 请求还原主窗与切换面板尺寸。所有窗口操作都在 UI 主线程。

import (
	"log"
	"time"

	"github.com/egoist/mygo"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// petWindowGap 是宠物窗口与桌面工作区右下边缘的间距（DIP）。
const petWindowGap = 24

// showDesktopPet 创建/显示桌面宠物窗口；应用启动即可显示，不再依赖主窗最小化。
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
		w.OnMove(func() { a.onPetWindowMoved(w) })
		expanded = false
	}
	a.applyPetWindowBounds(w, expanded)
	// 不抢当前前台窗口的焦点，只把宠物显示到桌面右下角。
	w.ShowInactive()
	w.Invalidate()
	// 通知宠物组件窗口已可见：刷新机器人/消息并开始轻量轮询。
	_ = a.view.Plugins.Open(plugins.PetPluginID)
}

// syncDesktopPetVisibility 按当前 window.pet 槽位是否启用，立即显示/隐藏宠物窗口。
// 插件整体启停或单槽位停用后由 Host.SyncPetWindow 调回。
func (a *trayApp) syncDesktopPetVisibility() {
	if a == nil || a.view == nil || a.view.Plugins == nil {
		return
	}
	if a.view.Plugins.Has(plugins.SlotWindowPet) {
		a.showDesktopPet()
		return
	}
	a.hideDesktopPet()
}

// loadPetPosition 从偏好恢复上次拖动后的位置；只在窗口首次准备显示前调用。
func (a *trayApp) loadPetPosition() {
	if a == nil || a.state == nil {
		return
	}
	a.pluginWinMu.Lock()
	a.petMoved = a.state.Prefs.PetWindowMoved
	if a.petMoved {
		a.petX, a.petY = a.state.Prefs.PetWindowX, a.state.Prefs.PetWindowY
	}
	a.pluginWinMu.Unlock()
}

// onPetWindowMoved 记录用户拖动后的位置；程序化 SetBounds 触发的 OnMove
// 位置与上次写入的 petX/petY 相等，不会误判成用户拖动。
func (a *trayApp) onPetWindowMoved(w *mygo.Window) {
	if a == nil || w == nil {
		return
	}
	x, y := w.Position()
	a.pluginWinMu.Lock()
	if a.petWin != w || (a.petX == x && a.petY == y) {
		a.pluginWinMu.Unlock()
		return
	}
	a.petX, a.petY = x, y
	a.petMoved = true
	if a.petSaveTimer != nil {
		a.petSaveTimer.Stop()
	}
	a.petSaveTimer = time.AfterFunc(300*time.Millisecond, func() {
		a.pluginWinMu.Lock()
		target := a.win
		px, py := a.petX, a.petY
		a.petSaveTimer = nil
		a.pluginWinMu.Unlock()
		if target != nil && !target.IsDestroyed() {
			target.Update(func() { a.persistPetPosition(px, py) })
		}
	})
	a.pluginWinMu.Unlock()
}

func (a *trayApp) persistPetPosition(x, y int) {
	if a == nil || a.state == nil {
		return
	}
	p := &a.state.Prefs
	if p.PetWindowMoved && p.PetWindowX == x && p.PetWindowY == y {
		return
	}
	p.PetWindowMoved = true
	p.PetWindowX, p.PetWindowY = x, y
	if err := a.state.SavePrefs(); err != nil {
		log.Printf("保存桌面宠物位置失败: %v", err)
	}
}

// hideDesktopPet 隐藏桌面宠物窗口并通知插件停止轮询；窗口对象保留供下次复用。
func (a *trayApp) hideDesktopPet() {
	if a == nil {
		return
	}
	a.pluginWinMu.Lock()
	w := a.petWin
	// 隐藏即重置展开态:组件侧 onHide 同步收起,再启用时窗口
	// 按收起尺寸显示,不出现 660×480 透明窗装一枚药丸。
	a.petExpanded = false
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

// applyPetWindowBounds：默认把窗口放到主显示器工作区右下角（留 petWindowGap
// 边距），并按目的地尺寸计算左上角，使收起/展开切换时底边保持稳定；用户拖动
// 过之后保持其左上角位置（尺寸变化时只做工作区内的边界约束）。
func (a *trayApp) applyPetWindowBounds(w *mygo.Window, expanded bool) {
	width, height := ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight
	if expanded {
		width, height = ui.PetWindowExpandedWidth, ui.PetWindowExpandedHeight
	}
	area := mygo.Screen.PrimaryDisplay().WorkArea
	a.pluginWinMu.Lock()
	x, y := a.petX, a.petY
	moved := a.petMoved
	if !moved {
		x = area.X + area.Width - width - petWindowGap
		y = area.Y + area.Height - height - petWindowGap
	}
	if x < area.X {
		x = area.X
	}
	if y < area.Y {
		y = area.Y
	}
	if x+width > area.X+area.Width {
		x = area.X + area.Width - width
	}
	if y+height > area.Y+area.Height {
		y = area.Y + area.Height - height
	}
	if x < area.X {
		x = area.X
	}
	if y < area.Y {
		y = area.Y
	}
	// 先登记预期位置，再 SetBounds；OnMove 回调按它过滤程序化移动。
	a.petX, a.petY = x, y
	a.pluginWinMu.Unlock()
	w.SetBounds(mygo.Rectangle{X: x, Y: y, Width: width, Height: height})
}
