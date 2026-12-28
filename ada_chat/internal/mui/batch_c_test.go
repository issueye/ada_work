package mui

import (
	"fmt"
	"testing"
)

// 批 C 量化场景:200 行消息式列表,每行按钮+标题+正文,行查
// Hovered 定背景;流式帧只有末行正文变化,其余行描述不变。
func batchCScene(rows int, stream *int, viewRuns *int) func(c *Context) {
	return func(c *Context) {
		*viewRuns++
		Column(c).Fill().Children(func() {
			Scroll(c).Grow(1).Basis(0).Children(func() {
				Column(c).Children(func() {
					for i := 0; i < rows; i++ {
						c.Key(i)
						row := ButtonBase(c).Label(fmt.Sprintf("行%d", i)).Row().Height(40).AlignItems(Center).Padding(8)
						if row.Hovered() {
							row.Background(Hex("#EEEEEE"))
						}
						body := "正文内容不变"
						if i == rows-1 {
							body = fmt.Sprintf("流式正文 %d", *stream)
						}
						row.Children(func() {
							Text(c, fmt.Sprintf("标题%d", i)).Grow(1)
							Text(c, body)
						})
					}
				})
			})
		})
	}
}

func BenchmarkBatchCStreamFrame(b *testing.B) {
	stream, runs := 0, 0
	tt := NewTester(batchCScene(200, &stream, &runs), 900, 700)
	tt.Frame()
	tt.Frame()
	base := tt.c.stats
	baseRuns := runs
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stream++
		tt.Frame()
	}
	b.StopTimer()
	s := tt.c.stats
	b.ReportMetric(float64(s.nodes-base.nodes)/float64(b.N), "nodes/frame")
	b.ReportMetric(float64(s.propsSet-base.propsSet)/float64(b.N), "propsSet/frame")
	b.ReportMetric(float64(s.propsSkip-base.propsSkip)/float64(b.N), "propsSkip/frame")
	b.ReportMetric(float64(runs-baseRuns)/float64(b.N), "viewRuns/frame")
}

// TestBatchCPropsSkip 守住等值 props 不下发:200 行流式帧只有末行
// 及其祖先链变化,propsSet 应远小于节点总数;且变化真的到达界面。
func TestBatchCPropsSkip(t *testing.T) {
	stream, runs := 0, 0
	tt := NewTester(batchCScene(200, &stream, &runs), 900, 700)
	tt.Frame()
	tt.Frame()
	base := tt.c.stats
	stream++
	tt.Frame()
	s := tt.c.stats
	nodes := s.nodes - base.nodes
	set := s.propsSet - base.propsSet
	skip := s.propsSkip - base.propsSkip
	t.Logf("nodes=%d propsSet=%d propsSkip=%d", nodes, set, skip)
	if set > nodes/10 {
		t.Fatalf("propsSet=%d nodes=%d,等值节点应跳过下发", set, nodes)
	}
	if skip == 0 {
		t.Fatal("propsSkip 应 >0")
	}
}

// TestBatchCHoverBumpOnlyQueried 守住悬停只为查过 Hovered 的节点
// 重跑全帧:指针扫过未查询行不 bump,扫过已查询行 bump 且背景生效。
func TestBatchCHoverBumpOnlyQueried(t *testing.T) {
	runs := 0
	tt := NewTester(func(c *Context) {
		runs++
		Column(c).Fill().Children(func() {
			for i := 0; i < 20; i++ {
				c.Key(i)
				row := ButtonBase(c).Label(fmt.Sprintf("项%d", i)).Row().Height(30).AlignItems(Center)
				if i < 3 && row.Hovered() {
					row.Background(Hex("#DDDDDD"))
				}
				row.Children(func() { Text(c, fmt.Sprintf("项%d", i)) })
			}
		})
	}, 400, 700)
	tt.Frame()
	tt.Frame()
	baseRuns := runs
	baseBump := tt.c.stats.hoverBump
	// 扫过未查询的 10..19 行(每行高 30,中心 y=30*i+15)。
	for i := 10; i < 20; i++ {
		tt.Move(100, float32(30*i+15))
		tt.t.Frame()
	}
	unqueriedRuns := runs - baseRuns
	unqueriedBumps := tt.c.stats.hoverBump - baseBump
	t.Logf("未查询行扫过: viewRuns=%d hoverBump=%d", unqueriedRuns, unqueriedBumps)
	if unqueriedBumps != 0 || unqueriedRuns != 0 {
		t.Fatalf("未查询 Hovered 的行悬停不应重跑全帧: runs=%d bumps=%d", unqueriedRuns, unqueriedBumps)
	}
	// 扫到已查询行:应 bump 重跑。
	tt.Move(100, 15)
	tt.t.Frame()
	if tt.c.stats.hoverBump == baseBump {
		t.Fatal("已查询 Hovered 的行悬停应 bump")
	}
	if runs == baseRuns {
		t.Fatal("已查询行悬停后描述应重跑")
	}
}

func BenchmarkBatchCListFrame(b *testing.B) {
	described := 0
	ls := &ListState{FollowEnd: true}
	ls.Key = func(i int) any { return i }
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			List(c, ls, 1000, func(i int) {
				described++
				Row(c).Height(36).AlignItems(Center).Children(func() {
					Text(c, fmt.Sprintf("消息%d", i)).Grow(1)
					Text(c, "正文")
				})
			}).Grow(1).Basis(0)
		})
	}, 900, 700)
	tt.Frame()
	tt.Frame()
	described = 0
	base := tt.c.stats
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
	b.StopTimer()
	s := tt.c.stats
	b.ReportMetric(float64(described)/float64(b.N), "rowsDescribed/frame")
	b.ReportMetric(float64(s.nodes-base.nodes)/float64(b.N), "nodes/frame")
	b.ReportMetric(float64(s.propsSet-base.propsSet)/float64(b.N), "propsSet/frame")
}

// TestBatchCListWindow 守住长列表上限分页:1000 行只描述尾部窗口,
// 点「显示更早」展开一页,尾行始终在场。
func TestBatchCListWindow(t *testing.T) {
	described := map[int]bool{}
	ls := &ListState{FollowEnd: true}
	ls.Key = func(i int) any { return i }
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			List(c, ls, 1000, func(i int) {
				described[i] = true
				Row(c).Height(36).AlignItems(Center).Children(func() {
					Text(c, fmt.Sprintf("消息%d", i))
				})
			}).Grow(1).Basis(0)
		})
	}, 900, 700)
	tt.Frame()
	tt.Frame()
	t.Logf("首帧描述行数=%d", len(described))
	if len(described) > 301 {
		t.Fatalf("1000 行应只描述尾部窗口,实际 %d 行", len(described))
	}
	if !described[999] {
		t.Fatal("尾行必须描述(FollowEnd)")
	}
	if described[0] {
		t.Fatal("首行不应在窗口内")
	}
	// 展开一页:描述行数增加。
	before := len(described)
	described = map[int]bool{}
	if err := tt.Click("显示更早的消息"); err != nil {
		// 展开钮在列表顶部,FollowEnd 时滚在底部点不到:
		// 直接调状态展开再验描述范围。
		t.Logf("点击展开钮失败(预期可能): %v", err)
		ls.expandWindow()
		tt.Frame()
	} else {
		tt.Frame()
	}
	t.Logf("展开后描述行数=%d(展开前 %d)", len(described), before)
	if len(described) <= before {
		t.Fatal("展开后应描述更多行")
	}
}

// TestBatchCLatestCallback 守住 props 等值跳过不冻结回调:按钮
// 外观不变、onClick 捕获值逐帧变,点击必须执行本帧闭包。
func TestBatchCLatestCallback(t *testing.T) {
	val, got := 1, 0
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			b := ButtonBase(c).Label("执行").Row().Height(36)
			b.OnClick(func() { got = val })
			b.Children(func() { Text(c, "执行") })
		})
	}, 300, 200)
	tt.Frame()
	val = 42
	tt.Frame()
	tt.Frame()
	if err := tt.Click("执行"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got != 42 {
		t.Fatalf("got=%d want 42,回调被等值跳过冻结", got)
	}
}

// TestBatchCSwitchExternalToggle 守住开关外部改值仍同步
// (boolVal 值参与等值判定)且用户切换仍回写。
func TestBatchCSwitchExternalToggle(t *testing.T) {
	on := false
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			SwitchBase(c, &on).Label("开关")
		})
	}, 300, 200)
	tt.Frame()
	on = true
	tt.Frame()
	if !tt.Checked("开关") {
		t.Fatal("外部改 true 应同步到开关")
	}
	if err := tt.Click("开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if on {
		t.Fatal("用户切换应回写 false")
	}
}

// TestBatchCListExpandClick 守住展开钮真能点:无 FollowEnd 时
// 它在列表顶部可见,点击后窗口扩大一页。
func TestBatchCListExpandClick(t *testing.T) {
	described := map[int]bool{}
	ls := &ListState{}
	ls.Key = func(i int) any { return i }
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			List(c, ls, 1000, func(i int) {
				described[i] = true
				Row(c).Height(36).AlignItems(Center).Children(func() {
					Text(c, fmt.Sprintf("消息%d", i))
				})
			}).Grow(1).Basis(0)
		})
	}, 900, 700)
	tt.Frame()
	tt.Frame()
	before := len(described)
	described = map[int]bool{}
	if err := tt.Click("显示更早的消息"); err != nil {
		t.Fatalf("展开钮应可点: %v", err)
	}
	tt.Frame()
	tt.Frame()
	t.Logf("点击展开: 描述行数 %d -> %d", before, len(described))
	if len(described) <= before {
		t.Fatal("点击展开后应描述更多行")
	}
}
