package ui_test

// 机器人分组可以收起:只留机器人行,再展开恢复会话。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/ui"
)

// countText 数界面上精确等于 want 的文本节点。
func countText(tt *hostui.Tester, want string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == want {
			n++
		}
	}
	return n
}

func TestBotSessionsCollapse(t *testing.T) {
	a := botApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	before := countText(tt, "你好")
	if _, ok := tt.Find("展开会话"); !ok {
		t.Fatalf("默认应全部收起，机器人行应显示「展开会话」: %v", tt.Texts())
	}

	if err := tt.Click("展开会话"); err != nil {
		t.Fatalf("点展开按钮失败: %v", err)
	}
	tt.Frame()
	expanded := countText(tt, "你好")
	if expanded <= before {
		t.Fatalf("展开后侧栏会话应显示: %d -> %d", before, expanded)
	}
	if _, ok := tt.Find("小助手"); !ok {
		t.Fatalf("展开后机器人行应保留: %v", tt.Texts())
	}

	if err := tt.Click("收起会话"); err != nil {
		t.Fatalf("点收起按钮失败: %v", err)
	}
	tt.Frame()
	if got := countText(tt, "你好"); got >= expanded {
		t.Fatalf("收起后侧栏会话应隐藏: %d -> %d", expanded, got)
	}
}

func TestBotCollapseFromMenu(t *testing.T) {
	a := botApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	before := countText(tt, "你好")

	menuFrame(t, tt, "小助手")
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	choose(t, tt, "展开会话")
	tt.Frame()
	expanded := countText(tt, "你好")
	if expanded <= before {
		t.Fatalf("菜单展开后会话应显示: %d -> %d", before, expanded)
	}

	menuFrame(t, tt, "小助手")
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	choose(t, tt, "收起会话")
	tt.Frame()
	if got := countText(tt, "你好"); got >= expanded {
		t.Fatalf("菜单收起后会话应隐藏: %d -> %d", expanded, got)
	}
}
