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

// TestShortcutConsumedOncePerFrame 守住一次按键只被一个查询者消费:
// 同帧两个 Esc 查询(清词+退出、开确认框+弹窗自关)不能连环触发。
func TestShortcutConsumedOncePerFrame(t *testing.T) {
	first, second := 0, 0
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			if c.Shortcut(0, KeyEscape) {
				first++
			}
			if c.Shortcut(0, KeyEscape) {
				second++
			}
			Text(c, "内容")
		})
	}, 400, 300)
	tt.Frame()
	tt.Key(0, KeyEscape)
	tt.Frame()
	if first != 1 || second != 0 {
		t.Fatalf("first=%d second=%d,一次 Esc 只应被消费一次", first, second)
	}
}

// TestFocusNewlyMountedInput 守住 Focus() 指向本帧才挂载的输入框
// (侧栏收起时 Ctrl+K 展开并聚焦搜索)也能兑现,而不是等第二次请求。
func TestFocusNewlyMountedInput(t *testing.T) {
	open, req := false, false
	draft := ""
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			b := ButtonBase(c).Label("展开")
			b.Children(func() { Text(c, "展开") })
			if b.Clicked() {
				open, req = true, true
			}
			if open {
				in := TextInputBase(c, &draft).Label("搜索")
				if req {
					in.Focus()
					req = false
				}
			}
		})
	}, 400, 300)
	tt.Frame()
	if err := tt.Click("展开"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("搜索") {
		t.Fatal("新挂载输入框应拿到 Focus() 请求的焦点")
	}
}

// TestFocusRestoredToRootAfterUnmount 守住聚焦元素被卸载后焦点还给
// 根容器:关抽屉/点菜单项后 Esc、Ctrl+K 等全局快捷键仍可达。
func TestFocusRestoredToRootAfterUnmount(t *testing.T) {
	open := true
	esc := 0
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			if c.Shortcut(0, KeyEscape) {
				esc++
			}
			if open {
				b := ButtonBase(c).Label("收起")
				b.Children(func() { Text(c, "收起") })
				if b.Clicked() {
					open = false
				}
			}
			Text(c, "内容")
		})
	}, 400, 300)
	tt.Frame()
	if err := tt.Click("收起"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, KeyEscape)
	tt.Frame()
	if esc != 1 {
		t.Fatalf("聚焦按钮卸载后 Esc 应经根容器到达,esc=%d", esc)
	}
}
