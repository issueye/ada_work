// 插件宿主示例:宿主自己的原生窗口 + 插件槽位内容。
//
// 运行:go run ./examples/plugin-host
//
// 演示的最小闭环:
//   - 宿主用 mygo 画自己的界面(这里是一个极简的侧栏 + 动作区);
//   - 插件(examples/plugins/hello)只声明 slot + component,不决定位置与主题;
//   - 宿主把槽位交给 backend/embed 的 Draw 画进自己的 ui.Context;
//   - 插件能力白名单(host.greet)、事件前缀(plugin.hello.command)与主题令牌。
//
// 真实宿主(ada_chat)的接入方式见 docs/plugins.md。
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/backend/embed"
	"github.com/issueye/ada_t/plugin"
)

// themeTokens 模拟宿主的 Lobe MyGo / 设计令牌;插件用 ctx.theme() 读取。
var themeTokens = map[string]any{
	"bg":     "#10151d",
	"panel":  "#1d2430",
	"fg":     "#e8eef7",
	"muted":  "#9fb0c3",
	"accent": "#2f6fed",
	"radius": 8,
}

func main() {
	root := repoRoot()
	app, b, err := newHost(root)
	if err != nil {
		log.Fatalf("装配宿主失败: %v", err)
	}
	defer func() { _ = app.Stop() }()

	// App.Run 占后台(embed.Run 阻塞到 Stop);原生窗口占主线程
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run() }()

	mygo.App.WhenReady(func() {
		_ = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Ada 插件宿主",
			Width:           860,
			Height:          560,
			BackgroundColor: "#10151d",
			Content:         ui.View(hostView(app, b)),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatalf("窗口失败: %v", err)
	}
	// 窗口关闭 → 停止 JS 世界
	_ = app.Stop()
	if err := <-runErr; err != nil {
		log.Printf("运行时退出: %v", err)
	}
}

// newHost 装配宿主:编译宿主包、创建 embed 后端、注册插槽、装载示例插件。
// 单独抽出来便于无显示器测试(main_test.go)。
func newHost(root string) (*adat.App, *embed.Backend, error) {
	hostPkg, err := adat.CompileDir(filepath.Join(root, "examples/plugin-host/host"), "")
	if err != nil {
		return nil, nil, fmt.Errorf("编译宿主组件: %w", err)
	}
	b := embed.New(embed.Options{Theme: themeTokens})
	app, err := adat.NewApp(hostPkg, adat.AppOptions{
		Backend:  b,
		SlotMode: true, // 装载插件时按贡献自动挂载槽位视图
		Theme:    themeTokens,
		Logf:     func(f string, a ...any) { log.Printf("[js] "+f, a...) },
	})
	if err != nil {
		return nil, nil, fmt.Errorf("创建应用: %w", err)
	}
	if err := app.ExposeHost("host", "greet", func() string { return "你好,我是宿主" }); err != nil {
		return nil, nil, fmt.Errorf("ExposeHost: %w", err)
	}
	app.OnPluginEvent(func(pluginID, event string, payload any) {
		fmt.Printf("[plugin:%s] %s %v\n", pluginID, event, payload)
	})
	for _, s := range []string{
		plugin.SlotSidebarItem,
		plugin.SlotComposerAction,
		plugin.SlotChatHeader,
		plugin.SlotCommand,
	} {
		if err := app.RegisterSlot(s); err != nil {
			return nil, nil, fmt.Errorf("RegisterSlot(%s): %w", s, err)
		}
	}
	info, err := app.LoadPluginDir(filepath.Join(root, "examples/plugins/hello"))
	if err != nil {
		return nil, nil, fmt.Errorf("装载插件: %w", err)
	}
	log.Printf("已装载插件 %s v%s,槽位贡献 %d 个", info.ID, info.Version, len(info.Slots))
	return app, b, nil
}

// hostView 是宿主的原生界面:左边侧栏、右边动作区,插件内容由 embed View 挂进去。
// retained:view 只跑一次,槽位内容之后靠 Apply 自动更新。
func hostView(app *adat.App, b *embed.Backend) func() {
	return func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10), s.Padding(10),
			s.Background(s.Hex("#10151d"))).Children(func() {
			ui.Text("Ada 插件宿主").Style(s.FontWeight(s.Bold), s.FontSize(18),
				s.TextColor(s.Hex("#e8eef7")))
			ui.Row().Style(s.Gap(10), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(240), s.Gap(8), s.Padding(8),
					s.Background(s.Hex("#1d2430")), s.Radius(8)).Children(func() {
					ui.Text("会话").Style(s.FontWeight(s.Bold), s.TextColor(s.Hex("#9fb0c3")))
					drawSlot(app, b, plugin.SlotSidebarItem)
				})
				ui.Column().Style(s.Grow(1), s.Gap(10), s.Padding(8)).Children(func() {
					ui.Text("插件动作 · composer.action").Style(s.TextColor(s.Hex("#9fb0c3")))
					drawSlot(app, b, plugin.SlotComposerAction)
					ui.Text("事件与能力:插件只能调 plugin.json 里声明的 host.*").
						Style(s.TextColor(s.Hex("#828c9b")))
				})
			})
		})
	}
}

// drawSlot 按宿主决定的位置/顺序挂一个槽位里的全部插件视图。
// 示例里插件在窗口打开前已装载,视图列表挂载时即定;真实宿主
// 用 signal + ui.For 跟随槽位视图增删(见 docs/plugins.md)。
func drawSlot(app *adat.App, b *embed.Backend, slot string) {
	views := app.SlotViews(slot)
	if len(views) == 0 {
		ui.Text("(空槽位 " + slot + ")").Style(s.TextColor(s.Hex("#788291")))
		return
	}
	for _, v := range views {
		b.View(v.ID)
	}
}

// repoRoot 向上查找 go.mod,让示例与测试都能从任意工作目录定位仓库根。
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}
