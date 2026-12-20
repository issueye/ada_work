package ui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

// diskPluginApp 造一个带磁盘 UI 插件的真实宿主；dispatch 与正式窗口一样只入队，
// 由测试在点击后模拟主循环排空队列。
func diskPluginApp(t *testing.T, id, entry, manifest, source string) (*app.App, *plugins.Host, *mui.Tester, *[]func()) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "通用助手", State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	if _, err := a.SetPluginEnabled(id, false); err != nil {
		t.Fatalf("准备停用状态失败: %v", err)
	}
	queued := []func(){}
	dispatch := func(fn func()) { queued = append(queued, fn) }
	a.SetDispatch(dispatch)

	// 插件宿主的内部请求需要及时处理；被复现的异步竞态只在 App 的状态派发上。
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	dir := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if source != "" {
		if err := os.WriteFile(filepath.Join(dir, entry+".tsx"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := h.LoadDir(dir); err != nil || got != "" {
		t.Fatalf("用户停用的插件应在启动时跳过并记住来源: id=%q err=%v", got, err)
	}
	u := ui.New(a)
	u.SetPlugins(h)
	// 磁盘插件排在全部内置桌面插件之后，窗口给足高度让底部的启用按钮可见。
	tt := mui.NewTester(u.Root, 1180, 1200)
	tt.Frame()
	openPluginListPage(t, tt)
	return a, h, tt, &queued
}

func drainUIQueue(queued *[]func()) {
	for len(*queued) > 0 {
		fn := (*queued)[0]
		*queued = (*queued)[1:]
		fn()
	}
}

// TestPluginListEnableKeepsRowAndLoads 守住用户报告的「点启用后插件消失」：
// 停用的磁盘插件点击启用后应立刻装载，行保留且不再是已停用，重启也仍启用。
func TestPluginListEnableKeepsRowAndLoads(t *testing.T) {
	const manifest = `{
  "id": "token-weather", "name": "Token 天气", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 1, "dir": ".", "entry": "TokenWeather", "components": ["TokenWeather"],
         "slots": [{"slot": "panel.right", "component": "TokenWeather"}], "capabilities": []}
}`
	const source = "export const template = (<Text>晴</Text>)\n"
	a, h, tt, queued := diskPluginApp(t, "token-weather", "TokenWeather", manifest, source)
	if !tt.HasText("#token-weather") || countText(tt, "已停用") == 0 {
		t.Fatalf("停用的插件应保留在列表里\n文本: %v", tt.Texts())
	}
	if err := tt.Click("启用"); err != nil {
		t.Fatalf("点启用失败: %v", err)
	}
	drainUIQueue(queued)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if !a.PluginEnabled("token-weather") {
		t.Fatal("点击启用后状态仍是停用")
	}
	loaded := false
	for _, p := range h.Plugins() {
		if p.ID == "token-weather" {
			loaded = true
		}
	}
	if !loaded {
		t.Fatalf("点击启用后未装载: plugins=%v pending=%d", h.Plugins(), len(*queued))
	}
	if !tt.HasText("#token-weather") || countText(tt, "已停用") != 0 {
		t.Fatalf("启用后插件行应保留且不再标已停用\n文本: %v", tt.Texts())
	}
	if b := app.New(); !b.PluginEnabled("token-weather") {
		t.Fatalf("启用状态未落盘，重启后又被停用: %v", b.DisabledPluginIDs())
	}
}

// TestPluginListEnableFailureRollsBackAndKeepsRow 守住重载失败的可恢复性：
// 插件没装载成功时不能把停用意图丢掉，否则行消失、用户既看不到失败也无法重试。
func TestPluginListEnableFailureRollsBackAndKeepsRow(t *testing.T) {
	const manifest = `{
  "id": "broken-token", "name": "损坏的 Token 插件", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 1, "dir": ".", "entry": "Broken", "components": ["Broken"],
         "slots": [{"slot": "panel.right", "component": "Broken"}], "capabilities": []}
}`
	a, h, tt, queued := diskPluginApp(t, "broken-token", "Broken", manifest, "")
	if err := tt.Click("启用"); err != nil {
		t.Fatalf("点启用失败: %v", err)
	}
	drainUIQueue(queued)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if a.PluginEnabled("broken-token") {
		t.Fatal("重载失败后仍保存为启用，重启也不会恢复")
	}
	for _, p := range h.Plugins() {
		if p.ID == "broken-token" {
			t.Fatal("损坏插件不应装载成功")
		}
	}
	if !tt.HasText("#broken-token") || countText(tt, "已停用") == 0 {
		t.Fatalf("重载失败后应保留停用行供重试\n文本: %v", tt.Texts())
	}
	if !tt.HasText("启用失败") {
		t.Fatalf("应向用户提示启用失败\n文本: %v", tt.Texts())
	}
}
