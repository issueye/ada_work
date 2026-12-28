package ui_test

// 全局快捷键:搜索、新建会话与设置只在没有弹窗时生效,且侧栏收起时也能用。

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func hotkey(t *testing.T, spec string) (mygoui.Modifiers, mygoui.Key) {
	t.Helper()
	mods, key, ok := ui.HotkeyBinding(spec, ui.HotkeyAuto)
	if !ok {
		t.Fatalf("快捷键 %q 解析失败", spec)
	}
	return mods, key
}

// TestShortcutSearchFocusesAndEscapeClears 守住常显侧栏搜索与快捷键的协作：
// 搜索框默认就在侧栏里；Ctrl/⌘+K 把键盘焦点送到搜索框，可以直接输入；
// Esc 清空搜索词，但不再把常显输入框藏起来。
func TestShortcutSearchFocusesAndEscapeClears(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 700)
	tt.Frame()
	if _, ok := tt.Access("搜索对话"); !ok {
		t.Fatal("侧栏搜索框应常显，默认就能看到")
	}
	mods, key := hotkey(t, "mod+k")
	tt.Key(mods, key)
	tt.Frame()
	if !tt.Focused("搜索对话") {
		t.Fatal("Ctrl/⌘+K 应把键盘焦点交给常显的搜索框")
	}
	tt.Type("登录")
	tt.Frame()
	tt.Frame()
	info, ok := tt.Access("搜索对话")
	if !ok || info.Value != "登录" {
		t.Fatalf("聚焦后应能直接输入搜索词: ok=%v value=%q", ok, info.Value)
	}
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Frame()
	info, ok = tt.Access("搜索对话")
	if !ok || info.Value != "" {
		t.Fatalf("Esc 应清空搜索词但保留常显搜索框: ok=%v value=%q", ok, info.Value)
	}
	// 手动收起侧栏后，快捷键应重新展开侧栏并把焦点送回搜索框。
	if err := tt.Click("收起侧栏"); err != nil {
		t.Fatalf("收起侧栏失败: %v", err)
	}
	tt.Frame()
	tt.Key(mods, key)
	tt.Frame()
	if !tt.Focused("搜索对话") {
		t.Fatal("侧栏收起时 Ctrl/⌘+K 应先展开侧栏，再聚焦搜索框")
	}
}

// TestShortcutNewSession 守住 Ctrl/⌘+N 给当前对话的机器人新开会话。
func TestShortcutNewSession(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 700)
	tt.Frame()
	before := len(a.Sessions)
	mods, key := hotkey(t, "mod+n")
	tt.Key(mods, key)
	tt.Frame()
	if len(a.Sessions) != before+1 {
		t.Fatalf("新建会话后应有 %d 条会话,实际 %d", before+1, len(a.Sessions))
	}
	if a.Current() == nil || a.Current().BotID != 1 {
		t.Fatalf("新会话应属于机器人 1: %+v", a.Current())
	}
}

// TestShortcutSettings 守住 Ctrl/⌘+, 打开常规设置。
func TestShortcutSettings(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 700)
	tt.Frame()
	mods, key := hotkey(t, "mod+comma")
	tt.Key(mods, key)
	tt.Frame()
	if _, ok := tt.Find("设置"); !ok {
		t.Fatal("Ctrl/⌘+, 应打开设置页")
	}
}
