package mui_test

// Custom(retained 子树)内输入框的焦点回归:子树在场时点击/聚焦
// 必须能打字(焦点回收逻辑曾把在场子树的焦点误判为丢失并还给
// 根);子树卸载且焦点在里面时,焦点还给根,全局快捷键不悬空。

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	mui "ada_chat/internal/mui"
)

func TestCustomInputFocusAndType(t *testing.T) {
	draft := ui.NewSignal("")
	open := true
	view := func(c *mui.Context) {
		mui.Column(c).Children(func() {
			if open {
				mui.Custom(c, "x", func() {
					ui.Column().Children(func() {
						ui.TextInputBase(draft).Label("搜索").Placeholder("搜索").
							Style(style.Width(300), style.Height(32))
					})
				}).Grow(1)
			}
			mui.Text(c, "正文")
		})
	}
	tt := mui.NewTester(view, 800, 600)
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("搜索") {
		t.Fatal("Custom 内输入框点击后应持有焦点")
	}
	tt.Type("hello")
	tt.Frame()
	if draft.Peek() != "hello" {
		t.Fatalf("Custom 内输入框应能打字,实际 %q", draft.Peek())
	}
	// 子树卸载:焦点还给根,快捷键仍可投递(不悬在已卸载元素上)。
	open = false
	tt.Frame()
	tt.Frame()
	if tt.Focused("搜索") {
		t.Fatal("子树卸载后输入框不应再持有焦点")
	}
}
