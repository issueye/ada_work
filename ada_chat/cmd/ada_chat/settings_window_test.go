package main

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// TestQuitAllowsDirtySettingsWindowToClose 守住显式退出与设置脏关闭的边界：
// 普通 X 关闭仍应弹「放弃未保存」；应用级退出开始后必须直接放行，避免主窗
// 先销毁后设置窗又否决 Quit 留下孤儿窗；退出若被其它监听者取消防护要复位。
func TestQuitAllowsDirtySettingsWindowToClose(t *testing.T) {
	st, _, _ := trayTestState(t)
	desk := &trayApp{state: st}
	sv := ui.NewSettingsWindow(st)
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	if desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("干净设置窗不应拦截退出/关闭")
	}
	savedTheme := st.Prefs.Theme
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("打开外观分类失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("制造未保存外观修改失败: %v", err)
	}
	tt.Frame()
	if !desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("普通窗口 X 关闭遇到脏草稿应被拦截确认")
	}
	desk.quitStarted()
	if desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("应用级退出进行中不得被设置窗拦截")
	}
	desk.quitCanceled()
	if !desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("退出取消后应复位 quitting，普通关闭仍需确认脏草稿")
	}
	if st.Prefs.Theme != savedTheme {
		t.Fatalf("脏草稿不应写回共享偏好: theme=%q want %q", st.Prefs.Theme, savedTheme)
	}
}
