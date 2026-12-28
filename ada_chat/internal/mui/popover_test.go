package mui

import (
	"testing"
	"time"
)

// popoverView 在 (x,y) 放一个 200 宽触发器,浮层面板含两行菜单项。
func popoverView(x, y float32, place Placement, open *bool, closes *int) func(c *Context) {
	return func(c *Context) {
		Column(c).Fill().Children(func() {
			Box(c).Height(y)
			Row(c).Children(func() {
				Box(c).Width(x).Shrink(0)
				trigger := ButtonBase(c).Label("触发器").Width(200).Height(32).Shrink(0).Row()
				trigger.Children(func() { Text(c, "触发器") })
				if trigger.Clicked() {
					*open = !*open
				}
				Popover(c, trigger, *open, place, func() {
					*open = false
					*closes++
				}, func(panel Element) {
					panel.Background(Hex("#ffffff")).Border(1, Hex("#cccccc")).Radius(8).Padding(4)
					panel.Children(func() {
						Column(c).Gap(2).Children(func() {
							for _, label := range []string{"第一项", "第二项"} {
								row := Row(c).Height(30).PaddingX(8).AlignItems(Center)
								row.Role(RoleMenuItem).Label(label)
								row.Children(func() { Text(c, label).FontSize(13).SingleLine() })
							}
						})
					})
				})
			})
		})
	}
}

func settle(tt *Tester) {
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	tt.Frame()
}

// TestPopoverNativeAnchor 守住批 B 原生浮层:MatchWidth 同宽贴
// 触发器下方左对齐;再点触发器 toggle 关闭;Esc 与点外经
// onClose 关闭。
func TestPopoverNativeAnchor(t *testing.T) {
	open, closes := false, 0
	tt := NewTester(popoverView(300, 200, Placement{
		Side: SideBottom, Align: Start, Offset: 4, EdgeMargin: 8,
		MatchWidth: true, SwallowOutside: true,
	}, &open, &closes), 1180, 820)
	tt.Frame()
	trig, ok := tt.AccessByRole(RoleButton, "触发器")
	if !ok {
		t.Fatalf("找不到触发器,texts=%v", tt.Texts())
	}
	if err := tt.Click("触发器"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	first, ok := tt.AccessByRole(RoleMenuItem, "第一项")
	if !ok {
		t.Fatalf("浮层未展开,texts=%v", tt.Texts())
	}
	t.Logf("触发器=%+v 首项=%+v", trig.Bounds, first.Bounds)
	if first.Bounds.X < trig.Bounds.X || first.Bounds.X > trig.Bounds.X+8 {
		t.Fatalf("首项左缘 %v 应贴触发器左缘 %v", first.Bounds.X, trig.Bounds.X)
	}
	if first.Bounds.Y < trig.Bounds.Y+trig.Bounds.H || first.Bounds.Y > trig.Bounds.Y+trig.Bounds.H+16 {
		t.Fatalf("首项顶边 %v 应贴触发器底边 %v 下方", first.Bounds.Y, trig.Bounds.Y+trig.Bounds.H)
	}
	if first.Bounds.W < trig.Bounds.W-16 || first.Bounds.W > trig.Bounds.W {
		t.Fatalf("MatchWidth 面板宽应约等于触发器宽 %v,首项宽 %v", trig.Bounds.W, first.Bounds.W)
	}
	// 再点触发器 toggle 关闭(锚点按下不被原生点外关闭抢先)。
	if err := tt.Click("触发器"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if open || tt.HasText("第一项") {
		t.Fatalf("toggle 后应关闭,open=%v texts=%v", open, tt.Texts())
	}
	// Esc 关闭经 onClose 回报。
	if err := tt.Click("触发器"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	tt.Key(0, KeyEscape)
	settle(tt)
	if open || tt.HasText("第一项") || closes == 0 {
		t.Fatalf("Esc 后应关闭且 onClose 被调用,open=%v closes=%d texts=%v", open, closes, tt.Texts())
	}
	// 点外关闭经 onClose 回报。
	if err := tt.Click("触发器"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	tt.ClickAt(1100, 760)
	settle(tt)
	if open || tt.HasText("第一项") {
		t.Fatalf("点外后应关闭,open=%v texts=%v", open, tt.Texts())
	}
}

// TestPopoverNativeFlipAndClamp 守住原生翻转与夹边:SideTop
// 优先上方;触发器靠右时面板夹进窗口不溢出右缘。
func TestPopoverNativeFlipAndClamp(t *testing.T) {
	open, closes := true, 0
	tt := NewTester(popoverView(1020, 700, Placement{
		Side: SideTop, Align: Start, Offset: 6, EdgeMargin: 8,
		SwallowOutside: true,
	}, &open, &closes), 1180, 820)
	tt.Frame()
	settle(tt)
	trig, ok := tt.AccessByRole(RoleButton, "触发器")
	if !ok {
		t.Fatalf("找不到触发器,texts=%v", tt.Texts())
	}
	last, ok := tt.AccessByRole(RoleMenuItem, "第二项")
	if !ok {
		t.Fatalf("浮层未展开,texts=%v", tt.Texts())
	}
	t.Logf("触发器=%+v 末项=%+v", trig.Bounds, last.Bounds)
	if last.Bounds.Y+last.Bounds.H > trig.Bounds.Y || last.Bounds.Y+last.Bounds.H < trig.Bounds.Y-20 {
		t.Fatalf("末项底边 %v 应贴触发器顶边 %v 上方", last.Bounds.Y+last.Bounds.H, trig.Bounds.Y)
	}
	if last.Bounds.X+last.Bounds.W > 1180-8 {
		t.Fatalf("面板右缘 %v 应夹进窗口", last.Bounds.X+last.Bounds.W)
	}
}
