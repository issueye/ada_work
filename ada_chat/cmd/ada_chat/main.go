package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	"ada_chat/internal/bot"
	"ada_chat/internal/design"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func main() {
	mygo.App.SetLocale("zh-Hans")
	// 宿主日志落盘:GUI 子系统没有控制台,log 默认写 stderr 等于写进虚空;
	// 落到 <配置目录>/logs/ada_chat.log 之后,「启动失败/插件装载失败」才有据可查。
	// 控制台版本仍同时输出 stderr,方便开发时直接看。
	if closeLog := setupHostLog(); closeLog != nil {
		defer closeLog()
	}

	// 编排的共享记忆/任务应用是单写者；第二个宿主会把状态写乱。
	lock, err := app.AcquireInstanceLock()
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Release()

	// 皮肤包是纯声明式数据：先装载内置 Bowel 兼容包，再尝试登记用户放入
	// <配置目录>/skins 的额外包；坏包只记日志，不影响默认 Onevra 外观。
	if dir, err := app.SkinsDir(); err == nil {
		for _, finding := range design.LoadUserSkins(dir) {
			log.Printf("皮肤包未载入: %v", finding)
		}
	}

	state := app.New()
	// 启动时把状态文件位置与恢复出的数量写进日志:重新打包/换包后如果机器人不见了,
	// 第一眼能看出是「读错了文件」还是「文件真的空了」。
	if path, err := app.StateFilePath(); err == nil {
		log.Printf("状态文件: %s(机器人 %d / 会话 %d)", path, len(state.Bots), len(state.Sessions))
	}
	supervisor, err := bot.NewSupervisor(state)
	if err != nil {
		log.Printf("机器人进程管理不可用: %v", err)
	} else {
		state.SetEngine(supervisor)
	}
	view := ui.New(state)
	desk := &trayApp{state: state, view: view}
	view.SetOpenSettingsWindow(desk.openSettingsWindow)
	view.SetSharedPrefsChanged(func() {
		if desk.settingsWin != nil && !desk.settingsWin.IsDestroyed() {
			desk.settingsWin.Invalidate()
		}
	})
	// 真正退出的开始（托盘的「退出」、Cmd+Q、系统结束会话）先置位；
	// 用户点窗口关闭按钮时 OnClose 才能分辨「关到托盘」和「退出」。
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { desk.quitStarted() })
	mygo.App.OnQuitCanceled(desk.quitCanceled)

	var win *mygo.Window
	dispatch := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
		// 插件树的 JS 回调只安排了主窗口的 Update；独立插件窗口同样要收到一帧
		// 重绘，否则点击/输出更新后会停在上一次画面。
		desk.invalidatePluginWindows()
	}
	state.SetDispatch(dispatch)
	view.SetDispatch(dispatch)

	// 定时任务循环:每 20 秒检查一次所有机器人工作区;窗口关闭时停。
	stopSchedules := state.StartScheduleLoop(20 * time.Second)
	// leader 后台监听:定期扫描运行中任务,把跑偏/停滞提醒推进 leader 会话。
	// 默认开启;设置页可在运行期保存并重载，环境变量 ADA_BOT_TASK_WATCH* 仍显式优先。
	state.StartWatchLoop(state.WatchConfig())
	// 技能定期自检:盘点回顾生成的技能;设置页可关闭、改周期或只报告。
	state.ReloadSkillAuditLoop(state.SkillAuditConfig())

	// 插件宿主(可选):没有插件时界面不变;单个插件失败只记日志。
	// 搜索根只解析一次:New 用它们读安装索引(index.json)决定信任来源,LoadRoots 用它们找插件。
	roots := pluginRoots(state)
	host, err := plugins.New(state, dispatch, roots...)
	if err != nil {
		log.Printf("插件宿主不可用: %v", err)
	} else {
		view.SetPlugins(host)
		// 重扫时现算搜索根:启动后新建机器人的私有插件目录
		// 也要能被动态发现(批 G3)。
		host.SetRootsProvider(func() []string { return pluginRoots(state) })
		view.SetOpenPluginWindow(desk.openPluginWindow)
		host.SetMainWindowHooks(
			func() { desk.showMainWindow() },
			func(open bool) bool { return desk.setPetPanelOpen(open) },
		)
		host.SetPetWindowSync(func() { desk.syncDesktopPetVisibility() })
		// sidecar 装配由注册表驱动(见 sidecar.go):定位 exe 后交给宿主。
		for _, spec := range sidecarSpecs {
			spec.Use(host, spec.executable())
		}
		host.SetProcessHooks(
			func() []plugins.ProcessInfo { return listManagedProcesses(supervisor, host) },
			func(id string) error { return stopManagedProcess(supervisor, host, id) },
		)
		if supervisor != nil {
			host.SetRPCLinkBackend(supervisor)
			supervisor.SetTerminalHost(host)
		}
		ids, loadErrs := host.LoadRoots(roots...)
		if len(ids) > 0 {
			log.Printf("插件: 已装载 %v", ids)
		}
		for _, e := range loadErrs {
			if plugins.IsConsentBlocked(e) {
				log.Printf("插件待同意未挂载: %v", e)
				continue
			}
			log.Printf("插件装载失败: %v", e)
		}
		host.Start()
	}

	mygo.App.WhenReady(func() {
		desk.loadPetPosition()
		win = mygo.NewWindow(ui.WindowOptions(view))
		view.SetWindow(win)
		desk.win = win
		if err := win.SetIcon(ui.AppIcon()); err != nil {
			log.Printf("设置窗口图标失败: %v", err)
		}
		win.OnClose(func(e *mygo.CloseEvent) {
			if !desk.quitting && desk.tray != nil {
				// 托盘还在时，关闭按钮把窗口藏进托盘；后台回答、定时任务和插件
				// 都继续运行。真正退出走托盘面板的「退出」或 App.Quit。
				e.PreventDefault()
				desk.hideMainWindowToTray()
			}
		})
		// 最小化只确保宠物仍显示；应用启动即由 syncDesktopPetVisibility 显示，
		// 还原/切回主窗不再收起宠物。
		win.OnMinimize(func() { desk.showDesktopPet() })
		desk.startTray()
		desk.syncDesktopPetVisibility()
	})
	runErr := mygo.App.Run()
	desk.stopTray()
	stopSchedules()
	state.StopWatchLoop()
	state.StopSkillAuditLoop()
	if host != nil {
		host.Stop()
	}
	if supervisor != nil {
		_ = supervisor.Close()
	}
	// 关窗时把机器人/对话状态落盘，下一轮启动从这里恢复。
	_ = state.SaveState()
	if runErr != nil {
		log.Fatal(runErr)
	}
}

// setupHostLog 把标准库日志同时写到 <配置目录>/logs/ada_chat.log 与 stderr。
//
// 返回关闭函数;日志目录都建不出来时退回只写 stderr(不因为日志把应用弄挂)。
// 每次启动前先按大小滚动一次,避免长期运行把单个文件写爆。
func setupHostLog() func() {
	path, err := app.HostLogPath()
	if err != nil {
		log.Printf("日志目录不可用,只写 stderr: %v", err)
		return nil
	}
	if err := app.RotateLog(path, app.LogMaxBytes, app.LogKeepFiles); err != nil {
		log.Printf("滚动日志失败: %v", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("打开日志文件失败,只写 stderr: %v", err)
		return nil
	}
	log.SetOutput(io.MultiWriter(f, os.Stderr))
	log.SetFlags(log.LstdFlags)
	log.Printf("===== 宿主启动,日志: %s =====", path)
	return func() { _ = f.Close() }
}

// pluginRoots 返回插件搜索目录:ADA_CHAT_PLUGINS(可多个,按系统分隔符)、
// ADA_CHAT_INSTALL_ROOT 或包内 data/plugins(生产安装根)、配置目录下的 plugins,
// 当前目录/可执行文件旁的 plugins(本地开发),以及插件等级的四层目录中
// 用户自建的三层(机器人家目录/编排共享/全局)。
//
// 为什么等级目录也要扫:plugin_scaffold 生成的 fullstack/ui 插件落在
// 这三层,agent 侧按等级装配,桌面侧不扫则面板永远不出现——生成物
// 「可直接装配」就只剩一半。项目层(workspace)不扫:它跟随仓库,
// 克隆一个仓库不该让其中的 UI 代码自动进桌面;顺序上等级目录排在
// 安装根之后(先到先得,内置不被影子),三层内机器人>编排>全局,
// 与 agent 侧同信任层优先级一致。
func pluginRoots(state *app.App) []string {
	var roots []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		roots = append(roots, p)
	}
	if p := strings.TrimSpace(os.Getenv("ADA_CHAT_PLUGINS")); p != "" {
		for _, one := range filepath.SplitList(p) {
			add(one)
		}
	}
	if p := strings.TrimSpace(os.Getenv("ADA_CHAT_INSTALL_ROOT")); p != "" {
		add(p)
	} else if exe, err := os.Executable(); err == nil {
		add(filepath.Join(filepath.Dir(exe), "..", "data", "plugins"))
	}
	if dir, err := os.UserConfigDir(); err == nil {
		add(filepath.Join(dir, "ada_chat", "plugins"))
	}
	if wd, err := os.Getwd(); err == nil {
		add(filepath.Join(wd, "plugins"))
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Join(filepath.Dir(exe), "plugins"))
	}
	if state != nil {
		for _, b := range state.Bots {
			if b != nil {
				add(state.BotPluginsDir(b.ID))
			}
		}
		for _, b := range state.Bots {
			if b != nil && b.Orchestration != nil && b.Orchestration.SharePlugins {
				add(state.OrchPluginsDir(b.ID))
			}
		}
	}
	add(app.GlobalPluginsDir())
	return roots
}
