package mui

import "testing"

// 对账渲染冒烟:点击回报、输入绑定、条件子树增删。
func TestReconcileClickAndInput(t *testing.T) {
	clicks := 0
	draft := ""
	open := false
	tt := NewTester(func(c *Context) {
		Column(c).Children(func() {
			b := ButtonBase(c).Label("加一")
			b.Children(func() { Text(c, "加一") })
			if b.Clicked() {
				clicks++
			}
			Text(c, "次数")
			TextInputBase(c, &draft).Label("草稿")
			b2 := ButtonBase(c).Label("切换")
			b2.Children(func() { Text(c, "切换") })
			if b2.Clicked() {
				open = !open
			}
			if open {
				Text(c, "已展开")
			}
		})
	}, 400, 300)
	tt.Frame()
	if err := tt.Click("加一"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("clicks=%d want 1", clicks)
	}
	if err := tt.Focus("草稿"); err != nil {
		t.Fatal(err)
	}
	tt.Type("你好")
	tt.Frame()
	if draft != "你好" {
		t.Fatalf("draft=%q want 你好", draft)
	}
	if tt.HasText("已展开") {
		t.Fatal("未展开不应出现")
	}
	if err := tt.Click("切换"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已展开") {
		t.Fatalf("展开后应出现, texts=%v", tt.Texts())
	}
}
