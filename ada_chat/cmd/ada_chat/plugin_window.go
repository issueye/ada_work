package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"

	"ada_chat/internal/ui"
)

// terminalProcessExecutable 定位与 ada_chat 同目录发布的独立 PTY 程序。
func terminalProcessExecutable() string {
	if p := strings.TrimSpace(os.Getenv("ADA_PTY_EXE")); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return "ada_pty"
	}
	name := "ada_pty"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name)
}

// computerUseProcessExecutable 定位与 ada_chat 同目录发布的 computer_use.exe。
func computerUseProcessExecutable() string {
	if p := strings.TrimSpace(os.Getenv("ADA_COMPUTER_USE_EXE")); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return "computer_use"
	}
	name := "computer_use"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name)
}

// invalidatePluginWindows 在插件树/状态更新后请求所有仍存活的独立插件窗口
// 重绘一帧。它只做线程安全的 Invalidate，不把主窗口的 Update 闭包搬到这里
// （Update 闭包属于主视图状态，不能执行多次）。
func (a *trayApp) invalidatePluginWindows() {
	if a == nil {
		return
	}
	a.pluginWinMu.Lock()
	wins := make([]*mygo.Window, 0, len(a.pluginWins)+1)
	for _, w := range a.pluginWins {
		wins = append(wins, w)
	}
	if a.petWin != nil {
		wins = append(wins, a.petWin)
	}
	a.pluginWinMu.Unlock()
	for _, w := range wins {
		if w != nil && !w.IsDestroyed() {
			w.Invalidate()
		}
	}
}

// openPluginWindow 为贡献 window.main 的插件打开一个独立原生窗口；同一插件
// 已打开时只聚焦/恢复它。窗口关闭只丢弃窗口对象，PTY 等会话仍由插件宿主
// 管理；用户可在重开的窗口里继续看到原会话，或显式关闭标签结束它。
func (a *trayApp) openPluginWindow(owner string) bool {
	if a == nil || a.state == nil || a.view == nil || a.view.Plugins == nil || owner == "" {
		return false
	}
	a.pluginWinMu.Lock()
	existing := a.pluginWins[owner]
	a.pluginWinMu.Unlock()
	if existing != nil && !existing.IsDestroyed() {
		if existing.IsMinimized() {
			existing.Restore()
		}
		existing.Show()
		existing.Focus()
		existing.Invalidate()
		return true
	}

	v := ui.NewPluginWindow(a.state, owner)
	v.SetPlugins(a.view.Plugins)
	// 组件可能在宿主装载时就已 setup（当时快照还是空的）；真正开窗时再发布
	// 最新状态并发一次 open，让它重新读会话表/按当前工作区建首会话。
	a.view.Plugins.Publish(a.state)
	title := a.view.Plugins.WindowTitle(owner)
	w := mygo.NewWindow(ui.PluginWindowOptions(v, title, owner))
	v.SetWindow(w)
	if err := w.SetIcon(ui.AppIcon()); err != nil {
		log.Printf("插件窗口图标失败: %v", err)
	}
	v.SetDispatch(func(fn func()) {
		if !w.IsDestroyed() {
			w.Update(fn)
		}
	})
	w.OnClosed(func() {
		a.pluginWinMu.Lock()
		if a.pluginWins[owner] == w {
			delete(a.pluginWins, owner)
			delete(a.pluginViews, owner)
		}
		a.pluginWinMu.Unlock()
		// 独立窗口组件仍挂载在插件运行时里；通知它停止只为该窗口服务的轮询/定时器。
		if a.view != nil && a.view.Plugins != nil {
			a.view.Plugins.NotifyWindowClosed(owner)
		}
	})
	a.pluginWinMu.Lock()
	if a.pluginWins == nil {
		a.pluginWins = map[string]*mygo.Window{}
		a.pluginViews = map[string]*ui.UI{}
	}
	a.pluginWins[owner] = w
	a.pluginViews[owner] = v
	a.pluginWinMu.Unlock()
	w.Show()
	w.Focus()
	// 事件必须在窗口登记进 pluginWins 之后再发：它可能同步触发插件重读会话
	// 表/新建首会话，并在 OnTree dispatch 里 invalidate 已登记的窗口。旧顺序
	// 在登记前发出，状态更新虽完成却不再有机会把「0 个会话」刷成实际会话。
	_ = a.view.Plugins.Open(owner)
	w.Invalidate()
	return true
}
