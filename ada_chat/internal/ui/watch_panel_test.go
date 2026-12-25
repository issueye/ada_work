package ui_test

// 监听面板是内置 page.main 插件(watch-panel):每机器人开关、阈值、
// 干预阶梯与事件流经 host.watchPanel.* 读宿主快照。无头用例走真实
// 装载与宿主服务,宽/窄两档截图供人工核对不挤叠。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func TestWatchPanelPageRendersWideAndNarrow(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir()}}
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 2, BotID: 1, Title: "ftp 改 sftp", Updated: time.Now(),
		WatchEvents: []app.BotWatchEvent{
			{At: time.Now(), Level: "hint", Source: "快路", Reasons: []string{"explore-only"}, Text: "【监听提醒】已连续 12 个工具步只探索未写入"},
			{At: time.Now(), Level: "warning", Source: "慢路", Text: "【监听·warning】程序员:连续 16 步只探索未写入"},
		},
	})
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1000, 800)
	tt.Frame()
	if !h.OpenPage("watch-panel") {
		t.Fatal("监听面板应能占用 page.main")
	}
	tt.Frame()
	for _, want := range []string{
		"监听", "每机器人开关", "程序员", "监听开", "关闭监听",
		"信号阈值", "12 步", "干预阶梯", "paused",
		"监听事件", "快路", "慢路",
	} {
		waitUntil(t, tt, want)
	}
	shot(t, tt, "watch-panel.png")

	tt = mui.NewTester(u.Root, 640, 800)
	tt.Frame()
	for _, want := range []string{"监听", "每机器人开关", "信号阈值", "监听事件"} {
		waitUntil(t, tt, want)
	}
	shot(t, tt, "watch-panel-narrow.png")

	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("返回对话失败: %v", err)
	}
	tt.Frame()
	if h.PageOwner() != "" {
		t.Fatalf("返回后 page.main 应空闲，实际 %q", h.PageOwner())
	}
}
