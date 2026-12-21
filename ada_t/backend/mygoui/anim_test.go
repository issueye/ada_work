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

// TestKeyframesOpacity 验证关键帧真的驱动 Keyframes:0%→100% 透明度。
func TestKeyframesOpacity(t *testing.T) {
	node := &widget.Node{ID: "kf", Tag: "Column", Props: map[string]any{
		"width": float64(100), "height": float64(100), "background": "#000000",
		"keyframes": "0%:0;100%:1", "keyframes-property": "opacity", "keyframes-duration": float64(100),
	}}
	b := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) { replay(c, node, "w", b, nil) }, 200, 200)
	tt.Frame()
	red := func() uint32 {
		r, _, _, _ := tt.Image().At(50, 50).RGBA()
		return r
	}
	if r := red(); r < 0xf000 {
		t.Fatalf("关键帧起点应透明,r=%d", r)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if r := red(); r == 0 || r >= 0xf000 {
		t.Fatalf("关键帧半程应中间灰,r=%d", r)
	}
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	if r := red(); r > 0x0800 {
		t.Fatalf("关键帧结束应接近黑色,r=%d", r)
	}
}

// TestTimelineOpacity 验证多轨时间线同样驱动属性。
func TestTimelineOpacity(t *testing.T) {
	node := &widget.Node{ID: "tl", Tag: "Column", Props: map[string]any{
		"width": float64(100), "height": float64(100), "background": "#000000",
		"timeline": "opacity:0>1@0-100",
	}}
	b := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) { replay(c, node, "w", b, nil) }, 200, 200)
	tt.Frame()
	red := func() uint32 {
		r, _, _, _ := tt.Image().At(50, 50).RGBA()
		return r
	}
	if r := red(); r < 0xf000 {
		t.Fatalf("时间线起点应透明,r=%d", r)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if r := red(); r == 0 || r >= 0xf000 {
		t.Fatalf("时间线半程应中间灰,r=%d", r)
	}
}

func TestParseKeyframes(t *testing.T) {
	frames, ok := parseKeyframes("0%:0;50%:1;100%:0", 800)
	if !ok || len(frames) != 3 {
		t.Fatalf("frames = %+v, ok=%v", frames, ok)
	}
	if frames[1].At != 400*time.Millisecond || frames[1].Value != 1 {
		t.Fatalf("中间帧 = %+v", frames[1])
	}
	for _, bad := range []string{"50%:1;100%:0", "0%:0;0%:1", "0%:a", "0%:0;100%:1;x"} {
		if _, ok := parseKeyframes(bad, 800); ok {
			t.Fatalf("非法关键帧应拒绝: %q", bad)
		}
	}
}

func TestParseTimeline(t *testing.T) {
	tracks, ok := parseTimeline("opacity:0>1@0-200;x:-20>0@50-300")
	if !ok || len(tracks) != 2 {
		t.Fatalf("tracks = %+v, ok=%v", tracks, ok)
	}
	if tracks[1].prop != "x" || tracks[1].from != -20 || tracks[1].to != 0 ||
		tracks[1].start != 50 || tracks[1].end != 300 {
		t.Fatalf("轨道 = %+v", tracks[1])
	}
	for _, bad := range []string{"", "opacity:1>0", "opacity:1>0@200-100", "nope:0>1@0-10"} {
		if _, ok := parseTimeline(bad); ok {
			t.Fatalf("非法时间线应拒绝: %q", bad)
		}
	}
}

func TestWithStagger(t *testing.T) {
	base := &widget.Node{ID: "row", Tag: "Row", Props: map[string]any{"transition": float64(160)}}
	got := withStagger(base, 2, 5, 30, false)
	if got == base {
		t.Fatal("应复制节点并注入延迟")
	}
	if got.Props["transition-delay"] != 60.0 {
		t.Fatalf("delay = %v", got.Props["transition-delay"])
	}
	if _, changed := base.Props["transition-delay"]; changed {
		t.Fatal("不应修改原节点")
	}
	if got := withStagger(base, 1, 3, 30, true); got.Props["transition-delay"] != 30.0 {
		t.Fatalf("倒序 delay = %v", got.Props["transition-delay"])
	}
	if withStagger(&widget.Node{ID: "plain"}, 0, 2, 30, false).Props != nil {
		t.Fatal("没有 transition 的子项应原样返回")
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
	for _, name := range []string{"list-todo", "chevron-down", "check-circle-2", "search", "clock", "eye", "cat", "dog", "rabbit", "bird", "fish", "turtle"} {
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
