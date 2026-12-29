package main

import (
	"regexp"
	"strings"

	kit "github.com/Cyenoch/mygoui/uiarc"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 正文里的 markdown 表格在移动端自渲染：外部库的表格列宽按内容定宽，
// 窄屏下长单元格（常见是「结果」列）会被切断且无法滚动查看。这里把正文
// 按表格块切分，表格块用自有组件画（列宽按内容比例分配、单元格换行），
// 非表格段仍走 kit.MarkdownStream，标题/代码/列表等样式不变。

type mdTable struct {
	header []string
	aligns []string // "left" | "center" | "right"
	rows   [][]string
}

type mdSegment struct {
	index int
	text  string
	table *mdTable // 非 nil 时 text 为空
}

// markdownBody 是正文三处渲染入口（最终报告 / 过程正文块）共用的封装。
// 流式中表格要等分隔行完整才成形，之前按普通 markdown 显示；成形后
// 后续行逐行长出，不回退、不崩。段内容变化时 For 按下标重建该段，
// 未变化的段保持原样。
func markdownBody(source *ui.Signal[string], done *ui.Signal[bool]) {
	segments := ui.NewMemoFunc(func() []mdSegment {
		return splitMarkdownSegments(source.Get())
	}, nil)
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		ui.For(segments, func(seg mdSegment) int { return seg.index }, func(seg mdSegment) {
			if seg.table != nil {
				markdownTableView(seg.table)
				return
			}
			kit.MarkdownStream(seg.text, done, markdownOptions())
		})
	})
}

// markdownOptions 是正文 markdown 的统一选项。主题换成桌面灰阶
// 令牌同值(UI v2 批4:正文/次级/四级文字、靛蓝链接、面板档代码
// 底),并按移动端长报告调排版：正文 14.5/1.6、标题层次收紧但
// 分明、段距与列表缩进适配窄屏、行内代码（工具名/路径/提交号）
// 面板底色可辨认、长代码行换行不横向溢出。
func markdownOptions() kit.MarkdownOptions {
	th := kit.MarkdownTheme()
	ink := s.LightDark(s.Hex("#1B1B1E"), s.Hex("#D7D9DE"))
	secondary := s.LightDark(s.Hex("#62626A"), s.Hex("#A7ABB3"))
	muted := s.LightDark(s.Hex("#6E6E76"), s.Hex("#9BA0A8"))
	th.FontSize = 14.5
	th.LineHeight = 1.6
	th.Text = ink
	th.Muted = muted
	th.Strong = ink
	th.StrongWeight = s.Semibold
	th.Link = s.LightDark(s.Hex("#4653B8"), s.Hex("#9AA5FF"))
	th.Code = ink
	th.CodeBackground = surfaceMutedFill
	th.InlineCodeSize = 0.88
	th.CodeBlockBackground = surfaceMutedFill
	th.CodeBlockBorder = s.LightDark(s.Hex("#E4E4E7"), s.Hex("#28292E"))
	th.BlockSpacing = 0.85
	th.ItemSpacing = 0.35
	th.ListIndent = 1.4
	th.QuoteBar = s.LightDark(s.Hex("#DEDEE3"), s.Hex("#2E3036"))
	th.QuoteText = secondary
	th.Rule = s.LightDark(s.Hex("#E4E4E7"), s.Hex("#28292E"))
	sizes := [6]float32{1.35, 1.18, 1.06, 1.0, 0.95, 0.9}
	for i := range th.Headings {
		th.Headings[i].Size = sizes[i]
		th.Headings[i].Weight = s.Bold
		th.Headings[i].Color = ink
		th.Headings[i].Top = 1.1
		th.Headings[i].Bottom = 0.4
		th.Headings[i].Rule = i == 1
	}
	th.Headings[0].Top = 0.6
	return kit.MarkdownOptions{PreserveLineBreaks: true, WrapCode: true, Theme: th}
}

// splitMarkdownSegments 把正文切成普通段与表格段。代码围栏内的竖线行
// 不当表格；识别不了的残缺表格（分隔行未到、列数对不上）原样留在普通段。
func splitMarkdownSegments(text string) []mdSegment {
	lines := strings.Split(text, "\n")
	var segs []mdSegment
	var buf []string
	flush := func() {
		joined := strings.Trim(strings.Join(buf, "\n"), "\n")
		buf = nil
		if strings.TrimSpace(joined) == "" {
			return
		}
		segs = append(segs, mdSegment{index: len(segs), text: joined})
	}
	inFence := false
	fenceMark := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if mark, ok := fenceStart(line); ok {
			if !inFence {
				inFence, fenceMark = true, mark
			} else if mark == fenceMark {
				inFence = false
			}
			buf = append(buf, line)
			continue
		}
		if !inFence && i+1 < len(lines) {
			if tbl, consumed, ok := parseTable(lines[i:]); ok {
				flush()
				segs = append(segs, mdSegment{index: len(segs), table: tbl})
				i += consumed - 1
				continue
			}
		}
		buf = append(buf, line)
	}
	flush()
	if len(segs) == 0 && strings.TrimSpace(text) != "" {
		segs = append(segs, mdSegment{text: text})
	}
	return segs
}

func fenceStart(line string) (string, bool) {
	t := strings.TrimSpace(line)
	for _, mark := range []string{"```", "~~~"} {
		if strings.HasPrefix(t, mark) {
			return mark, true
		}
	}
	return "", false
}

var tableDelimiterCell = regexp.MustCompile(`^:?-+:?$`)

// parseTable 尝试把 lines 开头解析为 GFM 表格，返回表格与消费的行数。
func parseTable(lines []string) (*mdTable, int, bool) {
	if len(lines) < 2 || !strings.Contains(lines[0], "|") {
		return nil, 0, false
	}
	header := splitTableRow(lines[0])
	delim := splitTableRow(lines[1])
	if len(header) == 0 || len(delim) != len(header) {
		return nil, 0, false
	}
	aligns := make([]string, len(delim))
	for i, cell := range delim {
		cell = strings.TrimSpace(cell)
		if !tableDelimiterCell.MatchString(cell) {
			return nil, 0, false
		}
		switch {
		case strings.HasPrefix(cell, ":") && strings.HasSuffix(cell, ":"):
			aligns[i] = "center"
		case strings.HasSuffix(cell, ":"):
			aligns[i] = "right"
		default:
			aligns[i] = "left"
		}
	}
	for i := range header {
		header[i] = cleanCell(header[i])
	}
	tbl := &mdTable{header: header, aligns: aligns}
	consumed := 2
	for consumed < len(lines) {
		line := lines[consumed]
		if strings.TrimSpace(line) == "" || !strings.Contains(line, "|") {
			break
		}
		if _, isFence := fenceStart(line); isFence {
			break
		}
		cells := splitTableRow(line)
		row := make([]string, len(header))
		for i := range row {
			if i < len(cells) {
				row[i] = cleanCell(cells[i])
			}
		}
		tbl.rows = append(tbl.rows, row)
		consumed++
	}
	return tbl, consumed, true
}

// splitTableRow 按未转义、不在行内代码里的竖线切单元格。
func splitTableRow(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, `\|`) {
		t = strings.TrimSuffix(t, "|")
	}
	var cells []string
	var cur strings.Builder
	codeTicks := 0
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '\\' && i+1 < len(t) && t[i+1] == '|':
			cur.WriteByte('|')
			i++
		case c == '`':
			n := 1
			for i+n < len(t) && t[i+n] == '`' {
				n++
			}
			if codeTicks == 0 {
				codeTicks = n
			} else if n == codeTicks {
				codeTicks = 0
			}
			cur.WriteString(t[i : i+n])
			i += n - 1
		case c == '|' && codeTicks == 0:
			cells = append(cells, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	cells = append(cells, cur.String())
	return cells
}

var (
	cellImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	cellLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	cellHTML    = regexp.MustCompile(`<[^>]+>`)
	cellStrong  = regexp.MustCompile(`\*\*(.+?)\*\*`)
	cellStrongU = regexp.MustCompile(`__(.+?)__`)
	cellEm      = regexp.MustCompile(`\*([^*]+)\*`)
	cellStrike  = regexp.MustCompile(`~~(.+?)~~`)
	cellCode    = regexp.MustCompile("`([^`]+)`")
)

// cleanCell 把单元格里的行内 markdown 降为纯文本：表格自渲染不跑
// 完整 markdown，链接/加粗/行内代码只保留文字本身，避免标记裸露。
func cleanCell(raw string) string {
	t := strings.TrimSpace(raw)
	t = strings.ReplaceAll(t, "<br>", "\n")
	t = strings.ReplaceAll(t, "<br/>", "\n")
	t = cellImage.ReplaceAllString(t, "$1")
	t = cellLink.ReplaceAllString(t, "$1")
	t = cellStrong.ReplaceAllString(t, "$1")
	t = cellStrongU.ReplaceAllString(t, "$1")
	t = cellStrike.ReplaceAllString(t, "$1")
	t = cellEm.ReplaceAllString(t, "$1")
	t = cellCode.ReplaceAllString(t, "$1")
	t = cellHTML.ReplaceAllString(t, "")
	return strings.TrimSpace(t)
}

// columnWeights 按每列最长内容的显示宽度给 flex 权重：长列多分、
// 短列不被饿死，权重封顶避免一列独占。Basis(0)+Grow(权重) 即比例列宽。
func columnWeights(tbl *mdTable) []float32 {
	weights := make([]float32, len(tbl.header))
	for i, h := range tbl.header {
		weights[i] = float32(displayWidth(h))
	}
	for _, row := range tbl.rows {
		for i, cell := range row {
			if w := float32(displayWidth(cell)); w > weights[i] {
				weights[i] = w
			}
		}
	}
	for i := range weights {
		if weights[i] > 28 {
			weights[i] = 28
		}
		weights[i] += 4
	}
	return weights
}

// displayWidth 估算显示宽度：东亚宽字符按 2 计，其余按 1。
func displayWidth(text string) int {
	w := 0
	for _, r := range text {
		if r == '\n' {
			continue
		}
		if r >= 0x1100 && (r <= 0x115F || r >= 0x2E80) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

// markdownTableView 画一张表：≤4 列用比例列宽的真表格（单元格换行、
// 表头底色加粗、行分隔线）；>4 列在窄屏必然挤成竖条，改卡片堆叠——
// 每行一张卡，首列作标题，其余列「表头：值」逐行，内容不截断。
func markdownTableView(tbl *mdTable) {
	if len(tbl.header) > 4 {
		markdownTableCards(tbl)
		return
	}
	weights := columnWeights(tbl)
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Radius(12), s.Overflow(s.Clip),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		tableRowView(tbl.header, tbl.aligns, weights, true)
		for _, row := range tbl.rows {
			kit.Separator()
			tableRowView(row, tbl.aligns, weights, false)
		}
	})
}

func tableRowView(cells, aligns []string, weights []float32, header bool) {
	row := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start))
	if header {
		row.Style(s.Background(surfaceMutedFill))
	}
	row.Children(func() {
		for i, cell := range cells {
			style := []s.Attr{
				s.Grow(weights[i]), s.Basis(0), s.MinWidth(0),
				s.Padding(7, 8), s.FontSize(12.5), s.LineHeight(1.45),
				s.TextColor(s.Palette.Text),
			}
			if header {
				style = append(style, s.FontWeight(s.Semibold))
			}
			switch aligns[i] {
			case "center":
				style = append(style, s.TextAlign(s.Center))
			case "right":
				style = append(style, s.TextAlign(s.End))
			}
			ui.Text(cell).Style(style...)
		}
	})
}

func markdownTableCards(tbl *mdTable) {
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		for _, row := range tbl.rows {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(10, 12), s.Gap(4),
				s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				s.Background(s.Palette.Surface)).Children(func() {
				ui.Text(row[0]).Style(s.FontSize(13), s.FontWeight(s.Semibold),
					s.LineHeight(1.45), s.TextColor(s.Palette.Text), s.MinWidth(0))
				for i := 1; i < len(row); i++ {
					ui.Text(tbl.header[i]+"："+row[i]).Style(s.FontSize(12.5),
						s.LineHeight(1.5), s.TextColor(s.Palette.Text), s.MinWidth(0))
				}
			})
		}
	})
}
