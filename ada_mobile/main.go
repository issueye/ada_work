// A哒 移动端：用 MyGo + MyGoui(UIArc) 写的原生手机客户端，通过 ada rpc -listen
// 连接电脑上的 ada agent。没有 WebView、没有 JavaScript 运行时，Android/iOS/桌面
// 预览共用同一份 Go 界面代码。
package main

import (
	"log"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans" // mygo 自带字符串中文目录,缺了编辑菜单回退英文
	"github.com/egoist/mygo/ui"

	"ada_mobile/internal/resident"
	"ada_mobile/internal/tts"
	"ada_mobile/internal/voice"
)

func main() {
	mygo.App.SetLocale("zh-Hans")
	a := newApp()
	// 通知点击回到对应会话；后台常驻由连接策略申请/释放（Android 使用持久前台服务）。
	a.notifier = newMyGoMessageNotifier(func(sessionID string) {
		a.postRun(func() { a.openSession(sessionID) })
	})
	// 语音输入：Android/iOS 原生识别，桌面预览 Available 为 false 自动隐藏入口。
	a.dictation = voice.New()
	// 语音输出：Go 侧调用在线 TTS（Edge/DeepSeek/阶跃/腾讯云/OpenAI 兼容），
	// 原生插件 ada_tts 负责 MediaPlayer 播放；桌面预览隐藏朗读入口。
	a.ttsSvc = tts.New()
	a.resident = resident.New(
		"A哒正在后台保持连接",
		"保持与桌面的连接，接收完成提示并自动重连；点击返回应用",
		"A哒：保持与桌面的连接，接收完成提示并自动重连",
	)
	// Android 只允许从可见应用启动前台服务，因此每次回到前台都重新确认一次。
	mygo.App.OnDidBecomeActive(a.onForeground)
	// 退后台后到达的审批/提问改走系统通知，并把草稿落盘防回收丢失。
	mygo.App.OnDidResignActive(func() { a.postRun(a.onBackground) })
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
