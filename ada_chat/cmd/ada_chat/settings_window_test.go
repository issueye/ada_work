package main

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// TestQuitAndWindowCloseNeverBlockOnStandaloneSettings 守住独立窗的新关闭语义：
// 没有全局待保存草稿，普通 X/Esc 与显式退出都直接放行；立即生效项已经
// 写盘，未点「保存」的单项文本由视图测试覆盖丢弃语义。退出取消仍会复位
// 宿主标记，不影响后续主窗「关闭转托盘」判断。
func TestQuitAndWindowCloseNeverBlockOnStandaloneSettings(t *testing.T) {
	st, _, _ := trayTestState(t)
	desk := &trayApp{state: st}
	sv := ui.NewSettingsWindow(st)
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	if desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("干净设置窗不应拦截退出/关闭")
	}
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("打开外观分类失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("立即切换深色失败: %v", err)
	}
	tt.Frame()
	if st.Prefs.Theme != "dark" {
		t.Fatalf("立即生效项应已写回共享偏好: theme=%q", st.Prefs.Theme)
	}
	if desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("独立窗没有全局待保存状态，普通关闭应直接放行")
	}
	desk.quitStarted()
	if !desk.quitting {
		t.Fatal("退出开始应置位")
	}
	if desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("应用级退出进行中不得被设置窗拦截")
	}
	desk.quitCanceled()
	if desk.quitting || desk.shouldInterceptSettingsClose(sv) {
		t.Fatal("退出取消后应复位 quitting，关闭仍直接放行")
	}
}
