package ui

// 运行日志面板真保留式内容(批 E)。弹窗壳仍是 mui ModalTall
// (全局弹窗层随 dialogs 批一起迁),壳内文件列表/工具行/日志行
// 走快照+For;清空确认改行内两段式,不再叠第二层弹窗(深度 ≤1)。
// 自动刷新节拍仍在 mui 帧 reloadLogBody,新行经快照推入。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type logsSnapshot struct {
	Files       []logFileItem
	SelPath     string
	HasSel      bool
	Err         string
	Filter      int
	Summary     string
	EmptyHint   string
	Lines       []logLineItem
	ClearConfirm bool
}

type logFileItem struct {
	Path     string
	Title    string
	Label    string
	Meta     string
	Selected bool
}

type logLineItem struct {
	Key  string
	Text string
	Kind logSeverity
}

type logsBridge struct {
	*rkit.Bridge[logsSnapshot]
	muiCtx    *mui.Context
	rowBuilds int
}

func (u *UI) logsBridge() *logsBridge {
	if u.logsRetained == nil {
		u.logsRetained = &logsBridge{Bridge: rkit.NewBridge[logsSnapshot]()}
	}
	return u.logsRetained
}

// logsContentView 在弹窗壳内每帧调用:折算快照推桥,挂子树。
func (u *UI) logsContentView(c *mui.Context, tk *theme.Tokens) {
	files := u.App.LogFiles()
	var sel *app.LogFile
	for i := range files {
		if files[i].Path == u.logSel {
			sel = &files[i]
			break
		}
	}
	if sel != nil {
		u.reloadLogBody(c, sel.Path)
	}
	br := u.logsBridge()
	br.muiCtx = c
	br.Push(u.logsSnapshotOf(files, sel), tk)
	mui.Custom(c, "logs-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}

func (u *UI) logsSnapshotOf(files []app.LogFile, sel *app.LogFile) *logsSnapshot {
	snap := &logsSnapshot{
		SelPath:      "(没有选中日志)",
		Filter:       u.logFilter,
		ClearConfirm: u.logClearConfirm,
	}
	for _, f := range files {
		title := f.Name
		label := "查看日志 " + f.Name
		if f.BotID != 0 {
			owner := botLabel(u, f.BotID)
			title = owner + " · " + f.Name
			label = "查看 " + owner + " 的日志"
		}
		snap.Files = append(snap.Files, logFileItem{
			Path: f.Path, Title: title, Label: label,
			Meta:     humanBytes(f.Size) + " · " + f.ModTime.Format("01-02 15:04"),
			Selected: f.Path == u.logSel,
		})
	}
	if sel == nil {
		return snap
	}
	snap.HasSel = true
	snap.SelPath = sel.Path
	if u.logErr != "" {
		snap.Err = u.logErr
		return snap
	}
	rawLines := logLines(u.logBody)
	severities := classifyLogLines(rawLines)
	lines, kinds := filterLogLines(rawLines, severities, u.logQuery, u.logFilter)
	errs, warns := countLogSeverities(rawLines, severities)
	summary := fmt.Sprintf("%d 行", len(lines))
	if strings.TrimSpace(u.logQuery) != "" || u.logFilter == 1 {
		summary += fmt.Sprintf(" / 共 %d", len(rawLines))
	}
	summary += fmt.Sprintf(" · %d 错误 · %d 警告", errs, warns)
	snap.Summary = summary
	if len(lines) == 0 {
		snap.EmptyHint = "(空)"
		if len(rawLines) > 0 {
			snap.EmptyHint = "没有匹配的日志行。试试更短的关键词，或切回「全部」。"
		}
	}
	for i, line := range lines {
		snap.Lines = append(snap.Lines, logLineItem{
			Key: fmt.Sprintf("%d\x00%s", i, line), Text: line, Kind: kinds[i],
		})
	}
	return snap
}

func (br *logsBridge) view(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.Gap(spaceXL), s.Align(s.Stretch), s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		br.fileList(u)
		ui.Box().Style(s.Width(1), s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
		br.bodyPane(u)
	})
}

func (br *logsBridge) fileList(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(270), s.NoShrink(true), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && len(snap.Files) == 0
		}, func() {
			ui.Text("还没有日志:启动一次机器人或触发一次错误后就有了。").
				Style(s.FontSize(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(spaceXS),
				s.Padding(style.Pad(0, spaceSM, spaceSM, 0)), s.Width(s.Fill)).Children(func() {
				ui.For(func() []logFileItem {
					if snap := br.Snap.Get(); snap != nil {
						return snap.Files
					}
					return nil
				}, func(f logFileItem) string { return f.Path }, func(f logFileItem) {
					br.fileRow(u, f)
				})
			})
		})
	})
}

func (br *logsBridge) fileRow(u *UI, f logFileItem) {
	tk := br.Tk
	ui.ButtonBase().Label(f.Label).OnClick(func() {
		u.logSel = f.Path
		u.logAt = u.logAt.Add(-logRefresh * 2) // 立即重读
		u.logBody, u.logErr = "", ""
		u.logClearConfirm = false
		br.muiCtx.Invalidate()
	}).Style(
		s.Direction(s.Vertical), s.Gap(spaceXS), s.Align(s.Start),
		s.Width(s.Fill), s.Padding(style.Pad(spaceMD, spaceLG)),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Radius(t.BorderRadiusSM)}
			if f.Selected {
				attrs = append(attrs, s.Background(t.PrimaryBg))
			} else {
				attrs = append(attrs, s.Hover(s.Background(t.PrimaryFillQuaternary)))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Text(f.Title).Style(s.FontSize(fontLabel), s.FontWeight(s.Weight(500)),
			s.SingleLine(true), rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(f.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
}

func (br *logsBridge) bodyPane(u *UI) {
	tk := br.Tk
	query := ui.NewSignal(u.logQuery)
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Padding(style.Pad(0, 0, spaceMD, 0))).Children(func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.SelPath
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			rkit.IconButton(tk, lucide.RefreshCw(), "刷新", false, func() {
				u.logAt = u.logAt.Add(-logRefresh * 2)
				br.muiCtx.Invalidate()
			})
			rkit.IconButton(tk, lucide.FolderOpen(), "打开日志目录", false, func() {
				if dir, err := app.LogDir(); err == nil {
					go func() { _ = mygo.Shell.OpenPath(dir) }()
				}
			})
			rkit.IconButton(tk, lucide.Trash(), "清空这个日志", true, func() {
				if snap := br.Snap.Peek(); snap != nil && snap.HasSel {
					u.logClearConfirm = true
					br.muiCtx.Invalidate()
				}
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.ClearConfirm
		}, func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true),
				s.Padding(style.Pad(0, 0, spaceMD, 0))).Children(func() {
				ui.Text("清空这个日志？已经写入的内容无法恢复；之后新产生的日志不受影响。").
					Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				rkit.Button(tk, "清空", rkit.BtnPrimary, func() {
					u.logClearConfirm = false
					if err := u.App.ClearLog(u.logSel); err != nil {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "清空日志失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.logAt = u.logAt.Add(-logRefresh * 2)
						u.logBody, u.logErr = "", ""
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "日志已清空", Type: feedback.ToastInfo})
					}
					br.muiCtx.Invalidate()
				})
				rkit.Button(tk, "取消", rkit.BtnOutline, func() {
					u.logClearConfirm = false
					br.muiCtx.Invalidate()
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && !snap.HasSel
		}, func() {
			ui.Row().Style(s.Grow(1), s.Align(s.Center)).Children(func() {
				ui.Text("左边选一个日志文件查看。").Style(s.FontSize(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.HasSel && snap.Err != ""
		}, func() {
			ui.Row().Style(s.Grow(1), s.Padding(style.Pad(spaceLG, space10)),
				s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return br.Snap.Get().Err }).Style(s.FontSize(12),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.HasSel && snap.Err == ""
		}, func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(spaceSM), s.Align(s.Center),
					s.Wrap(true), s.Padding(style.Pad(0, 0, spaceMD, 0))).Children(func() {
					rkit.Input(tk, query, "搜索日志", "搜索日志内容", func() {
						u.logQuery = query.Peek()
						br.muiCtx.Invalidate()
					})
					rkit.Capsules(tk, func() []rkit.Capsule {
						filter := 0
						if snap := br.Snap.Get(); snap != nil {
							filter = snap.Filter
						}
						return []rkit.Capsule{
							{Value: "0", Label: "全部", Selected: filter == 0},
							{Value: "1", Label: "仅问题", Selected: filter == 1},
						}
					}, func(v string) {
						if v == "1" {
							u.logFilter = 1
						} else {
							u.logFilter = 0
						}
						br.muiCtx.Invalidate()
					})
					ui.Text(func() string {
						if snap := br.Snap.Get(); snap != nil {
							return snap.Summary
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.SingleLine(true), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				})
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(spaceXS),
						s.Padding(style.Pad(spaceSM, spaceMD)), s.Width(s.Fill)).Children(func() {
						ui.Show(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.EmptyHint != ""
						}, func() {
							ui.Text(func() string { return br.Snap.Get().EmptyHint }).
								Style(s.FontSize(fontLabel),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
						})
						ui.For(func() []logLineItem {
							if snap := br.Snap.Get(); snap != nil {
								return snap.Lines
							}
							return nil
						}, func(l logLineItem) string { return l.Key }, func(l logLineItem) {
							br.logLine(l)
						})
					})
				})
			})
		})
	})
}

// logLine 渲染一行等宽日志:错误淡红底+红字,警告淡黄底,普通行说明色。
func (br *logsBridge) logLine(l logLineItem) {
	br.rowBuilds++
	tk := br.Tk
	ui.Text(l.Text).Style(
		s.Font("monospace"), s.FontSize(fontLabel), s.LineHeight(1.55),
		s.Width(s.Fill), s.Padding(style.Pad(spaceXS, spaceMD)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Radius(t.BorderRadiusSM)}
			switch l.Kind {
			case logError:
				attrs = append(attrs, s.Background(t.ErrorBg), s.TextColor(t.Error))
			case logWarning:
				attrs = append(attrs, s.Background(t.WarningBg), s.TextColor(t.Warning))
			default:
				attrs = append(attrs, s.TextColor(t.TextDescription))
			}
			return s.Of(attrs...)
		}),
	)
}
