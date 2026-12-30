package ui_test

// 插件页 UED 批3布局:五整页宽/窄/深色无头截图(ADA_CHAT_SHOT_DIR
// 落盘,改前改后同名对照)+浮卡窄窗展开几何不溢出。

import (
	"fmt"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func TestPluginPagesLayoutShots(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	pages := []struct{ id, title string }{
		{"mcp-client", "MCP 服务器"},
		{"schedule-helper", "定时任务"},
		{"index-panel", "项目索引"},
		{"process-manager", "进程管理"},
		{"rpc-link", "RPC 连接"},
	}
	for _, p := range pages {
		tt := hostui.NewTester(u.Root(), 1440, 900)
		tt.Frame()
		if !h.OpenPage(p.id) {
			t.Fatalf("%s 应能占用 page.main", p.id)
		}
		waitText(t, tt, p.title)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		shot(t, tt, "plugin-ued-"+p.id+"-wide.png")
		tt.Resize(640, 900)
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		shot(t, tt, "plugin-ued-"+p.id+"-narrow.png")
		h.ClosePage()
		tt.Frame()
	}
	a.Prefs.Theme = "dark"
	for _, p := range pages {
		tt := hostui.NewTester(u.Root(), 1440, 900)
		tt.Frame()
		if !h.OpenPage(p.id) {
			t.Fatalf("%s 深色应能占用 page.main", p.id)
		}
		waitText(t, tt, p.title)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		shot(t, tt, "plugin-ued-"+p.id+"-dark.png")
		h.ClosePage()
		tt.Frame()
	}
	a.Prefs.Theme = ""
}

// TestPluginFloatNarrowNoOverflow 守住浮卡窄窗几何:700/500/360
// 三档展开任务卡,浮列右缘不越窗口右缘(批3前 FloatW 按整窗算、
// 定位在 56px 图标轨右侧,展开恒溢出约 40px)。
func TestPluginFloatNarrowNoOverflow(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Todo = &app.Todo{Title: "重建登录页", Steps: []app.TodoStep{
		{Content: "读代码并确认一处很长的步骤说明文字不要被裁掉", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	}}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	for _, w := range []int{700, 500, 360} {
		tt := hostui.NewTester(u.Root(), w, 820)
		tt.Frame()
		settleOverlay(tt)
		waitText(t, tt, "任务")
		if err := tt.Click("展开任务卡"); err != nil {
			t.Fatalf("%d 宽展开任务卡失败: %v", w, err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		shot(t, tt, fmt.Sprintf("plugin-ued-float-%d.png", w))
		ac, ok := tt.Access("收缩任务卡")
		if !ok {
			t.Fatalf("%d 宽展开后应有任务卡头: %v", w, tt.Texts())
		}
		if ac.Bounds.X+ac.Bounds.W > float32(w)+1 {
			t.Fatalf("%d 宽浮卡右缘溢出窗口: %+v", w, ac.Bounds)
		}
		if err := tt.Click("收缩任务卡"); err != nil {
			t.Fatalf("%d 宽收缩任务卡失败: %v", w, err)
		}
		tt.Frame()
	}
}

// TestPluginWindowLayoutShots 守住 computer-use 单树自动布局:
// 宽窗右栏三段同显,resize 到 720 自动切底部页签(只显当前页签段,
// 页签条出现);PTY 窄窗标签/芯片行换行不溢出。截图同目录落盘。
func TestPluginWindowLayoutShots(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	v := ui.NewPluginWindow(a, "computer-use")
	v.SetPlugins(h)
	h.Publish(a)
	tt := hostui.NewTester(v.Root(), 1060, 720)
	tt.Frame()
	_ = h.Open("computer-use")
	h.NotifyWindowSize("computer-use", 1060, 720)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"应用与窗口", "操作记录", "脚本（高级）"} {
		if !tt.HasText(want) {
			t.Fatalf("宽窗右栏应同显三段,缺 %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "plugin-ued-computer-use-wide.png")
	tt.Resize(720, 720)
	h.NotifyWindowSize("computer-use", 720, 720)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("应用与窗口") || !tt.HasText("脚本") {
		t.Fatalf("窄窗应出现底部页签: %v", tt.Texts())
	}
	if tt.HasText("脚本（高级）") {
		t.Fatalf("窄窗不应再画右栏脚本折叠头: %v", tt.Texts())
	}
	shot(t, tt, "plugin-ued-computer-use-narrow.png")
	// 切到脚本页签:脚本段出现(单树 Show 切换,非复制段)。
	if err := tt.Click("脚本"); err != nil {
		t.Fatalf("点脚本页签失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("运行脚本") {
		t.Fatalf("脚本页签应显脚本段: %v", tt.Texts())
	}
}
