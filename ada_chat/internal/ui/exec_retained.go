package ui

// 机器人模式轮次真保留式(批1 对话极简化):对话区只留先回复
// (执行中)、冒泡待处理、子代理/后台状态一行与完成后的结论
// +待办+风险;完整回复长于结论(或含清单/枚举)时结论下留
// 「展开完整回复」页内展开,不弹窗。契约核对/验证/改动/产物/
// 用量/过程/回顾全部进轮次详情弹窗(bg_exec_retained),
// 对话区不再渲染。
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

// reportSnap 是对话区极简汇报快照:结论/产出文件清单/待办/
// 风险进对话,其余段(核对/验证/改动/插件段/用量)只在
// 详情弹窗折算。Conclusion 已把产出文件名链成 ada-file:N。
// FullText 是结论下可展开的完整回复(同口径链文件),仅当
// 完整回复长于结论展示或含清单/枚举时折算,短回复为空、
// 不出现多余入口;FullOpen 进快照,展开态变化才触发重建
// (快照 DeepEqual 门控,见 rkit.Bridge)。
type reportSnap struct {
	Conclusion string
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
	snap := &reportSnap{
		Conclusion: linkifyConclusion(conclusion, outputs),
		Outputs:    outputs,
		Todos:      reportTodos(r),
		RiskLines:  reportRiskLines(r, m),
	}
	if full := fullReplyTextOf(m); fullReplyNeedsExpand(full, conclusion) {
		snap.FullText = linkifyConclusion(full, outputs)
		snap.FullOpen = u.reportOpen[fmt.Sprintf("%d:full-reply", m.ID)]
	}
	return snap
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
		ui.ButtonBase().Label(label).OnClick(func() {
			u.toggleReportOpen(msgID, f.Section)
			br.inv()
		}).Style(
			s.Width(s.Fill), s.PaddingY(spaceXS), s.Gap(spaceMD),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Of(
					s.Background(t.PrimaryFillQuaternary), s.Radius(6)))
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
// 先回复折叠行/汇报卡头/查看过程已整删,全量在检查器下钻。
// 子代理/后台状态行即 robotStatusRowRetained,数据在
// messageSnap.StatusLabel,点击直达本轮详情下钻。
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
// 行动的留在对话),其余进详情。
func (br *transcriptBridge) robotConclusionRetained(u *UI, row messageSnap) {
	tk := br.Tk
	snap := row.Report
	if snap == nil {
		return
	}
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		if snap.Conclusion != "" {
			markdownRetained(tk, snap.Conclusion,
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
// 直达检查器运行页签本轮详情下钻;活动/已用时/停止在
// 头部下状态条,不重复。
func (br *transcriptBridge) robotStatusRowRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.ButtonBase().Label("在检查器查看").OnClick(func() {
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
				s.Hover(s.Background(t.PrimaryFillQuaternary)))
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
