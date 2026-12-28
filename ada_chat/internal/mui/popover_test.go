package mui

import "testing"

// TestPlaceAnchored 守住锚定几何:同宽左对齐贴下方、放不下
// 翻上、右缘/窄窗夹进窗口、优先上方放不下翻下。
func TestPlaceAnchored(t *testing.T) {
	anchor := Rect{X: 316, Y: 216, W: 260, H: 32}
	g := PlaceAnchored(anchor, 1180, 820, AnchoredOptions{MinWidth: 200, Height: 178})
	if g.Above || g.Left != 316 || g.Top != 252 || g.Width != 260 {
		t.Fatalf("下方对齐几何=%+v", g)
	}
	// 锚点近底:翻上,面板底边贴锚点顶边上方 4px。
	anchor.Y = 696
	g = PlaceAnchored(anchor, 1180, 820, AnchoredOptions{MinWidth: 200, Height: 178})
	if !g.Above || g.Top != 514 {
		t.Fatalf("翻上几何=%+v", g)
	}
	// 锚点靠右且最小宽大于锚点:左移夹进窗口。
	anchor = Rect{X: 1080, Y: 100, W: 80, H: 32}
	g = PlaceAnchored(anchor, 1180, 820, AnchoredOptions{MinWidth: 200, Height: 100})
	if g.Width != 200 || g.Left+g.Width > 1180-8 {
		t.Fatalf("右缘夹边几何=%+v", g)
	}
	// 窄窗:面板宽不超过窗口减边距。
	g = PlaceAnchored(Rect{X: 16, Y: 100, W: 260, H: 32}, 240, 600, AnchoredOptions{MinWidth: 200, Height: 100})
	if g.Width > 240-16 || g.Left < 8 {
		t.Fatalf("窄窗几何=%+v", g)
	}
	// 优先上方但上方放不下、下方宽敞:翻下。
	g = PlaceAnchored(Rect{X: 16, Y: 60, W: 200, H: 32}, 900, 700,
		AnchoredOptions{Width: -1, Height: 220, PreferAbove: true, Gap: 6})
	if g.Above || g.Top != 98 {
		t.Fatalf("优先上方翻下几何=%+v", g)
	}
	// 两侧都放不下:选更宽敞侧,MaxHeight 封顶到可用空间。
	g = PlaceAnchored(Rect{X: 16, Y: 300, W: 200, H: 32}, 900, 420,
		AnchoredOptions{Height: 500, MaxHeight: 360})
	if !g.Above || g.MaxHeight > 288 || g.Top < 8 {
		t.Fatalf("双侧不足几何=%+v", g)
	}
}

