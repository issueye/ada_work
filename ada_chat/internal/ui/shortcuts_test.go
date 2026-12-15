package ui_test

// 全局快捷键:搜索、新建会话与设置只在没有弹窗时生效,且侧栏收起时也能用。

import (
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func hotkey(t *testing.T, spec string) (mui.Modifiers, mui.Key) {
	t.Helper()
	mods, key, ok := display.HotkeyBinding(spec, display.HotkeyAuto)
	if !ok {
		t.Fatalf("快捷键 %q 解析失败", spec)
	}
	return mods, key
}

// TestShortcutSearchOpensAndEscapeCloses 守住 Ctrl/⌘+K:打开侧栏搜索框,Esc 收起。
func TestShortcutSearchOpensAndEscapeCloses(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1000, 700)
	tt.Frame()
	if _, ok := tt.Find("搜索对话"); ok {
		t.Fatal("默认不应展开搜索框")
	}
	mods, key := hotkey(t, "mod+k")
	tt.Key(mods, key)
	tt.Frame()
	if _, ok := tt.Find("搜索对话"); !ok {
		t.Fatal("Ctrl/⌘+K 应打开搜索框")
	}
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("搜索对话"); ok {
		t.Fatal("Esc 应收起搜索框")
	}
}

// TestShortcutNewSession 守住 Ctrl/⌘+N 给当前对话的机器人新开会话。
func TestShortcutNewSession(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1000, 700)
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
	tt := mui.NewTester(u.Root, 1000, 700)
	tt.Frame()
	mods, key := hotkey(t, "mod+comma")
	tt.Key(mods, key)
	tt.Frame()
	if _, ok := tt.Find("设置"); !ok {
		t.Fatal("Ctrl/⌘+, 应打开设置弹窗")
	}
}
