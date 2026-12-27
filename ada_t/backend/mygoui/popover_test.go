package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// TestReplayPopover 守住原生弹层:锚点点击打开、面板内容进入窗口、
// change 事件把真实开合回传给 JS,点外部后关闭。
func TestReplayPopover(t *testing.T) {
	var fired []any
	fire := func(_ string, hid string, payload any) {
		if hid == "hp" {
			fired = append(fired, payload)
		}
	}
	tree := &widget.Node{
		Tag: "Column",
		Children: []*widget.Node{
			{ID: "pop", Tag: "Popover", Props: map[string]any{"open": false, "placement": "bottom"},
				Events: map[string]string{"change": "hp"},
				Children: []*widget.Node{
					{ID: "a", Tag: "Row", Props: map[string]any{"padding": "4,8", "gap": 4.0},
						Children: []*widget.Node{{ID: "at", Tag: "Text", Props: map[string]any{"text": "上下文 14%"}}}},
					{ID: "p", Tag: "Column", Props: map[string]any{"width": 220.0, "gap": 6.0},
						Children: []*widget.Node{{ID: "pt", Tag: "Text", Props: map[string]any{"text": "上下文已用 14%"}}}},
				}},
		},
	}
	tt, _ := mountTree(t, tree, 400, 300, fire)
	if tt.HasText("上下文已用 14%") {
		t.Fatal("初始关闭时不应画面板")
	}

	// 锚点 Row 可点击覆盖文本,按坐标点锚点区域。
	rect, ok := tt.Find("上下文 14%")
	if !ok {
		t.Fatalf("未找到锚点文本: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Frame()
	if !tt.HasText("上下文已用 14%") {
		t.Fatalf("点击锚点后面板未出现: %v", tt.Texts())
	}
	if len(fired) != 1 {
		t.Fatalf("打开时应回传一次 change: %v", fired)
	}
	if m, ok := fired[0].(map[string]any); !ok || m["open"] != true {
		t.Fatalf("change payload = %#v", fired[0])
	}

	// 点外部:面板关闭,再回传一次 false。
	tt.ClickAt(ui.Point{X: 5, Y: 290})
	tt.Frame()
	if tt.HasText("上下文已用 14%") {
		t.Fatalf("点外部后面板应关闭: %v", tt.Texts())
	}
	if len(fired) != 2 {
		t.Fatalf("关闭时应回传 change: %v", fired)
	}
	if m, ok := fired[1].(map[string]any); !ok || m["open"] != false {
		t.Fatalf("关闭 payload = %#v", fired[1])
	}
}
