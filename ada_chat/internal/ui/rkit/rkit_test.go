package rkit

// 批 E kit retained 件守卫:桥等值跳过、按钮/标签/胶囊/输入可画可点。

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/theme"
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

// UI v2 批3 页签键盘:左右循环/Home/End 自动激活,修饰键
// 与非方向键不误选;badge 进无障碍名文字等价;抽屉滑入
// 时长在 160-180ms。
func TestTabKeyPickAndBadgeLabel(t *testing.T) {
	items := func() []TabItem {
		return []TabItem{
			{Value: "run", Label: "运行", Selected: true},
			{Value: "sub", Label: "子代理", Badge: "2", BadgeLabel: "2 个活跃子代理"},
			{Value: "out", Label: "产出"},
		}
	}
	if got := items()[1].ariaLabel(); got != "子代理（2 个活跃子代理）" {
		t.Fatalf("badge 文字等价应进无障碍名,实际 %q", got)
	}
	picked := ""
	pick := func(v string) { picked = v }
	for _, tc := range []struct {
		key  ui.Key
		from string
		want string
	}{
		{ui.KeyRight, "run", "sub"},
		{ui.KeyRight, "out", "run"}, // 循环
		{ui.KeyLeft, "run", "out"},
		{ui.KeyHome, "out", "run"},
		{ui.KeyEnd, "run", "out"},
	} {
		picked = ""
		if !TabKeyPick(ui.KeyEvent{Key: tc.key}, items, tc.from, pick) ||
			picked != tc.want {
			t.Fatalf("key=%v from=%s 应选 %s,实际 %q",
				tc.key, tc.from, tc.want, picked)
		}
	}
	picked = ""
	if TabKeyPick(ui.KeyEvent{Key: ui.KeyRight, Mods: ui.Ctrl},
		items, "run", pick) || picked != "" {
		t.Fatal("带修饰键不应误选页签")
	}
	if TabKeyPick(ui.KeyEvent{Key: ui.KeyEnter}, items, "run", pick) {
		t.Fatal("非方向键不应选中")
	}
	// 定序版同口径。
	idx := -1
	if !TabIndexPick(ui.KeyEvent{Key: ui.KeyLeft}, 4, 0,
		func(to int) { idx = to }) || idx != 3 {
		t.Fatalf("定序左键应循环到末位,实际 %d", idx)
	}
	if DrawerSlide < 160_000_000 || DrawerSlide > 180_000_000 {
		t.Fatalf("抽屉滑入应在 160-180ms,实际 %v", DrawerSlide)
	}
}
