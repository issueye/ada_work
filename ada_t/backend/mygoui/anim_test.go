package mygoui

// 动画/内边距/图标名解析的单元测试:这些是声明式属性的边界,
// 真实插值由 mygo 的 AnimateTo/AnimateColor 负责。

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// TestOpacityAnimation 验证 animate 真的驱动 AnimateTo:目标从 0→1,
// 半程像素应处于灰阶中间,而不是立刻到位。
func TestOpacityAnimation(t *testing.T) {
	node := &widget.Node{ID: "a", Tag: "Column", Props: map[string]any{
		"width": float64(100), "height": float64(100),
		"background": "#000000", "opacity": float64(0), "animate": float64(100),
	}}
	var target float64
	b := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) {
		node.Props["opacity"] = target
		replay(c, node, "w", b, nil)
	}, 200, 200)
	tt.Frame()
	center := func() uint32 {
		r, _, _, _ := tt.Image().At(50, 50).RGBA()
		return r
	}
	if r := center(); r < 0xf000 {
		t.Fatalf("初始应透明(白色背景),r=%d", r)
	}

	target = 1
	tt.Frame() // 目标变化的第一帧开始过渡
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if r := center(); r == 0 || r >= 0xf000 {
		t.Fatalf("半程应处于中间灰阶,r=%d", r)
	}

	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if r := center(); r > 0x0800 {
		t.Fatalf("动画结束应接近黑色,r=%d", r)
	}
}

func TestAnimFor(t *testing.T) {
	a, ok := animFor(map[string]any{
		"animate": float64(120), "animate-ease": "in-out", "animate-delay": float64(10),
	}, true)
	if !ok {
		t.Fatal("animate 应生效")
	}
	if a.Duration != 120*time.Millisecond || a.Delay != 10*time.Millisecond {
		t.Fatalf("duration/delay = %v/%v", a.Duration, a.Delay)
	}
	if !a.NonMotion {
		t.Fatal("opacity/颜色动画应标记 NonMotion")
	}
	if a.Ease == nil {
		t.Fatal("Ease 不应为 nil")
	}
	if _, ok := animFor(map[string]any{"opacity": float64(1)}, true); ok {
		t.Fatal("没有 animate 时不应动画")
	}
	if _, ok := animFor(map[string]any{"animate": float64(0)}, true); ok {
		t.Fatal("animate=0 应关闭动画")
	}
}

func TestTransitionFor(t *testing.T) {
	tr, ok := transitionFor(map[string]any{
		"transition": float64(180), "transition-ease": "in-out",
		"enter": true, "exit": true, "enter-y": float64(-6), "exit-scale": float64(0.96),
	})
	if !ok {
		t.Fatal("transition 应生效")
	}
	if tr.Duration != 180*time.Millisecond || tr.Ease == nil {
		t.Fatalf("duration/ease = %v/%v", tr.Duration, tr.Ease)
	}
	if !tr.Size || !tr.Colors || !tr.Shadows || tr.Enter == nil || tr.Exit == nil {
		t.Fatalf("transition 配置不完整: %+v", tr)
	}
	if tr.Enter.Y != -6 || tr.Exit.Scale != 0.96 || tr.Exit.Opacity != 0 {
		t.Fatalf("motion = %+v / %+v", tr.Enter, tr.Exit)
	}
	if _, ok := transitionFor(map[string]any{"width": float64(10)}); ok {
		t.Fatal("没有 transition 时不应配置")
	}
}

func TestPaddingValues(t *testing.T) {
	cases := map[string]int{
		"8": 1, "8,10": 2, "9,10,9,10": 4,
	}
	for src, want := range cases {
		vals, ok := paddingValues(src)
		if !ok || len(vals) != want {
			t.Fatalf("paddingValues(%q) = %v,%v", src, vals, ok)
		}
	}
	for _, bad := range []string{"", "1,2,3", "a,b", "1,2,3,4,5"} {
		if _, ok := paddingValues(bad); ok {
			t.Fatalf("非法 padding %q 应拒绝", bad)
		}
	}
}

func TestIconByName(t *testing.T) {
	for _, name := range []string{"list-todo", "chevron-down", "check-circle-2", "search", "clock"} {
		if iconByName(name) == nil {
			t.Fatalf("图标 %q 未映射", name)
		}
	}
	if iconByName("not-an-icon") != nil {
		t.Fatal("未知图标应返回 nil")
	}
	if iconByName(42) != nil {
		t.Fatal("非字符串图标名应返回 nil")
	}
}
