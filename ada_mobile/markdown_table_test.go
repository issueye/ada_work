package main

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSplitMarkdownSegmentsTable(t *testing.T) {
	text := "结论：全部通过。\n\n| 项目 | 结果 |\n|---|---|\n| 构建 | 成功，产物已生成并校验签名 |\n| 测试 | 42 项全绿 |\n\n后续说明。"
	segs := splitMarkdownSegments(text)
	if len(segs) != 3 {
		t.Fatalf("应切成 文本/表格/文本 三段，实际 %d 段: %+v", len(segs), segs)
	}
	if segs[0].table != nil || !strings.Contains(segs[0].text, "结论") {
		t.Fatalf("首段应为结论文本: %+v", segs[0])
	}
	tbl := segs[1].table
	if tbl == nil || len(tbl.header) != 2 || tbl.header[1] != "结果" || len(tbl.rows) != 2 {
		t.Fatalf("表格段解析不对: %+v", tbl)
	}
	if tbl.rows[0][1] != "成功，产物已生成并校验签名" {
		t.Fatalf("结果单元格不对: %q", tbl.rows[0][1])
	}
	if segs[2].table != nil || !strings.Contains(segs[2].text, "后续说明") {
		t.Fatalf("末段应为说明文本: %+v", segs[2])
	}
}

func TestSplitMarkdownSegmentsEdgeCases(t *testing.T) {
	// 代码围栏里的竖线行不是表格。
	fenced := "```\n| a | b |\n|---|---|\n| 1 | 2 |\n```"
	if segs := splitMarkdownSegments(fenced); len(segs) != 1 || segs[0].table != nil {
		t.Fatalf("围栏内不应识别表格: %+v", segs)
	}
	// 流式中分隔行未到：整段按普通文本，不丢内容。
	partial := "| 项目 | 结果 |\n|---"
	if segs := splitMarkdownSegments(partial); len(segs) != 1 || segs[0].table != nil ||
		!strings.Contains(segs[0].text, "结果") {
		t.Fatalf("未闭合表格应回退普通段: %+v", segs)
	}
	// 列数对不上的分隔行不是表格（可能是分隔线）。
	if segs := splitMarkdownSegments("a | b\n---"); len(segs) != 1 || segs[0].table != nil {
		t.Fatalf("列数不符不应识别表格: %+v", segs)
	}
	// 转义竖线与行内代码里的竖线不切列；对齐标记保留。
	segs := splitMarkdownSegments("| 名称 | 命令 | 值 |\n|:--|:-:|--:|\n| a\\|b | `x|y` | **3** |")
	if len(segs) != 1 || segs[0].table == nil {
		t.Fatalf("应识别为一张表: %+v", segs)
	}
	tbl := segs[0].table
	if tbl.aligns[0] != "left" || tbl.aligns[1] != "center" || tbl.aligns[2] != "right" {
		t.Fatalf("对齐解析不对: %v", tbl.aligns)
	}
	if tbl.rows[0][0] != "a|b" || tbl.rows[0][1] != "x|y" || tbl.rows[0][2] != "3" {
		t.Fatalf("单元格清理不对: %v", tbl.rows[0])
	}
	// 行列数不足补空、多余截断，不崩。
	segs = splitMarkdownSegments("| a | b |\n|---|---|\n| 1 |\n| 1 | 2 | 3 |")
	tbl = segs[0].table
	if tbl.rows[0][1] != "" || len(tbl.rows[1]) != 2 {
		t.Fatalf("行补齐/截断不对: %v", tbl.rows)
	}
	// 链接与图片降为文字。
	if got := cleanCell("[文档](https://example.com) ![图](x.png)"); got != "文档 图" {
		t.Fatalf("链接/图片清理不对: %q", got)
	}
}

func TestColumnWeightsProportional(t *testing.T) {
	tbl := &mdTable{
		header: []string{"项目", "结果"},
		rows:   [][]string{{"构建", "成功，产物已生成并通过全部校验与签名验证流程"}},
	}
	w := columnWeights(tbl)
	if w[1] <= w[0]*1.5 {
		t.Fatalf("长列权重应明显大于短列: %v", w)
	}
	if w[1] > 32 {
		t.Fatalf("权重应封顶避免独占: %v", w)
	}
}

// TestMarkdownTableNarrow320 模拟截图场景：320 窄屏下结果列长文本
// 必须换行完整显示、右缘不越界，而不是被切断。
func TestMarkdownTableNarrow320(t *testing.T) {
	long := "成功，产物已生成并通过全部校验，签名验证与完整性检查均无异常记录"
	source := ui.NewSignal("验证结论如下。\n\n| 项目 | 结果 |\n|---|---|\n| 构建 | " + long + " |\n| 测试 | 全绿 |")
	done := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14)).Children(func() {
			markdownBody(source, done)
		})
	}, 320, 700, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	shotUI(t, tt, "mobile-markdown-table-320.png")

	for _, cell := range []string{"项目", "结果", "构建", long, "全绿"} {
		rect, ok := tt.Find(cell)
		if !ok {
			t.Fatalf("320 窄屏找不到单元格 %q，文本: %v", cell, tt.Texts())
		}
		if rect.X < -0.5 || rect.X+rect.W > 320.5 {
			t.Errorf("单元格 %q 横向越界（会被切断）: %+v", cell, rect)
		}
	}
	// 长结果列应换行成多行（单行高约 12.5*1.45+14≈32），而不是单行截断。
	rect, _ := tt.Find(long)
	if rect.H < 50 {
		t.Errorf("长单元格应换行多行，实际高度 %.0f: %+v", rect.H, rect)
	}
	// 结果列应比项目列宽（比例列宽）。
	head, _ := tt.Find("项目")
	if rect.W <= head.W {
		t.Errorf("结果列应宽于项目列: 结果 %.0f 项目 %.0f", rect.W, head.W)
	}
}

// TestMarkdownTableCardsManyColumns 超过 4 列改卡片堆叠，320 下不越界。
func TestMarkdownTableCardsManyColumns(t *testing.T) {
	source := ui.NewSignal("| 名称 | 状态 | 耗时 | 负责人 | 备注 |\n|---|---|---|---|---|\n| 构建流水线 | 成功 | 3分12秒 | 张三 | 产物已上传到制品库并完成签名校验 |")
	done := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14)).Children(func() {
			markdownBody(source, done)
		})
	}, 320, 700, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	shotUI(t, tt, "mobile-markdown-table-cards-320.png")
	for _, want := range []string{"构建流水线", "状态：成功", "备注：产物已上传到制品库并完成签名校验"} {
		rect, ok := tt.Find(want)
		if !ok {
			t.Fatalf("卡片堆叠找不到 %q，文本: %v", want, tt.Texts())
		}
		if rect.X+rect.W > 320.5 {
			t.Errorf("卡片行 %q 越界: %+v", want, rect)
		}
	}
}

// TestMarkdownBodyStreamingTable 流式中表格从残缺到完整不崩、不丢字。
func TestMarkdownBodyStreamingTable(t *testing.T) {
	source := ui.NewSignal("开始验证。\n\n| 项目 | 结果 |\n|---")
	done := ui.NewSignal(false)
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14)).Children(func() {
			markdownBody(source, done)
		})
	}, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	source.Set("开始验证。\n\n| 项目 | 结果 |\n|---|---|\n| 构建 | 成功 |")
	tt.Frame()
	if _, ok := tt.Find("成功"); !ok {
		t.Fatalf("流式成形后应显示表格单元格，文本: %v", tt.Texts())
	}
	source.Set("开始验证。\n\n| 项目 | 结果 |\n|---|---|\n| 构建 | 成功 |\n| 测试 | 全绿 |\n\n全部完成。")
	done.Set(true)
	tt.Frame()
	for _, want := range []string{"全绿"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("完成后应显示 %q，文本: %v", want, tt.Texts())
		}
	}
	if !hasTextContaining(tt, "全部") {
		t.Fatalf("表后文本丢失: %v", tt.Texts())
	}
}

// TestMarkdownReportThemeAndNarrow320 验证报告类长输出排版：主题参数
// （正文/标题层次/段距/代码换行）与 320 窄屏下标题、行内代码、长代码
// 行不横向溢出。
func TestMarkdownReportThemeAndNarrow320(t *testing.T) {
	opts := markdownOptions()
	if !opts.WrapCode || opts.Theme == nil {
		t.Fatal("报告主题应开启长代码换行并带自定义 Theme")
	}
	th := opts.Theme
	if th.FontSize != 14.5 || th.LineHeight != 1.6 || th.BlockSpacing != 0.85 {
		t.Fatalf("正文排版参数不对: %+v", th)
	}
	if !(th.Headings[0].Size > th.Headings[1].Size && th.Headings[1].Size > th.Headings[2].Size) {
		t.Fatalf("标题层次应逐级减小: %v %v %v",
			th.Headings[0].Size, th.Headings[1].Size, th.Headings[2].Size)
	}

	report := "## 结论\n\n全部通过，提交 `0bb1b34` 已落盘。\n\n## 验证\n\n" +
		"- `go test ./...` 全绿\n- 工具 `search_files` 与路径 `ada_mobile/view_chat.go` 已核对\n\n" +
		"| 项目 | 结果 |\n|---|---|\n| 构建 | 成功 |\n\n" +
		"```\nvery_long_command_line_that_must_wrap_instead_of_overflowing_the_narrow_screen_width\n```\n\n" +
		"## 待办\n\n真机复测窄屏表格与复制按钮位置。"
	source := ui.NewSignal(report)
	done := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14)).Children(func() {
			markdownBody(source, done)
		})
	}, 320, 900, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	shotUI(t, tt, "mobile-markdown-report-320.png")
	for _, want := range []string{"结论", "验证", "待办", "成功"} {
		rect, ok := tt.Find(want)
		if !ok {
			t.Fatalf("报告找不到 %q，文本: %v", want, tt.Texts())
		}
		if rect.X+rect.W > 320.5 {
			t.Errorf("报告元素 %q 横向越界: %+v", want, rect)
		}
	}
	if !hasTextContaining(tt, "0bb1b34") || !hasTextContaining(tt, "search_files") {
		t.Fatalf("行内代码内容丢失: %v", tt.Texts())
	}
}
