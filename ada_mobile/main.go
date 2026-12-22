// A哒 移动端：用 MyGo + MyGoui(UIArc) 写的原生手机客户端，通过 ada rpc -listen
// 连接电脑上的 ada agent。没有 WebView、没有 JavaScript 运行时，Android/iOS/桌面
// 预览共用同一份 Go 界面代码。
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	a := newApp()
	mygo.App.WhenReady(func() {
		// 有保存过配置时启动后自动连接一次(在首帧之后由 UI 线程发起)。
		a.pendingAuto = a.loadConfig()
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "A哒",
			Width:     390,
			Height:    844,
			MinWidth:  340,
			MinHeight: 600,
			Content:   ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
