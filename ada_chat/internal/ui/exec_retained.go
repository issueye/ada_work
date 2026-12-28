package ui

// 机器人模式轮次真保留式(批1 对话极简化):对话区只留先回复
// (执行中)、冒泡待处理、子代理/后台状态一行与完成后的结论
// +待办+风险;契约核对/验证/改动/产物/用量/过程/回顾全部
// 进头部「详情」弹窗(bg_exec_retained),对话区不再渲染。
// AGENT 轮次不走这里,过程折叠/核对行保持原样不被误伤。

import (
	"fmt"
	"strings"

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
type reportSnap struct {
	Conclusion string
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
	return &reportSnap{
		Conclusion: linkifyConclusion(reportConclusionText(r), outputs),
		Outputs:    outputs,
		Todos:      reportTodos(r),
		RiskLines:  reportRiskLines(r, m),
	}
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
// 先回复折叠行/汇报卡头/查看过程已整删,全量在详情弹窗。
// 子代理/后台状态行即 robotStatusRowRetained,数据在
// messageSnap.StatusLabel,点击开子代理面板(无子代理开详情)。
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
// (产出文件名内联链接,单击打开/右键文件菜单)+产出文件
// 清单+待办一行、风险逐行(用户要行动的留在对话),其余进详情。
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

// robotStatusRowRetained 是执行中状态行:状态点+一行状态+
// 「查看 ›」,整行可点——本轮有子代理开子代理面板(批2),
// 无子代理开详情弹窗;行位置与 StatusLabel 口径不变。
func (br *transcriptBridge) robotStatusRowRetained(u *UI, row messageSnap) {
	tk := br.Tk
	label := "查看后台执行"
	if row.HasSubs {
		label = "查看子代理"
	}
	ui.ButtonBase().Label(label).OnClick(func() {
		if row.HasSubs {
			u.subPanelOpen = true
		} else {
			u.openBgExecForMessage(row.ID)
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
		ui.Text("查看 ›").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.PrimaryText
			}))
	})
}
