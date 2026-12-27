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

func TestNestedButtonClick(t *testing.T) {
	outer, inner := 0, 0
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			row := ButtonBase(c).Label("行").Row().Height(36).AlignItems(Center)
			row.Children(func() {
				Text(c, "小助手").Grow(1)
				chev := ButtonBase(c).Label("展开会话").Size(22, 22).Shrink(0).Center()
				chev.Children(func() { Icon(c, nil).FontSize(14) })
				if chev.Clicked() {
					inner++
				}
			})
			if row.Clicked() {
				outer++
			}
		})
	}, 300, 200)
	tt.Frame()
	if err := tt.Click("展开会话"); err != nil {
		t.Fatalf("click inner: %v", err)
	}
	tt.Frame()
	if inner != 1 || outer != 0 {
		t.Fatalf("inner=%d outer=%d", inner, outer)
	}
}

func TestSidebarLayout(t *testing.T) {
	tt := NewTester(func(c *Context) {
		Row(c).Fill().AlignItems(Stretch).Children(func() {
			Row(c).Width(240).Shrink(0).Children(func() {
				Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					Column(c).Fill().Children(func() {
						Text(c, "头部")
			Scroll(c).Grow(1).Basis(0).Children(func() {
				Column(c).Children(func() { Text(c, "机器人行") })
			})
						Text(c, "底部")
					})
				})
			})
			Column(c).Grow(1).Children(func() { Text(c, "对话") })
		})
	}, 980, 760)
	tt.Frame()
	for _, name := range []string{"头部", "机器人行", "底部"} {
		info, ok := tt.Access(name)
		t.Logf("%s ok=%v bounds=%+v", name, ok, info.Bounds)
	}
}

func TestClickInputThenType(t *testing.T) {
	draft := ""
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			Row(c).Height(32).AlignItems(Center).Children(func() {
				TextInputBase(c, &draft).Grow(1).Basis(0).Label("搜索设置").Placeholder("搜索设置")
			})
			Text(c, "结果")
		})
	}, 400, 300)
	tt.Frame()
	if err := tt.Click("搜索设置"); err != nil {
		t.Fatal(err)
	}
	tt.Type("主题色")
	tt.Frame()
	if draft != "主题色" {
		t.Fatalf("draft=%q focused=%v", draft, tt.Focused("搜索设置"))
	}
}

func TestEscapeInInputShortcut(t *testing.T) {
	draft := "登录"
	esc := 0
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			in := TextInputBase(c, &draft).Label("搜索")
			if in.Focused() && c.Shortcut(0, KeyEscape) {
				esc++
				draft = ""
			}
		})
	}, 400, 300)
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, KeyEscape)
	tt.Frame()
	if esc != 1 || draft != "" {
		t.Fatalf("esc=%d draft=%q focused=%v", esc, draft, tt.Focused("搜索"))
	}
}
