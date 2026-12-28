package onevra_test

import (
	"math"
	"testing"

	"ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
)

// dropdownView 在指定纵向位置放一个宽 260 的下拉,选项与新建机器人
// 思考等级同形(跟随模型/low/medium/high/max)。
func dropdownView(top float32) (func(c *mui.Context), *string) {
	selected := "max"
	return func(c *mui.Context) {
		mui.Column(c).Fill().Padding(16).Children(func() {
			mui.Box(c).Height(top)
			mui.Row(c).Children(func() {
				mui.Box(c).Width(300).Shrink(0)
				mui.Box(c).Width(260).Shrink(0).Children(func() {
					sel := components.Select(c, &selected)
					sel.ExpectItems(5)
					sel.Trigger.Label("思考等级")
					sel.Trigger.Children(func() {
						mui.Text(c, selected).FontSize(13).SingleLine()
					})
					sel.Popup(func(panel mui.Element) {
						for _, label := range []string{"跟随模型", "low", "medium", "high", "max"} {
							item := sel.Item(label).Label(label)
							item.Children(func() {
								mui.Text(c, label).FontSize(13).SingleLine()
							})
						}
					})
				})
			})
		})
	}, &selected
}

func accessRect(t *testing.T, tt *mui.Tester, role mui.Role, name string) mui.Rect {
	t.Helper()
	info, ok := tt.AccessByRole(role, name)
	if !ok {
		// 触发器是 RoleButton,选项是 RoleMenuItem;找不到时退回文本矩形。
		if r, found := tt.Find(name); found {
			return r
		}
		t.Fatalf("找不到 %q,texts=%v", name, tt.Texts())
	}
	return info.Bounds
}

func near(t *testing.T, what string, got, want, tol float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(tol) {
		t.Fatalf("%s=%v,期望约 %v(容差 %v)", what, got, want, tol)
	}
}

// TestSelectPopupAnchorsBelowTrigger 守住下拉面板贴合字段:
// 左缘与触发器对齐、顶边在触发器下方、宽度与触发器一致,
// 不得漂移到窗口右上角(真机截图 image-1556ee39)。
func TestSelectPopupAnchorsBelowTrigger(t *testing.T) {
	view, _ := dropdownView(200)
	tt := mui.NewTester(view, 1180, 820)
	tt.Frame()
	trig := accessRect(t, tt, mui.RoleButton, "思考等级")
	if err := tt.Click("思考等级"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	first := accessRect(t, tt, mui.RoleMenuItem, "跟随模型")
	last := accessRect(t, tt, mui.RoleMenuItem, "max")
	t.Logf("触发器=%+v 首项=%+v 末项=%+v", trig, first, last)
	near(t, "首项左缘", first.X, trig.X+5, 2)
	near(t, "首项宽", first.W, trig.W-10, 4)
	if first.Y < trig.Y+trig.H || first.Y > trig.Y+trig.H+16 {
		t.Fatalf("首项顶边 %v 应贴在触发器底边 %v 下方", first.Y, trig.Y+trig.H)
	}
	if last.Y+last.H > 820 {
		t.Fatalf("面板底边 %v 超出窗口", last.Y+last.H)
	}
}

// TestSelectPopupFlipsAboveNearBottom 守住下方空间不足时面板翻到
// 触发器上方,底边贴触发器顶边,不溢出窗口底。
func TestSelectPopupFlipsAboveNearBottom(t *testing.T) {
	view, _ := dropdownView(680)
	tt := mui.NewTester(view, 1180, 820)
	tt.Frame()
	trig := accessRect(t, tt, mui.RoleButton, "思考等级")
	if err := tt.Click("思考等级"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	first := accessRect(t, tt, mui.RoleMenuItem, "跟随模型")
	last := accessRect(t, tt, mui.RoleMenuItem, "max")
	t.Logf("触发器=%+v 首项=%+v 末项=%+v", trig, first, last)
	near(t, "首项左缘", first.X, trig.X+5, 2)
	if last.Y+last.H > trig.Y || last.Y+last.H < trig.Y-16 {
		t.Fatalf("末项底边 %v 应贴在触发器顶边 %v 上方", last.Y+last.H, trig.Y)
	}
	if first.Y < 0 {
		t.Fatalf("面板顶边 %v 超出窗口", first.Y)
	}
}

// TestSelectPopupFollowsAnchorAndResize 守住锚点移动(布局变化/
// 滚动后重排)与窗口缩放时面板每帧按锚点重算,不留在旧位置,
// 且缩放后仍夹在窗口内。
func TestSelectPopupFollowsAnchorAndResize(t *testing.T) {
	top := float32(120)
	selected := "max"
	view := func(c *mui.Context) {
		mui.Column(c).Fill().Padding(16).Children(func() {
			mui.Box(c).Height(top)
			mui.Box(c).Width(260).Children(func() {
				sel := components.Select(c, &selected)
				sel.ExpectItems(5)
				sel.Trigger.Label("思考等级")
				sel.Trigger.Children(func() { mui.Text(c, selected).FontSize(13) })
				sel.Popup(func(panel mui.Element) {
					for _, label := range []string{"跟随模型", "low", "medium", "high", "max"} {
						item := sel.Item(label).Label(label)
						item.Children(func() { mui.Text(c, label).FontSize(13) })
					}
				})
			})
		})
	}
	tt := mui.NewTester(view, 900, 700)
	tt.Frame()
	if err := tt.Click("思考等级"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	// 锚点下移 160(模拟滚动/布局变化后的重排),面板应跟随。
	top = 280
	tt.Frame()
	tt.Frame()
	trig := accessRect(t, tt, mui.RoleButton, "思考等级")
	first := accessRect(t, tt, mui.RoleMenuItem, "跟随模型")
	near(t, "跟随首项左缘", first.X, trig.X+5, 2)
	if first.Y < trig.Y+trig.H || first.Y > trig.Y+trig.H+16 {
		t.Fatalf("锚点移动后首项顶边 %v 未贴触发器底边 %v", first.Y, trig.Y+trig.H)
	}
	// 窗口变矮:下方放不下应翻上或夹紧,面板不出窗。
	tt.Resize(900, 420)
	tt.Frame()
	tt.Frame()
	trig = accessRect(t, tt, mui.RoleButton, "思考等级")
	first = accessRect(t, tt, mui.RoleMenuItem, "跟随模型")
	last := accessRect(t, tt, mui.RoleMenuItem, "max")
	t.Logf("缩放后触发器=%+v 首项=%+v 末项=%+v", trig, first, last)
	near(t, "缩放首项左缘", first.X, trig.X+5, 2)
	if first.Y < 0 || last.Y+last.H > 420 {
		t.Fatalf("缩放后面板溢出窗口:首项 %v 末项底 %v", first.Y, last.Y+last.H)
	}
}
