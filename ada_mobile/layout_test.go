package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestMobileBottomTabsPinnedWhileScrolling 守住「头部 / 中间滚动内容 / 底部导航」
// 的传统移动端布局：长页面滚到底后，对话 / 能力 / 我的三个按钮仍在原位，不能被
// 中间内容顶出窗口。
func TestMobileBottomTabsPinnedWhileScrolling(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "会话一"})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("我的"); err != nil {
		t.Fatalf("打开我的页失败: %v", err)
	}
	waitTextUI(t, tt, "保存并连接")
	saveBefore, ok := tt.AccessByRole(ui.RoleButton, "保存并连接")
	if !ok {
		t.Fatal("我的页应有保存并连接按钮")
	}

	before := map[string]ui.Rect{}
	for _, name := range []string{"对话", "能力", "我的"} {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("底部导航缺少按钮 %q", name)
		}
		if info.Bounds.Y < 760 || info.Bounds.Y+info.Bounds.H > 844 {
			t.Fatalf("按钮 %q 不在窗口底部: %+v", name, info.Bounds)
		}
		before[name] = info.Bounds
	}

	// 滚到长页面底部，确认中间内容确实发生了滚动。
	for i := 0; i < 4; i++ {
		tt.Scroll(ui.Point{X: 195, Y: 500}, 0, 180)
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}
	waitTextUI(t, tt, "A哒移动端 0.3.0")
	saveAfter, ok := tt.AccessByRole(ui.RoleButton, "保存并连接")
	if ok && saveAfter.Bounds.Y >= saveBefore.Bounds.Y {
		t.Fatalf("页面内容应已向上滚动: before=%+v after=%+v", saveBefore.Bounds, saveAfter.Bounds)
	}
	for _, name := range []string{"对话", "能力", "我的"} {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("滚动后底部导航按钮 %q 消失", name)
		}
		if info.Bounds != before[name] {
			t.Fatalf("滚动后按钮 %q 应固定在底部: before=%+v after=%+v", name, before[name], info.Bounds)
		}
	}
}
