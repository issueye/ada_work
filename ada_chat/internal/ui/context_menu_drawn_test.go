package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/ui"
)

// TestContextMenuDrawnInWindow 守住右键菜单窗口内自绘
// (PopoverMenus,不用操作系统样式):菜单项是窗口内元素、
// 贴右键位置展开、Danger 项在内,Esc 关闭;菜单按钮同理。
// 截图经 ADA_CHAT_SHOT_DIR 落盘供人工核对样式与锚点。
func TestContextMenuDrawnInWindow(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()

	row, ok := tt.Find("你好")
	if !ok {
		t.Fatalf("找不到会话行,texts=%v", tt.Texts())
	}
	menuFrame(t, tt, "你好")
	item, ok := tt.Find("复制会话 ID")
	if !ok {
		t.Fatalf("自绘菜单缺少复制会话 ID,texts=%v", tt.Texts())
	}
	if !tt.HasText("移除") {
		t.Fatalf("自绘菜单缺少 Danger 项移除,texts=%v", tt.Texts())
	}
	t.Logf("会话行=%+v 菜单首项=%+v 系统菜单项=%v", row, item, tt.Menu())
	// 菜单贴右键行展开:首项在行附近,不漂到窗口别处。
	if item.X < 0 || item.X > row.X+row.W+80 || item.Y < row.Y-40 || item.Y > row.Y+row.H+120 {
		t.Fatalf("菜单首项 %+v 未贴会话行 %+v", item, row)
	}
	if err := tt.Hover("移除"); err != nil {
		t.Fatalf("悬停移除失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "context-menu-drawn.png")

	// Esc 关闭自绘菜单。
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if tt.HasText("复制会话 ID") {
		t.Fatalf("Esc 后菜单应关闭,texts=%v", tt.Texts())
	}

	// 菜单按钮(对话操作)同走自绘:点开后项在窗口内。
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("打开对话操作菜单失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("删除对话") {
		t.Fatalf("菜单按钮缺少删除对话,texts=%v", tt.Texts())
	}
	shot(t, tt, "menu-button-drawn.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()

	// 键盘导航:右键打开后 ↓ 高亮首项,Enter 选中(复制会话 ID)。
	menuFrame(t, tt, "你好")
	tt.Key(0, mygoui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "context-menu-keyboard.png")
	tt.Key(0, mygoui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if got := tt.Clipboard(); got != "1" {
		t.Fatalf("键盘选中首项应复制会话 ID,剪贴板 %q", got)
	}
}

// TestTextInputEditMenuDrawn 守住文本输入右键编辑菜单同走
// 自绘且编辑命令保留(剪切/复制/粘贴/全选)。
func TestTextInputEditMenuDrawn(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click("搜索对话"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("你好")
	tt.Frame()
	if err := tt.RightClick("搜索对话"); err != nil {
		t.Fatalf("右键搜索框失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	t.Logf("编辑菜单 texts=%v menu=%v", tt.Texts(), tt.Menu())
	shot(t, tt, "edit-menu-drawn.png")
	// 标签必须中文:locales/zh-Hans 目录未导入时 mygo 回退英文
	// (Cut/Copy/Paste/Select All),此断言守住目录导入不被删。
	for _, label := range []string{"剪切", "复制", "粘贴", "全选"} {
		if !tt.HasText(label) {
			t.Fatalf("编辑菜单缺中文标签 %q,texts=%v", label, tt.Texts())
		}
	}
	for _, label := range []string{"Cut", "Copy", "Paste", "Select All"} {
		if tt.HasText(label) {
			t.Fatalf("编辑菜单仍有英文标签 %q,texts=%v", label, tt.Texts())
		}
	}
}
