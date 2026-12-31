package main

// A哒 的托盘图标与自绘菜单。托盘菜单不是系统原生菜单，而是 MyGo 的
// Flyout 里用 旧对账 画的面板；Linux 的 AppIndicator 只能显示原生菜单，所以
// 只在 Linux 上使用由同一份行数据构建的原生菜单。

import (
	_ "embed"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"ada_chat/internal/hostui"
	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

//go:embed resources/tray.png
var trayIconPNG []byte

const (
	appTitle = "A哒"
	trayID   = "ada-chat-tray"
)

// trayApp 是托盘窗口与主窗口之间的薄胶水：状态和视图归 main 持有，
// 这里只记住窗口、托盘、面板与测试可替换的退出钩子。
// 所有方法都在 UI 主线程调用（mygo 的托盘/窗口回调与测试都是）。
type trayApp struct {
	state *app.App
	view  *ui.UI
	win   *mygo.Window
	// settingsWin/settingsView 是独立的「常规设置」窗口；主窗口与设置窗口
	// 共享 state，但各自拥有视图与窗口生命周期。
	settingsWin  *mygo.Window
	settingsView *ui.UI
	// pluginWins/pluginViews 是按插件 id 打开的独立窗口；detach 与
	// invalidatePluginWindows 可能从后台 dispatch 调用，用 pluginWinMu 保护。
	pluginWinMu sync.Mutex
	pluginWins  map[string]*mygo.Window
	pluginViews map[string]*ui.UI
	// petWin/petView 是应用启动即显示的桌面宠物透明窗口；与插件独立窗口
	// 共用 pluginWinMu 保护（invalidate 可能从后台 dispatch 调用）。
	petWin      *mygo.Window
	petView     *ui.UI
	petExpanded bool
	// 拖动后的左上角位置（DIP）；petMoved=false 时仍使用工作区右下角默认位置。
	petX, petY   int
	petMoved     bool
	petSaveTimer *time.Timer

	tray     *mygo.Tray
	trayMenu *mygo.Menu
	quitting bool

	panel        *mygo.Window
	panelSel     int
	panelBridge  *trayPanelBridge
	panelEntries []trayPanelEntry
	// panelCounts 是状态摘要计数快照(打开取一次、1 秒刷新,
	// 禁止每帧全量收集);panelTickStop 关面板时停刷新链。
	panelCounts   trayCounts
	panelCountsAt time.Time
	panelTickStop chan struct{}
	// trayQuit 在测试里替换 mygo.App.Quit，避免真的结束测试进程。
	trayQuit func()
}

func (a *trayApp) startTray() {
	if a == nil || a.tray != nil {
		return
	}
	opts := mygo.TrayOptions{ID: trayID, Icon: trayIconPNG, ToolTip: appTitle}
	if runtime.GOOS == "linux" {
		opts.Menu = a.buildTrayMenu()
	}
	tray, err := mygo.NewTray(opts)
	if err != nil {
		// 没有托盘还有任务栏/程序坞可回到窗口；创建失败时关闭窗口仍直接退出。
		log.Printf("托盘图标不可用: %v", err)
		return
	}
	a.tray = tray
	if opts.Menu != nil {
		a.trayMenu = opts.Menu
	}
	if runtime.GOOS != "linux" {
		// 左键和右键都开自绘菜单；再次点击由 toggle 关闭。
		tray.OnClick(a.toggleTrayPanel)
		tray.OnRightClick(a.toggleTrayPanel)
	}
	a.trayPanelCaptureWhenReady()
}

// stopTray 在 App.Run 返回后清理托盘和 flyout；窗口本身由 MyGo 关闭。
func (a *trayApp) stopTray() {
	if a == nil {
		return
	}
	a.dismissTrayPanel()
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
}

// trayPanelCaptureWhenReady 是开发与验收用的截图钩子：
// ADA_CHAT_TRAY_PANEL=<png> 打开面板、截图、退出；设为 - 则留下打开的面板。
func (a *trayApp) trayPanelCaptureWhenReady() {
	path := strings.TrimSpace(os.Getenv("ADA_CHAT_TRAY_PANEL"))
	if path == "" {
		return
	}
	if path == "-" {
		go func() {
			time.Sleep(2 * time.Second)
			mygo.RunOnMain(a.toggleTrayPanel)
		}()
		return
	}
	go func() {
		time.Sleep(2 * time.Second)
		mygo.RunOnMain(a.toggleTrayPanel)
		time.Sleep(500 * time.Millisecond)
		mygo.RunOnMain(func() {
			panel := a.panel
			if panel == nil {
				log.Printf("托盘面板截图: 面板没有打开")
				mygo.App.Exit(1)
				return
			}
			data, err := panel.CapturePage()
			if err != nil {
				log.Printf("托盘面板截图失败: %v", err)
				mygo.App.Exit(1)
				return
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				log.Printf("写托盘面板截图失败: %v", err)
			}
			mygo.App.Exit(0)
		})
	}()
}

// buildTrayMenu 是 Linux 的 AppIndicator 原生菜单：行来自 trayPanelEntries，
// 和自绘面板共用一份文案、顺序与选中状态。托盘菜单按 mygo 口径
// 仍由系统显示,不受窗口 PopoverMenus 自绘设置影响(明示保留)。
func (a *trayApp) buildTrayMenu() *mygo.Menu {
	entries := a.trayPanelEntries()
	items := make([]*mygo.MenuItem, 0, len(entries)+2)
	for _, e := range entries {
		label := e.Label
		if e.NativeLabel != "" {
			label = e.NativeLabel
		}
		switch {
		case e.Sep:
			items = append(items, mygo.Separator())
		case e.Section && e.Act == nil:
			items = append(items, &mygo.MenuItem{Label: label, Disabled: true})
		default:
			item := &mygo.MenuItem{ID: e.ID, Label: label, Disabled: e.Disabled}
			if e.ID == "quit" {
				item.Role = mygo.RoleQuit
			} else if e.Act != nil {
				act := e.Act
				item.Click = func(*mygo.MenuItem, *mygo.Window) { act() }
			}
			if e.Radio {
				item.Type = mygo.MenuItemRadio
				item.Checked = e.Checked
			}
			items = append(items, item)
		}
	}
	return mygo.NewMenu(items)
}

// refreshTrayMenu 让 Linux 的原生菜单跟上状态；其它平台的面板每帧自己读状态。
func (a *trayApp) refreshTrayMenu() {
	if a == nil || a.tray == nil {
		return
	}
	if runtime.GOOS == "linux" {
		menu := a.buildTrayMenu()
		a.trayMenu = menu
		a.tray.SetMenu(menu)
		return
	}
	if a.panel != nil {
		a.panel.Invalidate()
	}
}

// toggleTrayPanel 打开或关闭锚在托盘图标旁的菜单面板。
func (a *trayApp) toggleTrayPanel() {
	if a == nil {
		return
	}
	if a.panel != nil {
		a.dismissTrayPanel()
		return
	}
	if a.tray == nil {
		a.showMainWindow()
		return
	}
	a.panelSel = 0
	a.panelCountsAt = time.Time{} // 打开即取计数快照
	panel := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:      a.tray,
		Placement: mygo.PlacementBottom,
		Gap:       4,
		Width:     int(trayPanelWidth),
		Height:    a.trayPanelHeight(),
		Focusable: true,
		Shadow:    true,
		Popover:   runtime.GOOS == "darwin",
		Content:   hostui.View(a.trayRoot()),
	})
	a.panel = panel
	panel.OnClosed(func() {
		if a.panel == panel {
			a.panel = nil
			a.stopTrayPanelTick()
		}
	})
	a.startTrayPanelTick(panel)
}

// startTrayPanelTick 打开期间每秒刷新计数快照(审批倒计时/
// 运行计数跟上);关面板即停,不常驻烧帧。
func (a *trayApp) startTrayPanelTick(panel *mygo.Window) {
	a.stopTrayPanelTick()
	stop := make(chan struct{})
	a.panelTickStop = stop
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				mygo.RunOnMain(func() {
					if a.panel == panel {
						panel.Invalidate()
					}
				})
			}
		}
	}()
}

func (a *trayApp) stopTrayPanelTick() {
	if a.panelTickStop != nil {
		close(a.panelTickStop)
		a.panelTickStop = nil
	}
}

func (a *trayApp) dismissTrayPanel() {
	if a == nil || a.panel == nil {
		return
	}
	panel := a.panel
	a.panel = nil
	a.stopTrayPanelTick()
	if !panel.IsDestroyed() {
		panel.Close()
	}
}

// showMainWindow 把窗口从托盘/任务栏带回来。隐藏窗口时进程仍活着，
// 定时任务、运行中的回答和插件都保持原状态。
func (a *trayApp) showMainWindow() {
	if a == nil || a.win == nil || a.win.IsDestroyed() {
		return
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	a.win.Focus()
	a.win.Invalidate()
}

func (a *trayApp) hideMainWindowToTray() {
	if a == nil || a.win == nil || a.tray == nil {
		return
	}
	a.win.Hide()
}

// trayTargetBotID 是托盘新建对话的目标机器人:当前对话的机器人,
// 没有时取第一个;菜单文案与实际新建共用同一判定。
func (a *trayApp) trayTargetBotID() int {
	if a == nil || a.state == nil {
		return 0
	}
	botID := 0
	if s := a.state.Current(); s != nil {
		botID = s.BotID
	}
	if a.state.BotByID(botID) == nil {
		botID = 0
		if len(a.state.Bots) > 0 && a.state.Bots[0] != nil {
			botID = a.state.Bots[0].ID
		}
	}
	return botID
}

// newConversationMode 按托盘双模式按钮的定性给目标机器人开
// 新会话:机器人无主会话时 NewSideSessionMode 先建主会话再
// 开旁聊(与宿主口径一致,定性在点之前已明示)。没有机器人
// 就把窗口带到引导页。
func (a *trayApp) newConversationMode(mode string) {
	if a == nil || a.state == nil {
		return
	}
	botID := a.trayTargetBotID()
	if botID != 0 {
		if s, err := a.state.NewSideSessionMode(botID, mode); err == nil {
			if a.view != nil {
				a.view.SelectConversation(s.ID)
			}
			a.refreshTrayMenu()
		} else {
			log.Printf("托盘新建对话失败: %v", err)
		}
	}
	a.showMainWindow()
}

// openTrayTasks/openTrayQueue 打开主窗口并定位任务页/队列弹窗。
func (a *trayApp) openTrayTasks() {
	if a.view != nil {
		a.view.OpenTaskPage()
	}
	a.showMainWindow()
}

func (a *trayApp) openTrayQueue() {
	if a.view != nil {
		a.view.OpenQueueModal()
	}
	a.showMainWindow()
}

func (a *trayApp) selectConversation(id int) {
	if a == nil || a.state == nil || a.state.SessionByID(id) == nil {
		return
	}
	if a.view != nil {
		a.view.SelectConversation(id)
	} else {
		a.state.SelectSession(id)
	}
	a.refreshTrayMenu()
	a.showMainWindow()
}

func (a *trayApp) quit() {
	if a == nil {
		return
	}
	if a.trayQuit != nil {
		a.trayQuit()
		return
	}
	mygo.App.Quit()
}

// quitStarted/quitCanceled 维护「正在真正退出」这一跨窗口状态。显式退出
// 时设置窗不得再以未保存草稿拦下 Quit：MyGo 已先关闭了主窗，再取消退出会
// 留下一个没有主窗/托盘入口的脏设置窗。退出被其它监听者取消时必须复位，
// 否则此后主窗关闭按钮会误以为仍在退出而直接销毁主窗。
func (a *trayApp) quitStarted() { a.quitting = true }
func (a *trayApp) quitCanceled() {
	a.quitting = false
}

// shouldInterceptSettingsClose 决定设置窗的原生关闭是否弹「放弃未保存」。
// 用户点 X/Esc 时脏草稿要确认；应用级退出统一放行，未保存草稿不落盘。
func (a *trayApp) shouldInterceptSettingsClose(sv *ui.UI) bool {
	if a == nil || a.quitting || sv == nil {
		return false
	}
	return sv.InterceptSettingsWindowClose()
}

func trayVersionLabel() string {
	if app.Version == "" || app.Version == "dev" {
		return "开发版"
	}
	return "v" + app.Version
}
