package ui

// UI v2 批2(布局/信息架构)守卫:会话弹窗几何;浮卡默认
// 收缩条;设置断点非死代码;窄窗 header 任务入口保留、
// 对话操作收进溢出菜单。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"
)

func TestPanelGeometryModal(t *testing.T) {
	// 会话弹窗几何:宽窗 880×760 定宽,窄窗 ≤760 全屏化。
	if w, h, narrow := panelGeometry(1600, 900); w != 880 || h != 760 || narrow {
		t.Fatalf("宽窗弹窗应 880x760: %v %v %v", w, h, narrow)
	}
	if w, h, narrow := panelGeometry(700, 900); w != 700 || h != 900 || !narrow {
		t.Fatalf("窄窗弹窗应全屏: %v %v %v", w, h, narrow)
	}
	if w, _, _ := panelGeometry(900, 900); w != 844 {
		t.Fatalf("中窗弹窗应留边距 844,实际 %v", w)
	}
}

func TestFloatCardDefaultCollapsed(t *testing.T) {
	if !taskCardCollapsed(nil) {
		t.Fatal("未设置应默认收缩")
	}
	expanded, collapsed := false, true
	if taskCardCollapsed(&expanded) {
		t.Fatal("显式展开应记住")
	}
	if !taskCardCollapsed(&collapsed) {
		t.Fatal("显式收缩应记住")
	}
}

func TestSettingsBreakpointReachable(t *testing.T) {
	// 窗口最小宽 640,断点必须高于它分类选择器才不是死
	// 代码;取窄窗设计宽 760。
	if settingsWideWidth != 760 || settingsWideWidth <= 640 {
		t.Fatalf("设置断点应 760 且 > 最小窗 640,实际 %v",
			settingsWideWidth)
	}
}

func TestHeaderNarrowOverflowMenu(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	u := New(a)
	tt := hostui.NewTester(u.Root(), 700, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if head := u.chatHeaderRetained.snap(); head == nil || !head.Narrow {
		t.Fatalf("700 窗 header 应窄窗形态: %+v", head)
	}
	// 看板已整删:header 与溢出菜单都不应再有看板入口。
	if _, ok := tt.Find("看板"); ok {
		t.Fatalf("看板已整删,不应再有入口: %v", tt.Texts())
	}
	if _, ok := tt.Find("任务"); !ok {
		t.Fatalf("窄窗任务入口应保留: %v", tt.Texts())
	}
	if err := tt.Click("对话操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("看板"); ok {
		t.Fatalf("溢出菜单不应含看板入口: %v", tt.Texts())
	}
}
