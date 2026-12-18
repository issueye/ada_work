package mygoui

// Modal 重放测试:插件自己画弹窗时,开合与关闭回写都走这一条路径。

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/widget"
)

// TestReplayModalPercentSize 守住 Modal 的百分比宽高:桌面 MCP 管理页要求
// 宽高都占宿主的 70%,以前只支持 DIP 数字。
func TestReplayModalPercentSize(t *testing.T) {
	in := newWinInput()
	fire := func(string, string, any) {}
	tree := &widget.Node{
		ID: "dlg", Tag: "Modal", Model: "state.open",
		Props: map[string]any{
			"open": true, "width": "70%", "height": "70%",
			"padding": float64(0), "radius": float64(0),
		},
		Children: []*widget.Node{{
			ID: "body", Tag: "Column",
			Props:    map[string]any{"fill": true, "background": "#ff0000"},
			Children: []*widget.Node{},
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) { replay(c, tree, "w", in, fire) }, 900, 700)
	tt.Frame()
	img := tt.Image()
	minX, maxX, minY, maxY := img.Bounds().Max.X, -1, img.Bounds().Max.Y, -1
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 200 && c.G < 40 && c.B < 40 {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if maxX < 0 || maxY < 0 {
		t.Fatal("没有找到 Modal 的红色面板")
	}
	w, h := maxX-minX+1, maxY-minY+1
	// Onevra Dialog 的 1 DIP 暖色描边占去可见红色区域每边 1 像素:
	// 面板外沿仍是窗口 70% 的 630x490,内部纯红填充为 628x488。
	if w != 628 || h != 488 {
		t.Fatalf("Modal 70%% 面板(扣除 1 DIP 描边)应为 628x488,实际 %dx%d", w, h)
	}
}

// TestReplayModalOpenAndDismiss 守住 Modal 的两端:
// open=true 时子内容画在窗口 overlay 上;点遮罩关闭后本地 open 变 false,
// 并把这次关闭经 change 回传给插件(下一帧不会被旧的 open=true 重新打开)。
func TestReplayModalOpenAndDismiss(t *testing.T) {
	in := newWinInput()
	var reported []any
	fire := func(_ string, _ string, payload any) { reported = append(reported, payload) }
	tree := &widget.Node{
		ID: "dlg", Tag: "Modal", Model: "state.open",
		Props:  map[string]any{"open": true},
		Events: map[string]string{"change": "dlg-change"},
		Children: []*widget.Node{{
			ID: "card", Tag: "Column", Props: map[string]any{"width": float64(560)},
			Children: []*widget.Node{{
				ID: "t", Tag: "Text", Props: map[string]any{"text": "MCP 管理"},
			}},
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) { replay(c, tree, "w", in, fire) }, 900, 700)
	tt.Frame()
	if !tt.HasText("MCP 管理") {
		t.Fatalf("open=true 时弹窗内容应画出: %v", tt.Texts())
	}

	// 点遮罩(面板之外)关闭:关闭只发生一次,不能在一帧内被旧值重开。
	tt.ClickAt(5, 5)
	tt.Frame()
	if ptr := in.pops["state.open"]; ptr == nil || *ptr {
		t.Fatal("点遮罩后 open 应为 false")
	}
	if tt.HasText("MCP 管理") {
		t.Fatal("关闭后弹窗内容应消失")
	}
	if len(reported) == 0 {
		t.Fatal("关闭后应回传 change")
	}
	if p, ok := reported[len(reported)-1].(map[string]any); !ok || p["value"] != false {
		t.Fatalf("change 载荷应为 {value:false},得到 %v", reported)
	}

	// JS 侧把 open 改回 true(相当于再次打开):JS 值变化才覆盖本地指针。
	tree.Props["open"] = false
	tt.Frame() // 先模拟 JS 收到 change、把状态写回 false
	if ptr := in.pops["state.open"]; ptr == nil || *ptr {
		t.Fatal("JS 回写 false 后 open 应保持 false")
	}
	tree.Props["open"] = true
	tt.Frame()
	if ptr := in.pops["state.open"]; ptr == nil || !*ptr {
		t.Fatal("JS 重新置 open=true 后弹窗应打开")
	}
	if !tt.HasText("MCP 管理") {
		t.Fatal("重新打开后内容应出现")
	}
}
