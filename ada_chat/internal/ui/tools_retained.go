package ui

// 工具卡片真保留式(批 E 第五轮):一行标题(工具名/参数/
// 状态/耗时)+展开参数与结果。快照折算只折当前展示需要的:
// 收起时只折标题行,展开才折变更 diff/参数/结果全文——
// 长会话折叠过程不为看不见的工具算 diff。

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// toolSnap 是一次工具调用的快照。
type toolSnap struct {
	ID         string
	Name       string
	Param      string
	Stat       string
	State      int
	Open       bool
	Took       string
	HasChange  bool
	Change     toolChangeInfo
	ArgsPretty string
	// Sub 是 subagent 卡的统一投影(批2):标题/状态/展开摘要
	// 都读它;SubagentLabel 非空时展开区有「查看子会话」入口。
	Sub           *SubagentView
	SubagentLabel string
	RunningText   string
	// ResultKind: ""/failed/empty/diff/code/markdown。
	ResultKind string
	ResultText string
	ResultLang string
	ResultBOM  bool
	DiffLines  []toolDiffLine
	Images     []imageSnap
}

// toolSnapOf 折算一张工具卡;changeCache 按参数缓存变更计算
// (同一调用参数不变,展开/收起不重算 diff)。
func (u *UI) toolSnapOf(m *app.Message, call *app.ToolCall, readOnly bool,
	changeCache map[string]toolChangeCacheEntry) toolSnap {
	snap := toolSnap{
		ID: call.ID, Name: call.Name, Param: toolParamLine(call),
		State: int(call.State), Open: call.Open, Took: toolTook(call),
	}
	if strings.EqualFold(call.Name, "subagent") {
		// 子代理卡走统一投影:标题用描述(排队中靠参数认人),
		// 状态含排队/中断,不再只有工具三态。
		v := subagentViewOf(0, m, call, time.Now())
		snap.Sub = &v
		snap.Param = v.Title()
		if v.Agent != "" && v.Description != "" {
			snap.Param = v.Agent + " · " + v.Description
		}
		if snap.Took == "" && v.Elapsed > 0 {
			snap.Took = v.ElapsedLabel()
		}
	}
	change, hasChange := toolChangeCached(call, changeCache)
	snap.HasChange = hasChange
	if hasChange {
		snap.Stat = change.statText()
		if call.Open {
			snap.Change = change
		}
	}
	if !call.Open {
		return snap
	}
	if !hasChange {
		snap.ArgsPretty = prettyToolArgs(call.Args)
	}
	if !readOnly && snap.Sub != nil {
		// 排队中也能开任务弹窗看状态,不等 details 回来。
		snap.SubagentLabel = "查看子会话"
		if snap.Sub.Status == SubagentRunning {
			snap.SubagentLabel = "查看运行中的子会话"
		}
	}
	if call.State == app.ToolRunning {
		snap.RunningText = strings.TrimSpace(call.Result)
		snap.Images = u.imageSnapsOf(call.Images, 300, 220)
		return snap
	}
	if call.State == app.ToolFailed {
		snap.ResultKind = "failed"
		failedText, _ := normalizeToolText(call.Result)
		snap.ResultText = strings.TrimSpace(failedText)
		snap.Images = u.imageSnapsOf(call.Images, 300, 220)
		return snap
	}
	text, hadBOM := normalizeToolText(call.Result)
	text = strings.TrimSpace(text)
	snap.ResultBOM = hadBOM
	switch {
	case text == "":
		snap.ResultKind = "empty"
	case toolResultLooksLikeDiff(text):
		snap.ResultKind = "diff"
		snap.DiffLines = toolResultDiffLines(text)
	case strings.Contains(text, "\n") && !toolResultPrefersMarkdown(text):
		snap.ResultKind = "code"
		snap.ResultText = text
		if json.Valid([]byte(text)) {
			snap.ResultLang = "json"
		}
	default:
		snap.ResultKind = "markdown"
		snap.ResultText = text
	}
	snap.Images = u.imageSnapsOf(call.Images, 300, 220)
	return snap
}

type toolChangeCacheEntry struct {
	info toolChangeInfo
	ok   bool
}

func toolChangeCached(call *app.ToolCall,
	cache map[string]toolChangeCacheEntry) (toolChangeInfo, bool) {
	if call == nil || (call.Name != "write_file" && call.Name != "edit_file") {
		return toolChangeInfo{}, false
	}
	key := call.Name + "\x00" + call.Args
	if cache != nil {
		if e, ok := cache[key]; ok {
			return e.info, e.ok
		}
	}
	info, ok := toolChangeFor(call)
	if cache != nil {
		if len(cache) >= 512 {
			clear(cache)
		}
		cache[key] = toolChangeCacheEntry{info: info, ok: ok}
	}
	return info, ok
}

// toolIconRetained 按工具名取图标(toolIcon 对应件)。
func toolIconRetained(name string) *ui.SVG {
	switch name {
	case "run_shell":
		return lucide.Terminal()
	case "read_file":
		return lucide.FileText()
	case "write_file", "edit_file":
		return lucide.Pencil()
	case "search_files":
		return lucide.Search()
	case "list_dir":
		return lucide.Folder()
	case "image_read", "image_info":
		return lucide.Image()
	case "image_edit":
		return lucide.ImagePlus()
	}
	return lucide.Wrench()
}

// rowIconRetained 是行首图标槽:平时显示工具/状态图标,悬停时
// 原位置换成折叠箭头(槽位固定,不推挤文字)。悬停判定走
// s.Hover 状态属性叠加两层图标,不轮询 Hovered。
func rowIconRetained(tk *ui.Signal[*theme.Tokens], icon *ui.SVG,
	color func(*theme.Tokens) s.Color, open bool) {
	arrow := lucide.ChevronRight()
	if open {
		arrow = lucide.ChevronDown()
	}
	ui.Box().Style(s.Width(processSlot), s.Height(processSlot),
		s.NoShrink(true), s.Position(s.Relative)).Children(func() {
		ui.Icon(icon).Style(s.Width(13), s.Height(13),
			s.Position(s.Absolute), s.Left(0.5), s.Top(0.5),
			rkit.Fg(tk, color),
			s.Dynamic(func() s.Attr {
				return s.GroupHover(s.Opacity(0))
			}))
		ui.Icon(arrow).Style(s.Width(12), s.Height(12),
			s.Position(s.Absolute), s.Left(1), s.Top(1),
			s.Opacity(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }),
			s.Dynamic(func() s.Attr {
				return s.GroupHover(s.Opacity(1))
			}))
	})
}

// processRowRetained 是过程折叠行共用形态:图标槽+标题+
// 右侧摘要,整行可点,悬停灰底。label 是无障碍名。
func processRowRetained(tk *ui.Signal[*theme.Tokens], label string,
	icon *ui.SVG, iconColor func(*theme.Tokens) s.Color, open bool,
	onClick func(), children func()) {
	rkit.FocusRing(ui.ButtonBase()).Label(label).Group().OnClick(onClick).Style(
		s.Width(s.Fill), s.Padding(style.Pad(spaceXS, processPadX)),
		s.Gap(processGap), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Of(
				s.Background(t.FillTertiary),
				s.Radius(t.BorderRadiusSM)))
		}),
	).Children(func() {
		rowIconRetained(tk, icon, iconColor, open)
		children()
	})
}

// toolCardRetained 画一次工具调用:默认只留一行低对比度标题,
// 展开后的参数/结果走无边框卡,内容限高内部滚动。
func (br *transcriptBridge) toolCardRetained(u *UI, msgID int, snap toolSnap) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill), s.Gap(0),
		s.Justify(s.Start)).Children(func() {
		processRowRetained(tk, snap.Name, toolIconRetained(snap.Name),
			func(t *theme.Tokens) s.Color { return t.TextTertiary },
			snap.Open, func() {
				u.toggleToolOpen(msgID, snap.ID, snap.Name)
				br.inv()
			}, func() {
				ui.Text(snap.Name).Style(s.FontSize(12),
					s.FontWeight(s.Weight(500)), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				if snap.Param != "" {
					ui.Text(snap.Param).Style(s.FontSize(fontCaption),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				} else {
					ui.Box().Style(s.Grow(1))
				}
				if snap.Stat != "" {
					ui.Text(snap.Stat).Style(s.FontSize(fontCaption),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
				toolStatusRetained(tk, snap)
				if snap.Took != "" {
					ui.Text(snap.Took).Style(s.FontSize(fontCaption),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
			})
		if snap.Open {
			br.toolPanelRetained(u, msgID, snap)
		}
	})
}

func toolStatusRetained(tk *ui.Signal[*theme.Tokens], snap toolSnap) {
	if snap.Sub != nil {
		// 子代理卡状态读投影:排队中/已中断等工具三态表达不了。
		v := snap.Sub
		if v.Active() {
			ui.Spinner().Style(s.Width(11), s.Height(11), s.NoShrink(true))
		}
		ui.Text(v.StatusLabel()).Style(s.FontSize(fontCaption),
			s.NoShrink(true), s.Dynamic(func() s.Attr {
				t := tk.Get()
				col := t.TextTertiary
				switch v.Tone() {
				case 1:
					col = t.TextSecondary
				case 2:
					col = t.Error
				case 3:
					col = t.WarningText
				}
				return s.TextColor(col)
			}))
		return
	}
	switch app.ToolState(snap.State) {
	case app.ToolRunning:
		ui.Spinner().Style(s.Width(11), s.Height(11), s.NoShrink(true))
		ui.Text("运行中").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	case app.ToolFailed:
		ui.Text("失败").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
	default:
		ui.Text("已完成").Style(s.FontSize(fontCaption), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	}
}

// subagentSummaryRetained 是子代理卡展开区的投影摘要:
// 状态/模型/步数工具/用量一行,活动或结论首句一行。
// 工具卡、面板、抽屉读同一投影,这里不另拼字段。
func subagentSummaryRetained(tk *ui.Signal[*theme.Tokens], v SubagentView) {
	var parts []string
	parts = append(parts, v.StatusLabel())
	if v.Model != "" {
		parts = append(parts, v.Model)
	}
	if m := v.MetricsLine(); m != "" {
		parts = append(parts, m)
	}
	if usage := v.Usage.Line(); usage != "" {
		parts = append(parts, usage)
	}
	// 直接发两行文本进父列,不套 Column(套列会盖住下面的
	// 查看按钮拦截点击,实测)。
	ui.Text(strings.Join(parts, " · ")).Style(
		s.FontSize(fontCaption), s.LineHeight(1.5),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color {
			return t.TextSecondary
		}))
	if detail := v.DetailLine(); detail != "" {
		ui.Text(detail).Style(s.FontSize(fontCaption),
			s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
	}
}

func (br *transcriptBridge) toolPanelRetained(u *UI, msgID int, snap toolSnap) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			return s.Of(s.Background(tk.Get().FillTertiary),
				s.Radius(6))
		})).Children(func() {
		// 内容限高并在内部滚动:工具结果可能是整页 HTML,
		// 不能让卡片顶穿整条对话。
		ui.ScrollView().Style(s.MaxHeight(320), s.Width(s.Fill),
			s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Padding(style.Pad(spaceLG, space10, space10, space10)),
				s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				// 子代理卡:投影摘要与查看入口在参数之前,不埋在
				// 长参数下面(批2)。
				if snap.Sub != nil {
					subagentSummaryRetained(tk, *snap.Sub)
				}
				if snap.SubagentLabel != "" {
					ui.Row().Children(func() {
						rkit.Button(tk, snap.SubagentLabel, rkit.BtnOutline, func() {
							u.openTaskModalFromTool(msgID, snap.ID)
							br.inv()
						})
					})
				}
				if snap.HasChange {
					toolChangeRetained(tk, snap.Change)
				} else {
					sectionLabelRetained(tk, "参数")
					codeBlockRetained(br, snap.ArgsPretty, true)
				}
				if app.ToolState(snap.State) == app.ToolRunning {
					if snap.RunningText != "" {
						ui.Text(snap.RunningText).Style(
							s.FontSize(fontCaption), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					}
					return
				}
				ui.Text("结果").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)),
					s.Margin(style.Pad(spaceSM, 0, 0, 0)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				br.toolResultRetained(snap)
			})
		})
		// 读图结果在滚动区之外:展开就能看到缩略图,
		// 不被参数/结果长文本挤出内部滚动视口。
		if len(snap.Images) > 0 {
			ui.Column().Style(s.Width(s.Fill),
				s.Padding(style.Pad(0, space10, space10, space10)),
				s.Justify(s.Start)).Children(func() {
				u.toolImageStripRetained(tk, snap.Images)
			})
		}
	})
}

func sectionLabelRetained(tk *ui.Signal[*theme.Tokens], label string) {
	ui.Text(label).Style(s.FontSize(fontCaption),
		s.FontWeight(s.Weight(600)),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
}

// codeBlockRetained 是等宽代码块(code.Highlighter 对应件):
// 无边框/填充两档,右下复制钮,文本可选择折行。
func codeBlockRetained(br *transcriptBridge, src string, borderless bool) {
	tk := br.Tk
	ui.Column().Style(s.Radius(6), s.Overflow(s.Clip), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			if borderless {
				return s.Of()
			}
			t := tk.Get()
			return s.Of(s.Background(t.FillTertiary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		ui.Box().Style(s.Padding(12), s.Width(s.Fill)).Children(func() {
			ui.Text(strings.TrimRight(src, "\n")).Style(
				s.Font("monospace"), s.FontSize(12), s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		})
		ui.Row().Style(s.Justify(s.End),
			s.Padding(style.Pad(4, spaceLG))).Children(func() {
			rkit.FocusRing(ui.ButtonBase()).Label("复制代码").Tooltip("复制").OnClick(func() {
				if br.hostCtx != nil {
					br.hostCtx.WriteClipboard(src)
				}
			}).Style(s.Height(28), s.PaddingX(spaceLG), s.Radius(4),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center), s.Cursor(s.CursorPointer),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				})).Children(func() {
				ui.Text("复制").Style(s.FontSize(12))
			})
		})
	})
}

func (br *transcriptBridge) toolResultRetained(snap toolSnap) {
	tk := br.Tk
	switch snap.ResultKind {
	case "failed":
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceSM),
			s.Padding(style.Pad(space10, spaceXL)),
			s.Radius(design.RadiusCard),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.ErrorBg),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.ErrorBorder),
					s.BorderStyle(s.Solid))
			}),
			s.Justify(s.Start)).Children(func() {
			ui.Text("工具没有跑完").Style(s.FontSize(fontCaption),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			ui.Text(snap.ResultText).Style(s.FontSize(fontCaption),
				s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		})
	case "empty":
		if snap.ResultBOM {
			toolBOMNoticeRetained(tk)
		}
		ui.Text("（无输出）").Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	case "diff":
		if snap.ResultBOM {
			toolBOMNoticeRetained(tk)
		}
		toolDiffRetained(tk, snap.DiffLines)
	case "code":
		if snap.ResultBOM {
			toolBOMNoticeRetained(tk)
		}
		codeBlockRetained(br, snap.ResultText, false)
	case "markdown":
		if snap.ResultBOM {
			toolBOMNoticeRetained(tk)
		}
		markdownRetained(tk, snap.ResultText, markdownProps{
			Variant: markdownChat, FontSize: 12,
		})
	}
}

func toolBOMNoticeRetained(tk *ui.Signal[*theme.Tokens]) {
	ui.Text("含 UTF-8 BOM（EF BB BF）· 仅预览已去除，不改变实际内容。").Style(
		s.FontSize(fontCaption),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
}

// toolChangeRetained 画 write_file/edit_file 变更预览:
// 一行汇总 + BOM/换行提示 + 逐行 diff。
func toolChangeRetained(tk *ui.Signal[*theme.Tokens], change toolChangeInfo) {
	label := "变更"
	if change.Write {
		label = "文件内容"
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center),
		s.Gap(spaceSM)).Children(func() {
		ui.Text(label).Style(s.FontSize(fontCaption),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		if change.All {
			ui.Text("全部替换").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
		if change.Path != "" {
			ui.Text(change.Path).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
		if change.Added > 0 {
			ui.Text("+"+strconv.Itoa(change.Added)).Style(
				s.FontSize(fontCaption), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.SuccessText
				}))
		}
		if change.Removed > 0 {
			ui.Text("−"+strconv.Itoa(change.Removed)).Style(
				s.FontSize(fontCaption), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		}
	})
	if change.HasBOM {
		toolBOMNoticeRetained(tk)
	}
	if change.OnlyNewlineDiff {
		ui.Text("仅 CRLF / LF 换行差异；预览已统一为 LF，文本内容没有变化。").Style(
			s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		return
	}
	if change.Added == 0 && change.Removed == 0 {
		ui.Text("没有可显示的内容变化。").Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		return
	}
	if len(change.Lines) > 0 {
		toolDiffRetained(tk, change.Lines)
	}
}

// toolDiffRetained 是逐行 diff:新增 SuccessBg/删除 ErrorBg,
// 上下文容器底;等宽可折行。
func toolDiffRetained(tk *ui.Signal[*theme.Tokens], lines []toolDiffLine) {
	ui.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Radius(t.BorderRadiusSM),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
		s.Justify(s.Start)).Children(func() {
		for _, line := range lines {
			line := line
			switch line.Kind {
			case '~', '@':
				ui.Row().Style(s.Width(s.Fill),
					s.Padding(style.Pad(spaceXS, spaceSM)),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color {
						return t.BgContainer
					})).Children(func() {
					ui.Text(line.Text).Style(s.Font("monospace"),
						s.FontSize(fontCaption), s.LineHeight(1.5),
						s.Width(s.Fill),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
			default:
				sign := " "
				text := line.Text
				if line.Kind == '+' {
					sign = "+"
				} else if line.Kind == '-' {
					sign = "−"
				}
				if text == "" {
					text = " "
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Start),
					s.Gap(spaceSM),
					s.Padding(style.Pad(spaceXS, spaceSM)),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						bg := t.BgContainer
						if line.Kind == '+' {
							bg = t.SuccessBg
						} else if line.Kind == '-' {
							bg = t.ErrorBg
						}
						return s.Background(bg)
					})).Children(func() {
					ui.Text(sign).Style(s.Font("monospace"),
						s.FontSize(fontCaption),
						s.FontWeight(s.Weight(600)), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							col := t.TextTertiary
							if line.Kind == '+' {
								col = t.SuccessText
							} else if line.Kind == '-' {
								col = t.Error
							}
							return s.TextColor(col)
						}))
					ui.Text(text).Style(s.Font("monospace"),
						s.FontSize(fontCaption), s.LineHeight(1.5),
						s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				})
			}
		}
	})
}
