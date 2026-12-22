package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// TestClickableContainerAccessibility 守住 TSX 可点击容器的可访问性映射：
// role/label/focusable 让原本只有静态文本的 Row 成为可被读屏读到的按钮；
// selected/expanded 暴露选中与展开状态，Tab 聚焦后 Enter 走同一个 click 事件。
func TestClickableContainerAccessibility(t *testing.T) {
	clicks := 0
	tree := &widget.Node{
		ID: "pet-row", Tag: "Row",
		Props: map[string]any{
			"role": "button", "label": "和小蓝聊天", "description": "运行中",
			"focusable": true, "selected": true, "expanded": false,
			"width": float64(220), "height": float64(40), "padding": "8",
		},
		Events: map[string]string{"click": "pick"},
	}
	in := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) {
		replay(c, tree, "w", in, func(_, hid string, _ any) {
			if hid == "pick" {
				clicks++
			}
		})
	}, 220, 40)
	tt.Frame()

	found := false
	for _, ai := range tt.AccessAll() {
		if ai.Name != "和小蓝聊天" {
			continue
		}
		found = true
		if ai.Role != ui.RoleButton {
			t.Fatalf("role=button 应映射为 RoleButton，实际 %v", ai.Role)
		}
		if !ai.Focusable {
			t.Fatal("focusable 容器应可被键盘聚焦")
		}
		if ai.Description != "运行中" {
			t.Fatalf("description 未映射: %q", ai.Description)
		}
		if !ai.Checked || ai.Mixed {
			t.Fatalf("selected=true 应为已选/按下状态，实际 checked=%v mixed=%v", ai.Checked, ai.Mixed)
		}
	}
	if !found {
		t.Fatalf("可访问树应含带 label 的按钮: %+v", tt.AccessAll())
	}

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	focused := false
	for _, ai := range tt.AccessAll() {
		if ai.Name == "和小蓝聊天" && ai.Focused {
			focused = true
		}
	}
	if !focused {
		t.Fatalf("Tab 应聚焦可点击 Row: %+v", tt.AccessAll())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("Enter 应触发同一个 click 事件一次，实际 %d", clicks)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if clicks != 2 {
		t.Fatalf("Space 应触发同一个 click 事件一次，实际 %d", clicks)
	}
}

// TestClickableContainerAccessibilityFalseStates 守住显式 false 的选中/展开：
// 仍写入读屏的未选/未展开状态，且不会污染角色的其它语义。
func TestClickableContainerAccessibilityFalseStates(t *testing.T) {
	clicks := 0
	tree := &widget.Node{
		ID: "picker-row", Tag: "Column",
		Props: map[string]any{
			"role": "button", "label": "选择形象", "focusable": true,
			"selected": false, "expanded": false, "width": float64(160), "height": float64(36),
		},
		Events: map[string]string{"click": "pick"},
	}
	in := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) {
		replay(c, tree, "w", in, func(_, hid string, _ any) {
			if hid == "pick" {
				clicks++
			}
		})
	}, 160, 36)
	tt.Frame()
	found := false
	for _, ai := range tt.AccessAll() {
		if ai.Name != "选择形象" {
			continue
		}
		found = true
		if ai.Role != ui.RoleButton || !ai.Focusable || ai.Checked || ai.Mixed || ai.Expanded {
			t.Fatalf("false selected/expanded 不应为真: %+v", ai)
		}
	}
	if !found {
		t.Fatalf("找不到 role=button 容器: %+v", tt.AccessAll())
	}
	if err := tt.Click("选择形象"); err != nil {
		t.Fatal(err)
	}
	if clicks != 1 {
		t.Fatalf("指针点击仍应触发 click，实际 %d", clicks)
	}
}
