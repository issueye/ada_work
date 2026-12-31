package hostui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 计数器守卫:Build 只跑一次,Frame 随 Invalidate/Frame 重跑,
// 等值帧不重建 retained 子树。
func TestHostFrameBuildOnce(t *testing.T) {
	builds, frames := 0, 0
	tt := NewTester(Root{
		Frame: func(c *Context) { frames++ },
		Build: func(c *Context) {
			builds++
			ui.Text("宿主帧").Style(s.FontSize(13))
		},
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	tt.Context().Invalidate()
	tt.Frame()
	if builds != 1 {
		t.Fatalf("Build 跑了 %d 次, want 1", builds)
	}
	if frames < 3 {
		t.Fatalf("Frame 跑了 %d 次, want >=3", frames)
	}
	if !tt.HasText("宿主帧") {
		t.Fatal("retained 子树文本不可见")
	}
}

// 快捷键消费语义:同帧只有第一个查询者拿到 true。
func TestHostShortcutConsumedOnce(t *testing.T) {
	var first, second bool
	tt := NewTester(Root{
		Frame: func(c *Context) {
			if c.Shortcut(0, ui.KeyEscape) {
				first = true
				second = c.Shortcut(0, ui.KeyEscape)
			}
		},
		Build: func(c *Context) { ui.Text("x") },
	}, 400, 300)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !first || second {
		t.Fatalf("Shortcut 消费语义 first=%v second=%v, want true/false", first, second)
	}
}

// toast 队列:上限 4、到期真移除、动作回调保留。
func TestHostToastQueue(t *testing.T) {
	tt := NewTester(Root{
		Frame: func(c *Context) {},
		Build: func(c *Context) { ui.Text("x") },
	}, 400, 300)
	tt.Frame()
	c := tt.Context()
	for i := 0; i < 6; i++ {
		ShowToast(c, ToastProps{Title: "提示", Type: ToastSuccess})
	}
	if got := len(c.Toasts()); got != 4 {
		t.Fatalf("toast 队列 %d 条, want 4", got)
	}
	tt.Advance(toastTTL + time.Second)
	tt.Frame()
	if got := len(c.Toasts()); got != 0 {
		t.Fatalf("过期后 toast %d 条, want 0", got)
	}
}

// Invalidate 合并(批1):同批连发只排一帧,不逐个跑全帧;
// 合并后再次 Invalidate 仍能排帧,不丢失效。
func TestInvalidateCoalesces(t *testing.T) {
	frames := 0
	tt := NewTester(Root{
		Frame: func(c *Context) { frames++ },
		Build: func(c *Context) { ui.Text("x") },
	}, 400, 300)
	tt.Frame()
	base := frames
	for range 10 {
		tt.Context().Invalidate()
	}
	tt.Frame()
	tt.Frame()
	// tt.Frame 自带 bump 两帧 + 合并后的一帧,至多 3;
	// 未合并时 10 次 Invalidate 会逐个跑帧。
	if delta := frames - base; delta > 3 {
		t.Fatalf("10 次 Invalidate 应合并,实际跑了 %d 帧", delta)
	}
	base = frames
	tt.Context().Invalidate()
	tt.Frame()
	if frames <= base {
		t.Fatal("合并后再次 Invalidate 应仍能排帧")
	}
}
