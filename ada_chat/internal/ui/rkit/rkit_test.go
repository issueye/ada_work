package rkit

// 批 E kit retained 件守卫:桥等值跳过、按钮/标签/胶囊/输入可画可点。

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/lobe/theme"
)

type snap struct{ N int }

func TestBridgePushSkipsEqual(t *testing.T) {
	br := NewBridge[snap]()
	tk := theme.Light()
	if !br.Push(&snap{N: 1}, tk) {
		t.Fatal("首帧应下发")
	}
	if br.Push(&snap{N: 1}, tk) {
		t.Fatal("等值快照应跳过")
	}
	if !br.Push(&snap{N: 2}, tk) {
		t.Fatal("变化快照应下发")
	}
	if br.Pushes != 2 || br.Skips != 1 {
		t.Fatalf("计数 pushes=%d skips=%d", br.Pushes, br.Skips)
	}
}

func TestRetainedKitRendersAndClicks(t *testing.T) {
	br := NewBridge[snap]()
	br.Push(&snap{}, theme.Light())
	clicked := ""
	draft := ui.NewSignal("")
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			Button(br.Tk, "刷新", BtnOutline, func() { clicked = "refresh" })
			ButtonState(br.Tk, "全部 3", BtnOutline, true, func() { clicked = "all" })
			Tag(br.Tk, "待同意", TagWarning)
			BackButton(br.Tk, "返回对话", func() { clicked = "back" })
			Input(br.Tk, draft, "搜索", "搜索正文", func() {})
			Capsules(br.Tk, func() []Capsule {
				return []Capsule{{Value: "a", Label: "甲", Selected: true}, {Value: "b", Label: "乙"}}
			}, func(v string) { clicked = v })
		})
	}, 640, 480)
	tt.Frame()
	for _, label := range []string{"刷新", "全部 3", "待同意", "返回对话", "甲", "乙"} {
		if !tt.HasText(label) {
			t.Fatalf("未画出 %q,文本: %v", label, tt.Texts())
		}
	}
	if err := tt.Click("乙"); err != nil {
		t.Fatal("胶囊乙不可点")
	}
	tt.Frame()
	if clicked != "b" {
		t.Fatalf("胶囊点击未回调: %q", clicked)
	}
	if err := tt.Click("返回对话"); err != nil {
		t.Fatal("返回键不可点")
	}
	tt.Frame()
	if clicked != "back" {
		t.Fatalf("返回键未回调: %q", clicked)
	}
}
