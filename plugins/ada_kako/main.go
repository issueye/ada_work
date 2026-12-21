// ada_kako 的独立桌面入口：自己的原生窗口里只承载 ada_kako 控制台 UI
// （目前复用 ada_chat 的 window.main 视图/插件宿主，后续实现继续迁到这里）。
package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func pluginRoots() []string {
	if p := strings.TrimSpace(os.Getenv("ADA_KAKO_PLUGINS")); p != "" {
		return filepath.SplitList(p)
	}
	var out []string
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), "..", "plugins"))
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, "..", "..", "ada_go", "plugins"),
			filepath.Join(wd, "..", "..", "..", "ada_go", "plugins"))
	}
	return out
}

func main() {
	mygo.App.SetLocale("zh-Hans")
	a := app.New()
	var win *mygo.Window
	dispatch := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			fn()
		}
	}
	roots := pluginRoots()
	host, err := plugins.New(a, dispatch, roots...)
	if err != nil {
		log.Fatalf("ada_kako 插件宿主不可用: %v", err)
	}
	v := ui.NewPluginWindow(a, "pty-console")
	v.SetPlugins(host)
	if _, err := host.LoadRoots(roots...); err != nil {
		log.Printf("ada_kako 插件装载: %v", err)
	}
	host.Start()
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(ui.PluginWindowOptions(v, "ada_kako", "ada-kako"))
		v.SetWindow(win)
		if err := win.SetIcon(ui.AppIcon()); err != nil {
			log.Printf("ada_kako 窗口图标: %v", err)
		}
		v.SetDispatch(func(fn func()) {
			if win != nil && !win.IsDestroyed() {
				win.Update(fn)
			}
		})
		win.OnClosed(func() { host.Stop() })
		win.Show()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
