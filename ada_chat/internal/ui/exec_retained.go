package ui

// 机器人模式轮次真保留式(批1 对话极简化):对话区只留先回复
// (执行中)、冒泡待处理、子代理/后台状态一行与完成后的结论
// +待办+风险;极简不藏关键信息——结论默认展示首段多句,
// 完整回复里的待办/选项/修复方向/清单等关键段默认摘录进
// 对话区,完整回复长于结论时另留「展开完整回复」页内展开,
// 不弹窗。契约核对/验证/改动/产物/用量/过程/回顾全部进
// 检查器一级轮次详情(bg_exec_retained),对话区不再渲染。
// AGENT 轮次不走这里,过程折叠/核对行保持原样不被误伤。

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// foldSnap 是一行折叠状态的快照(契约核对/验证/AGENT 核对)。
type foldSnap struct {
	Section string
	Title   string
	Summary string
	Tone    int
	Open    bool
	Lines   []string
}

// reportSnap 是对话区极简汇报快照:结论(首段多句)/关键段
// 摘录/产出文件清单/待办/风险进对话,其余段(核对/验证/
// 改动/插件段/用量)只在一级详情折算。Conclusion/KeyText
// 已把产出文件名链成 ada-file:N。KeyText 是完整回复里待办/
// 选项/修复方向/清单等关键段的默认摘录(极简不藏关键信息,
// 展开完整回复时让位给全文不重复)。FullText 是结论下可
// 展开的完整回复(同口径链文件),仅当完整回复长于结论展示
// 或含清单/枚举时折算,短回复为空、不出现多余入口;FullOpen
// 进快照,展开态变化才触发重建(快照 DeepEqual 门控,见
// rkit.Bridge)。
type reportSnap struct {
	Conclusion string
	KeyText    string
	FullText   string
	FullOpen   bool
	Outputs    []outputFileSnap
	Todos      []string
	RiskLines  []string
}

func (u *UI) foldSnapOf(m *app.Message, section, title, summary string,
	tone int, lines []string) *foldSnap {
	return &foldSnap{
		Section: section, Title: title, Summary: summary, Tone: tone,
		Open:  u.reportOpen[fmt.Sprintf("%d:%s", m.ID, section)],
		Lines: lines,
	}
}

func (u *UI) reportSnapOf(sess *app.Session, m *app.Message) *reportSnap {
	r := m.Report
	if r == nil {
		return nil
	}
	workspace, workbench := "", ""
	if bot := u.botForSession(sess); bot != nil {
		workspace = u.App.EffectiveWorkspace(bot)
	}
	if sess != nil {
		workbench = u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
	}
	outputs := outputFilesOf(r, workspace, workbench)
	conclusion := reportConclusionText(r)
	full := fullReplyTextOf(m)
	display := displayConclusionText(full, conclusion)
	snap := &reportSnap{
		Conclusion: linkifyConclusion(display, outputs),
		Outputs:    outputs,
		Todos:      reportTodos(r),
		RiskLines:  reportRiskLines(r, m),
	}
	if key := keyReplyExcerpt(full, display, snap.Todos); key != "" {
		snap.KeyText = linkifyConclusion(key, outputs)
	}
	if fullReplyNeedsExpand(full, display) {
		snap.FullText = linkifyConclusion(full, outputs)
		snap.FullOpen = u.reportOpen[fmt.Sprintf("%d:full-reply", m.ID)]
	}
	return snap
}

// displayConclusionText 是对话区默认结论:完整回复首段多句
// (至多 3 句/360 字),不再只首句藏后续判断;首段是清单或
// 与存量结论不同源时退回存量结论。
func displayConclusionText(full, conclusion string) string {
	full = strings.TrimSpace(full)
	if full == "" {
		return conclusion
	}
	first := strings.TrimSpace(strings.Split(full, "\n\n")[0])
	// 剥段名标题/标签行(结论/汇报/总结)。
	var kept []string
	for _, line := range strings.Split(first, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(
			strings.TrimSpace(line), "#>*-•· \t"))
		t = strings.TrimSpace(strings.Trim(t, "*"))
		if t == "结论" || t == "汇报" || t == "总结" {
			continue
		}
		for _, lb := range []string{"结论", "汇报", "总结"} {
			for _, sep := range []string{"：", ":"} {
				if strings.HasPrefix(t, lb+sep) {
					t = strings.TrimSpace(strings.TrimPrefix(t, lb+sep))
				}
			}
		}
		if t != "" {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 || hasReplyList(strings.Join(kept, "\n")) {
		return conclusion
	}
	joined := strings.Join(kept, " ")
	// 与存量结论同源(归一化互含)才升级展示,不同源不冒充。
	nj, nc := normalizeReplyText(joined), normalizeReplyText(conclusion)
	if nc != "" && !strings.Contains(nj, nc) && !strings.Contains(nc, nj) {
		return conclusion
	}
	// 至多 3 句。
	sentences, count := []rune(joined), 0
	for i, r := range sentences {
		if r == '。' || r == '！' || r == '？' {
			count++
			if count == 3 {
				joined = string(sentences[:i+1])
				break
			}
		}
	}
	if len([]rune(joined)) > 360 {
		joined = string([]rune(joined)[:360]) + "…"
	}
	if len([]rune(joined)) <= len([]rune(conclusion)) {
		return conclusion
	}
	return joined
}

// keyReplyMarkers 是关键段标记:用户要行动/拍板的内容默认
// 进对话区,不藏进检查器详情。
var keyReplyMarkers = []string{
	"修复方向", "选项", "三选一", "二选一", "请选择", "请确认",
	"需要你决定", "需要你确认", "待你确认", "下一步", "建议",
	"待办", "待处理", "后续", "方案",
}

// keyReplySkipLabels 是已在别处展示的汇报段:核对/验证/改动/
// 产物/用量进详情,风险/待办(已有 Todos 时)对话区另有行。
var keyReplySkipLabels = []string{
	"契约核对", "验证", "改动", "产物", "用量", "成本", "风险",
}

// keyReplyExcerpt 从完整回复摘关键段:含关键标记的段、清单
// 段(≥2 条目)、关键标题的下一段,默认展示;与结论/待办
// 重复的段不重复。总量封顶 14 行/900 字,超出以省略号明示
// 还有全文可展开。
func keyReplyExcerpt(full, display string, todos []string) string {
	full = strings.TrimSpace(full)
	if full == "" {
		return ""
	}
	nd := normalizeReplyText(display)
	todoText := normalizeReplyText(strings.Join(todos, " "))
	var kept []string
	lines, runes := 0, 0
	prevKeyHeading := false
	for _, block := range strings.Split(full, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		nb := normalizeReplyText(block)
		if nb == "" || (nd != "" && strings.Contains(nd, nb)) {
			prevKeyHeading = false
			continue
		}
		// 已在别处展示的段不摘(段名开头判定)。
		skip := false
		for _, lb := range keyReplySkipLabels {
			if strings.HasPrefix(strings.TrimLeft(block, "#>*-•· \t"), lb) {
				skip = true
			}
		}
		if skip {
			prevKeyHeading = false
			continue
		}
		hasMarker := false
		for _, mk := range keyReplyMarkers {
			if strings.Contains(block, mk) {
				hasMarker = true
				break
			}
		}
		isList := hasReplyList(block)
		// 待办段与 Todos 行重复时不重复摘。
		if hasMarker && todoText != "" &&
			(strings.Contains(todoText, nb) || strings.Contains(nb, todoText)) &&
			!isList {
			prevKeyHeading = false
			continue
		}
		if !hasMarker && !isList && !prevKeyHeading {
			continue
		}
		prevKeyHeading = hasMarker && !isList &&
			len([]rune(block)) <= 40
		for _, line := range strings.Split(block, "\n") {
			if lines >= 14 || runes >= 900 {
				kept = append(kept, "…")
				return strings.Join(kept, "\n")
			}
			kept = append(kept, line)
			lines++
			runes += len([]rune(line))
		}
		kept = append(kept, "")
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// fullReplyTextOf 取完整回复:与结论同源的正文全文(m.Text
// 剥先回复前缀,口径同 app buildExecReport);最终正文段更长
// 时取它(旧记录/恢复态全文可能只剩在 Parts 里)。
func fullReplyTextOf(m *app.Message) string {
	stripAck := func(text string) string {
		text = strings.TrimSpace(text)
		if ack := strings.TrimSpace(m.Ack); ack != "" && !m.AckFallback &&
			strings.HasPrefix(text, ack) {
			text = strings.TrimSpace(strings.TrimPrefix(text, ack))
		}
		return text
	}
	full := stripAck(m.Text)
	if final, ok := finalTextOf(m); ok {
		if final = stripAck(final); len([]rune(final)) > len([]rune(full)) {
			full = final
		}
	}
	return full
}

// fullReplyNeedsExpand 判定结论下要不要留「展开完整回复」:
// 完整回复里有结论没展示的内容(归一化后隐藏部分≥4 字,
// 滤掉标签/标点/markdown 噪声)才留;清单/枚举被结论压成
// 一段时即使内容都在也留,展开看原清单排版。短回复与结论
// 等同(或结论已含清单排版)不留多余入口。
func fullReplyNeedsExpand(full, conclusion string) bool {
	nf := normalizeReplyText(full)
	if nf == "" {
		return false
	}
	nc := normalizeReplyText(conclusion)
	hidden := nf
	switch {
	case nc != "" && strings.Contains(nf, nc):
		hidden = strings.Replace(nf, nc, "", 1)
	case nc != "" && strings.Contains(nc, nf):
		hidden = ""
	}
	if len([]rune(hidden)) >= 4 {
		return true
	}
	return hasReplyList(full) && !hasReplyList(conclusion)
}

// normalizeReplyText 归一化比对:只留字母/数字,标点、空格、
// markdown 标记差异不算不同内容。
func normalizeReplyText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hasReplyList 报告文本是否含清单/枚举(≥2 行条目):项目
// 符号、编号(1. / 1、/ 一、,小数不是编号)、表格行。
func hasReplyList(text string) bool {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if isReplyListLine(line) {
			n++
			if n >= 2 {
				return true
			}
		}
	}
	return false
}

func isReplyListLine(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	for _, p := range []string{"- ", "* ", "+ ", "• ", "· "} {
		if strings.HasPrefix(t, p) && strings.TrimSpace(t[len(p):]) != "" {
			return true
		}
	}
	if strings.HasPrefix(t, "|") && strings.Count(t, "|") >= 2 &&
		strings.Trim(t, "|-: ") != "" {
		return true
	}
	// 编号:阿拉伯/中文数字 + 分隔符 + 内容。
	runes := []rune(t)
	i := 0
	for i < len(runes) && unicode.IsDigit(runes[i]) {
		i++
	}
	if i == 0 {
		for i < len(runes) && strings.ContainsRune("一二三四五六七八九十百", runes[i]) {
			i++
		}
	}
	if i == 0 || i >= len(runes) {
		return false
	}
	sep := runes[i]
	if sep != '.' && sep != '、' && sep != ')' && sep != '）' && sep != '．' {
		return false
	}
	rest := strings.TrimSpace(string(runes[i+1:]))
	if rest == "" {
		return false
	}
	// 「3.5倍」是小数不是编号。
	if sep == '.' && unicode.IsDigit([]rune(rest)[0]) {
		return false
	}
	return true
}

// reportFoldRetained 画一行折叠状态:状态点+段名+摘要+展开
// 入口,点开页内展开证据,不弹窗。默认折叠。
func (br *transcriptBridge) reportFoldRetained(u *UI, msgID int, f *foldSnap) {
	if f == nil {
		return
	}
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		rkit.Divider(tk)
		label := "展开" + f.Title
		act := "展开 ›"
		if f.Open {
			label = "收起" + f.Title
			act = "收起 ‹"
		}
		rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
			u.toggleReportOpen(msgID, f.Section)
			br.inv()
		}).Style(
			s.Width(s.Fill), s.PaddingY(spaceXS), s.Gap(spaceMD),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Of(
					s.Background(t.FillTertiary), s.Radius(6)))
			}),
		).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					dot := t.TextTertiary
					switch f.Tone {
					case reportToneAmber:
						dot = t.Warning
					case reportToneError:
						dot = t.Error
					}
					return s.Background(dot)
				}))
			ui.Text(f.Title).Style(s.FontSize(13),
				s.FontWeight(s.Weight(500)), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(f.Summary).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(act).Style(s.FontSize(fontCaption), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		if f.Open {
			for _, line := range f.Lines {
				ui.Text("– "+line).Style(s.FontSize(13), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			}
		}
	})
}

// robotAssistantRetained 画机器人模式轮次(批1 极简):执行中
// 先回复+冒泡+状态一行;完成后只结论+待办+风险(+失败一行)。
// 先回复折叠行/汇报卡头/查看过程已整删,全量在检查器一级详情。
// 子代理/后台状态行即 robotStatusRowRetained,数据在
// messageSnap.StatusLabel,点击直达本轮一级详情。
func (br *transcriptBridge) robotAssistantRetained(u *UI, row messageSnap) {
	tk := br.Tk
	if row.Streaming && row.Ack != "" {
		ui.Text(row.Ack).Style(s.FontSize(14), s.LineHeight(1.55),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
	}
	for _, line := range row.BubbleLines {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Icon(lucide.CircleAlert()).Style(s.Width(13), s.Height(13),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Warning }))
			ui.Text(line).Style(s.FontSize(fontCaption),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		})
	}
	switch {
	case row.Streaming:
		br.robotStatusRowRetained(u, row)
	case row.Report != nil:
		br.robotConclusionRetained(u, row)
	default:
		br.finalTextRetained(row)
	}
	if row.NoticeLabel != "" {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
				s.NoShrink(true),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			ui.Text(row.NoticeLabel).Style(s.FontSize(fontCaption),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	}
}

// robotConclusionRetained 是完成后的极简结论:结论一段无标题
// (产出文件名内联链接,单击打开/右键文件菜单)+完整回复
// 展开入口(长于结论/含清单时,页内展开完整 Markdown,可
// 收起,不弹窗)+产出文件清单+待办一行、风险逐行(用户要
// 行动的留在对话),其余进详情。左缘 2px 靛蓝脊线是设计稿
// v2 的唯一记忆点:靛蓝只出现在模式/未读/运行点/结论脊线。
func (br *transcriptBridge) robotConclusionRetained(u *UI, row messageSnap) {
	tk := br.Tk
	snap := row.Report
	if snap == nil {
		return
	}
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start),
		s.Padding(style.Pad(0, 0, 0, space10)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 0, 2)),
				s.BorderColor(t.Primary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		if snap.Conclusion != "" {
			markdownRetained(tk, snap.Conclusion,
				u.conclusionProps(br.hostCtx, snap.Outputs))
		}
		// 关键段默认展示(待办/选项/修复方向/清单),展开
		// 完整回复时让位给全文,不重复一份。
		if snap.KeyText != "" && !snap.FullOpen {
			markdownRetained(tk, snap.KeyText,
				u.conclusionProps(br.hostCtx, snap.Outputs))
		}
		if snap.FullText != "" {
			label := "展开完整回复 ›"
			if snap.FullOpen {
				label = "收起完整回复 ‹"
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).
				Children(func() {
					textActionRetained(tk, label, false, func() {
						u.toggleReportOpen(row.ID, "full-reply")
						br.inv()
					})
				})
			if snap.FullOpen {
				markdownRetained(tk, snap.FullText,
					u.conclusionProps(br.hostCtx, snap.Outputs))
			}
		}
		br.outputListRetained(u, row.ID, snap.Outputs)
		if len(snap.Todos) > 0 {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start),
				s.Width(s.Fill)).Children(func() {
				ui.Text("待办").Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(strings.Join(snap.Todos, " · ")).Style(
					s.FontSize(13), s.LineHeight(1.5),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		}
		for _, line := range snap.RiskLines {
			line = strings.TrimSpace(line)
			if line == "" || line == "无" || line == "无记录" {
				continue
			}
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start),
				s.Width(s.Fill)).Children(func() {
				ui.Text("风险").Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.WarningText
					}))
				ui.Text(line).Style(s.FontSize(13), s.LineHeight(1.5),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		}
	})
}

// robotStatusRowRetained 是执行中状态行(批3 收敛为一行
// 入口):状态点+后台规模一行+「在检查器查看 ›」,整行可点
// 直达检查器运行页签本轮一级详情;活动/已用时/停止在
// 头部下状态条,不重复。
func (br *transcriptBridge) robotStatusRowRetained(u *UI, row messageSnap) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label("在检查器查看").OnClick(func() {
		if sess := u.App.Current(); sess != nil {
			for _, m := range sess.Messages {
				if m != nil && m.ID == row.ID {
					u.openTurnDetail(sess, m)
					break
				}
			}
		}
		br.inv()
	}).Style(
		s.Width(s.Fill), s.Gap(spaceLG), s.Radius(6),
		s.Padding(style.Pad(spaceSM, spaceMD)),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainerSecondary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(t.FillTertiary)))
		}),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
			s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Warning }))
		ui.Text(row.StatusLabel).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Text("在检查器查看 ›").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.PrimaryText
			}))
	})
}
