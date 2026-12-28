package ui

// 机器人模式轮次与汇报体真保留式(批 E 第五轮):先回复
// (执行中常显/完成后折叠一行)+冒泡事件+状态行/汇报卡。
// 汇报折叠口径不变:结论一段无标题、待办一行、契约核对/
// 验证折叠一行状态、改动/产物 muted 一行、用量成本一行,
// 空段不展示。判定逻辑仍在 app/report_fold.go 同源。

import (
	"fmt"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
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

type extraSectionSnap struct {
	Title string
	Lines []string
}

// reportSnap 是汇报体的快照(汇报卡与后台弹窗同口径折算)。
type reportSnap struct {
	Conclusion    string
	Todos         []string
	Checks        *foldSnap
	Validation    *foldSnap
	ChangesLine   string
	ArtifactsLine string
	RiskLines     []string
	Extra         []extraSectionSnap
	UsageLine     string
}

func (u *UI) foldSnapOf(m *app.Message, section, title, summary string,
	tone int, lines []string) *foldSnap {
	return &foldSnap{
		Section: section, Title: title, Summary: summary, Tone: tone,
		Open:  u.reportOpen[fmt.Sprintf("%d:%s", m.ID, section)],
		Lines: lines,
	}
}

func (u *UI) reportSnapOf(m *app.Message) *reportSnap {
	r := m.Report
	if r == nil {
		return nil
	}
	snap := &reportSnap{
		Conclusion:    reportConclusionText(r),
		Todos:         reportTodos(r),
		ChangesLine:   changeSummaryLine(r),
		ArtifactsLine: strings.Join(reportArtifacts(r), " · "),
		RiskLines:     reportRiskLines(r, m),
		UsageLine:     reportUsageLine(r),
	}
	if len(r.Checks) > 0 {
		summary, tone := checksFoldSummary(r)
		snap.Checks = u.foldSnapOf(m, "checks", "契约核对", summary, tone,
			briefCheckLines(r))
	}
	if summary, tone, lines, show := validationFold(r, m); show {
		snap.Validation = u.foldSnapOf(m, "validation", "验证", summary, tone, lines)
	}
	for _, sec := range extraReportSections(r) {
		snap.Extra = append(snap.Extra, extraSectionSnap{
			Title: sec.Title, Lines: sec.Lines,
		})
	}
	return snap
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

// reportBodyRetained 是汇报体:结论/待办/折叠行/改动/产物/
// 风险/插件段/用量,空段不展示。
func (br *transcriptBridge) reportBodyRetained(u *UI, msgID int, snap *reportSnap) {
	if snap == nil {
		return
	}
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		if snap.Conclusion != "" {
			markdownRetained(tk, snap.Conclusion,
				markdown.MarkdownProps{Variant: markdown.Chat})
		}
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
		br.reportFoldRetained(u, msgID, snap.Checks)
		br.reportFoldRetained(u, msgID, snap.Validation)
		reportMutedLineRetained(tk, "改动", snap.ChangesLine)
		reportMutedLineRetained(tk, "产物", snap.ArtifactsLine)
		reportSectionRetained(tk, "风险", snap.RiskLines)
		for _, sec := range snap.Extra {
			reportSectionRetained(tk, sec.Title, sec.Lines)
		}
		if snap.UsageLine != "" {
			ui.Text(snap.UsageLine).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
	})
}

func reportMutedLineRetained(tk *ui.Signal[*theme.Tokens], title, summary string) {
	if strings.TrimSpace(summary) == "" {
		return
	}
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(summary).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
}

func reportSectionRetained(tk *ui.Signal[*theme.Tokens], title string, items []string) {
	var kept []string
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" || it == "无" || it == "无文件改动记录" ||
			it == "无验证记录" || it == "无记录" {
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) == 0 {
		return
	}
	ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		for _, it := range kept {
			ui.Text("– "+it).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		}
	})
}

// robotAssistantRetained 画机器人模式轮次:先回复+冒泡+
// 状态行(执行中)/汇报卡(结束后)+过程回看折叠。
func (br *transcriptBridge) robotAssistantRetained(u *UI, row messageSnap) {
	tk := br.Tk
	if row.Ack != "" {
		if row.Streaming {
			ui.Text(row.Ack).Style(s.FontSize(14), s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		} else {
			br.robotAckFoldRetained(u, row)
		}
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
		br.execReportCardRetained(u, row)
	default:
		br.finalTextRetained(row)
	}
	if !row.Streaming && row.ProcessLabel != "" {
		br.processSummaryRetained(u, row)
		if row.ProcessOpen {
			br.processBodyRetained(u, row)
			br.finalTextRetained(row)
		}
	}
}

// robotAckFoldRetained 是完成后折叠的先回复行:灰字一行
// 摘要+展开入口,默认折叠。
func (br *transcriptBridge) robotAckFoldRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		label := "展开先回复"
		act := "展开 ›"
		if row.AckOpen {
			label = "收起先回复"
			act = "收起 ‹"
		}
		ui.ButtonBase().Label(label).OnClick(func() {
			u.toggleReportOpen(row.ID, "ack")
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
			ui.Text("先回复已折叠").Style(s.FontSize(fontCaption),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			ui.Text(app.Clip(strings.Join(strings.Fields(row.Ack), " "), 72)).
				Style(s.FontSize(fontCaption), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			ui.Text(act).Style(s.FontSize(fontCaption), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		if row.AckOpen {
			ui.Text(row.Ack).Style(s.FontSize(14), s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		}
	})
}

// robotStatusRowRetained 是执行中状态行:强调色状态点+灰字
// 一行,整行可点打开后台执行弹窗。
func (br *transcriptBridge) robotStatusRowRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.ButtonBase().Label("查看后台执行").OnClick(func() {
		u.openBgExecForMessage(row.ID)
		br.inv()
	}).Style(
		s.Width(s.Fill), s.Gap(spaceLG), s.Radius(6),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Background(t.PrimaryFillQuaternary))
		}),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
			s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Primary }))
		ui.Text(row.StatusLabel).Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Text("查看详情").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
}

// execReportCardRetained 画完成汇报:汇报头带定性,正文走
// reportBodyRetained;继续入口在会话内统一继续行,不另设。
func (br *transcriptBridge) execReportCardRetained(u *UI, row messageSnap) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceMD), s.PaddingY(space10),
		s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		rkit.Divider(tk)
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text("汇报").Style(s.FontSize(14),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(row.ReportMeta).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Box().Style(s.Grow(1))
			ui.ButtonBase().Label("查看执行详情").OnClick(func() {
				u.openBgExecForMessage(row.ID)
				br.inv()
			}).Style(s.Radius(6), s.Cursor(s.CursorPointer),
				s.Padding(style.Pad(spaceXS, spaceMD)),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Hover(s.Background(t.PrimaryFillQuaternary))
				})).Children(func() {
				ui.Text("执行详情").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		br.reportBodyRetained(u, row.ID, row.Report)
	})
}
