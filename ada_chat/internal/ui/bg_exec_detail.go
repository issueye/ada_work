package ui

// 轮次详情下钻设计稿:轮次步进器(‹ 第 N 轮/共 M 轮 ▾ ›)+
// 迷你状态条、元信息四格、改动文件行、用量四格表。数据只认
// 已有记录(汇报/工具参数/用量快照),不编造;窄窗四格 2×2。

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// bgStatCell 是一格统计(元信息/用量共用):标签+短值一行
// (设计稿:值横排不换行,只放短值;长文本不进格)。
// HasDot 时值前带状态点(状态格:执行中琥珀/完成绿/中断红)。
type bgStatCell struct {
	Label  string
	Value  string
	Sub    string
	HasDot bool
	Dot    int
}

// bgChangeSnap 是改动段一枚文件行:+N −N 按写入工具参数计
// (toolChangeFor 同源),DiffKnown=false 时不编数字。
type bgChangeSnap struct {
	File      outputFileSnap
	Added     int
	Removed   int
	DiffKnown bool
	IsNew     bool
}

// changeSnapsOf 折算改动文件行:文件清单认汇报 Changes,
// 增删行认本轮写入工具参数逐文件累计;新建只认 create_file
// 与 apply_patch 的 Add File,write_file 覆盖不冒充新建。
func changeSnapsOf(msg *app.Message, r *app.ExecReport,
	workspace, workbench string) []bgChangeSnap {
	files := changeFilesOf(r, workspace, workbench)
	if len(files) == 0 {
		return nil
	}
	type agg struct {
		added, removed int
		known, isNew   bool
	}
	byKey := map[string]*agg{}
	keyOf := func(raw string) string {
		f := resolveOutputFile(raw, workspace, workbench)
		if f.Path != "" {
			return f.Path
		}
		return "raw:" + cleanFileRef(raw)
	}
	for _, call := range msg.Tools {
		if call == nil || call.State != app.ToolDone {
			continue
		}
		if info, ok := toolChangeFor(call); ok && info.Path != "" {
			a := byKey[keyOf(info.Path)]
			if a == nil {
				a = &agg{}
				byKey[keyOf(info.Path)] = a
			}
			a.added += info.Added
			a.removed += info.Removed
			a.known = true
			if strings.EqualFold(call.Name, "create_file") {
				a.isNew = true
			}
			continue
		}
		if strings.EqualFold(call.Name, "apply_patch") {
			args := parseToolArgs(call.Args)
			patch, _ := firstStringArg(args, "patch", "input", "content")
			for _, line := range strings.Split(patch, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "*** Add File: ") {
					f := strings.TrimSpace(
						strings.TrimPrefix(line, "*** Add File: "))
					a := byKey[keyOf(f)]
					if a == nil {
						a = &agg{}
						byKey[keyOf(f)] = a
					}
					a.isNew = true
				}
			}
		}
	}
	out := make([]bgChangeSnap, 0, len(files))
	for _, f := range files {
		cs := bgChangeSnap{File: f}
		key := f.Path
		if key == "" {
			key = "raw:" + f.Raw
		}
		if a := byKey[key]; a != nil {
			cs.Added, cs.Removed = a.added, a.removed
			cs.DiffKnown, cs.IsNew = a.known, a.isNew
		}
		out = append(out, cs)
	}
	return out
}

var usageNumRe = regexp.MustCompile(`(输入|输出|缓存读)\s*(\d+)`)

// usageCellsOf 折算用量四格(模型/输入/输出/缓存命中):
// 认 Message.Usage 本轮快照,旧轮次退回汇报 Models/Cost
// 解析;多模型名全列不截断、数字求和。无数据返回 nil。
func usageCellsOf(r *app.ExecReport, msg *app.Message) []bgStatCell {
	var model string
	var in, out, cache int
	hasCache := false
	if msg != nil && msg.Usage != nil &&
		(msg.Usage.InputTokens > 0 || msg.Usage.OutputTokens > 0) {
		u := msg.Usage
		model = u.Model
		in, out, cache = u.InputTokens, u.OutputTokens, u.CacheRead
		hasCache = true
	} else if r != nil && len(r.Models) > 0 {
		var names []string
		for _, line := range r.Models {
			name, rest, _ := strings.Cut(line, "：")
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
			for _, m := range usageNumRe.FindAllStringSubmatch(rest, -1) {
				n, _ := strconv.Atoi(m[2])
				switch m[1] {
				case "输入":
					in += n
				case "输出":
					out += n
				case "缓存读":
					cache += n
					hasCache = true
				}
			}
		}
		model = strings.Join(names, " · ")
	} else if r != nil && r.Cost != "" {
		for _, m := range usageNumRe.FindAllStringSubmatch(r.Cost, -1) {
			n, _ := strconv.Atoi(m[2])
			switch m[1] {
			case "输入":
				in = n
			case "输出":
				out = n
			}
		}
		if i := strings.Index(r.Cost, "缓存命中"); i >= 0 {
			rest := r.Cost[i:]
			if j := strings.Index(rest, "%"); j > 0 {
				if pct, err := strconv.Atoi(strings.TrimSpace(
					strings.TrimPrefix(rest[:j], "缓存命中"))); err == nil &&
					in > 0 {
					cache = in * pct / 100
					hasCache = true
				}
			}
		}
	}
	if in == 0 && out == 0 && model == "" {
		return nil
	}
	if model == "" {
		model = "未记录"
	}
	cacheLabel := "未记录"
	if hasCache && in > 0 {
		cacheLabel = fmt.Sprintf("%d%%", cache*100/in)
	} else if hasCache {
		cacheLabel = "0%"
	}
	return []bgStatCell{
		{Label: "模型", Value: model},
		{Label: "输入", Value: app.FormatTokenCount(in)},
		{Label: "输出", Value: app.FormatTokenCount(out)},
		{Label: "缓存命中", Value: cacheLabel},
	}
}

// usageFeeNote 用量四格下的费用口径一行(未配单价明示)。
func usageFeeNote(r *app.ExecReport) string {
	if r == nil {
		return ""
	}
	cost := r.Cost
	switch {
	case strings.Contains(cost, "费用约"):
		rest := cost[strings.Index(cost, "费用约"):]
		if j := strings.Index(rest, "（"); j > 0 {
			rest = rest[:j]
		}
		return strings.TrimSpace(rest) + "（按配置单价估算）"
	case strings.Contains(cost, "未配"):
		return "未配模型单价，不估费用"
	}
	return ""
}

// statGridRetained 画统计格表:边框圆角 6、发丝分隔。
// oneRow=true 恒一行横排(元信息四格短值,窄窗也不换行
// 挤叠);否则宽窗一行、窄窗 2×2(用量四格模型名可换行)。
func statGridRetained(tk *ui.Signal[*theme.Tokens],
	cells []bgStatCell, twoCol, oneRow bool) {
	if len(cells) == 0 {
		return
	}
	cols := len(cells)
	if !oneRow && !twoCol && len(cells) > 2 {
		cols = 2
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(6), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		for rowStart := 0; rowStart < len(cells); rowStart += cols {
			if rowStart > 0 {
				rkit.Divider(tk)
			}
			row := cells[rowStart:min(rowStart+cols, len(cells))]
			ui.Row().Style(s.Align(s.Stretch), s.Width(s.Fill)).Children(func() {
				for i, cell := range row {
					if i > 0 {
						ui.Box().Style(s.Width(1), s.NoShrink(true),
							rkit.Bg(tk, func(t *theme.Tokens) s.Color {
								return t.BorderSecondary
							}))
					}
					ui.Column().Style(
						s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
						s.Justify(s.Start),
						s.Padding(style.Pad(spaceLG, spaceXL)),
					).Children(func() {
						ui.Text(cell.Label).Style(
							s.FontSize(11), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
						ui.Row().Style(
							s.Gap(spaceMD), s.Align(s.Center),
						).Children(func() {
							if cell.HasDot {
								rowDot(tk, cell.Dot)
							}
							valueStyle := []s.Attr{
								s.FontSize(13),
								s.FontWeight(s.Weight(600)),
								s.MinWidth(0),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.Text
								}),
							}
							if oneRow {
								// 短值一行不换行,超宽省略不挤邻格。
								valueStyle = append(valueStyle,
									s.SingleLine(true))
							}
							ui.Text(cell.Value).Style(valueStyle...)
							if cell.Sub != "" {
								ui.Text(cell.Sub).Style(
									s.FontSize(fontCaption),
									s.SingleLine(true), s.NoShrink(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.TextTertiary
									}))
							}
						})
					})
				}
			})
		}
	})
}

// turnStepperView 是轮次步进器:‹ 第 N 轮/共 M 轮 ▾ › + 迷你
// 状态条(封顶 12 刻度,超出前置「…共 M 轮」;每轮一枚状态
// 色条,当前靛蓝、失败红、异常琥珀,可点跳轮)。只有一轮
// 时只显示状态条不占步进器。
func (br *bgExecBridge) turnStepperView(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.TurnTotal > 0
	}, func() {
		ui.Row().Style(
			s.Gap(spaceLG), s.Align(s.Center), s.NoShrink(true),
			s.Width(s.Fill), s.Justify(s.End),
		).Children(func() {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.TurnTotal > 1
			}, func() {
				ui.Row().Style(
					s.NoShrink(true), s.Radius(6), s.Align(s.Center),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}),
				).Children(func() {
					br.stepButton(u, "上一轮", "‹", func(v *bgExecSnapshot) int {
						return v.PrevMsgID
					})
					br.turnPickButton(u)
					br.stepButton(u, "下一轮", "›", func(v *bgExecSnapshot) int {
						return v.NextMsgID
					})
				})
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.TurnTotal > bgStripCap
			}, func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return fmt.Sprintf("…共 %d 轮", v.TurnTotal)
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.SingleLine(true),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			br.turnStripView(u)
		})
	})
}

// bgStripCap 是迷你状态条刻度封顶(设计稿最多 12 刻度)。
const bgStripCap = 12

// activityBarView 是当前活动条(移出状态格):琥珀底、
// 状态点+「正在：…」单行省略+右已用时。仅执行中显示。
func (br *bgExecBridge) activityBarView() {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Activity != ""
	}, func() {
		ui.Row().Style(
			s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill),
			s.Radius(6), s.Padding(style.Pad(spaceMD, spaceXL)),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color {
				return t.WarningBg
			}),
		).Children(func() {
			rowDot(tk, rowToneAmber)
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return "正在：" + v.Activity
				}
				return ""
			}).Style(s.FontSize(13), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.WarningText
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.ActivityElapsed
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
	})
}

// stepButton 是步进器左右箭头:到头禁用置灰。
func (br *bgExecBridge) stepButton(u *UI, label, glyph string,
	pick func(*bgExecSnapshot) int) {
	tk := br.Tk
	ui.DynamicOn(func() int {
		if v := br.Snap.Get(); v != nil {
			return pick(v)
		}
		return 0
	}, func(target int) {
		el := ui.ButtonBase().Label(label).Disabled(target == 0)
		if target != 0 {
			el.OnClick(func() {
				u.bgSelectTurn(target)
				br.inv()
			})
		}
		el.Style(
			s.Width(26), s.Height(28), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if target == 0 {
					return s.TextColor(t.TextQuaternary)
				}
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.PrimaryFillQuaternary)))
			}),
		).Children(func() {
			ui.Text(glyph).Style(s.FontSize(13), s.SingleLine(true))
		})
	})
}

// turnPickButton 是步进器中央「第 N 轮/共 M 轮 ▾」:点开
// 单层 Popover 轮次清单(自绘,深度 1),点选跳轮。
func (br *bgExecBridge) turnPickButton(u *UI) {
	tk := br.Tk
	open := ui.NewSignal(false)
	trigger := ui.ButtonBase().Label("选择轮次").OnClick(func() {
		open.Set(!open.Peek())
	}).Style(
		s.MinHeight(28), s.PaddingX(spaceLG), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(design.SelectedSurface(t)),
				s.TextColor(t.PrimaryText))
		}),
	).Children(func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return fmt.Sprintf("第 %d 轮/共 %d 轮 ▾",
					v.TurnIndex, v.TurnTotal)
			}
			return ""
		}).Style(s.FontSize(fontCaption),
			s.FontWeight(s.Weight(600)), s.SingleLine(true))
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Role(ui.RoleMenu).Style(
			s.Radius(6), s.Padding(spaceSM), s.MinWidth(200),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24,
						Color: s.Hex("#000000").Alpha(0.18)}))
			}),
		)
		panel.Children(func() {
			ui.ScrollView().Style(s.MaxHeight(320)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.For(func() []bgTurnSnap {
						if v := br.Snap.Get(); v != nil {
							return v.Turns
						}
						return nil
					}, func(t bgTurnSnap) int { return t.MsgID },
						func(t bgTurnSnap) {
							menuRowRetained(tk, menuItemSnap{
								Key:   strconv.Itoa(t.MsgID),
								Label: t.Label,
							}, func() {
								open.Set(false)
								u.bgSelectTurn(t.MsgID)
								br.inv()
							})
						})
				})
			})
		})
	}, ui.Placement{
		Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8,
		SwallowOutside: true,
	})
}

// turnStripView 是迷你状态条:当前轮附近最多 12 枚状态色条,
// 可点跳轮;当前靛蓝加长,失败红、异常琥珀、执行中靛蓝。
func (br *bgExecBridge) turnStripView(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.Gap(3), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.For(func() []bgTurnSnap {
			if v := br.Snap.Get(); v != nil {
				return v.StripTurns
			}
			return nil
		}, func(t bgTurnSnap) int { return t.MsgID },
			func(t bgTurnSnap) {
				w := float32(12)
				if t.Current {
					w = 18
				}
				ui.ButtonBase().Label(t.Label).OnClick(func() {
					u.bgSelectTurn(t.MsgID)
					br.inv()
				}).Style(
					s.Width(w), s.Height(14), s.NoShrink(true),
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.Justify(s.Center), s.Cursor(s.CursorPointer),
				).Children(func() {
					ui.Box().Style(
						s.Width(w), s.Height(3), s.Radius(2),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							tk2 := tk.Get()
							c := tk2.Border
							switch {
							case t.Current:
								c = tk2.Primary
							case t.Tone >= reportToneError:
								c = tk2.Error
							case t.Tone == reportToneAmber:
								c = tk2.Warning
							case t.Streaming:
								c = tk2.Primary
							}
							return s.Background(c)
						}))
				})
			})
	})
}

// changeRowRetained 是改动段一枚文件行:+N −N 文件名(单击
// 打开,右键文件菜单)+右标注新建/右键定位;已删置灰明示。
func (br *bgExecBridge) changeRowRetained(u *UI, cs bgChangeSnap) {
	tk := br.Tk
	f := cs.File
	row := ui.Row().Style(
		s.Gap(spaceLG), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(spaceSM, 0)),
	)
	u.attachFileMenu(row, br.hostCtx, f)
	row.Children(func() {
		if cs.DiffKnown {
			ui.Text(fmt.Sprintf("+%d", cs.Added)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true), s.MinWidth(28),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.SuccessText
				}))
			ui.Text(fmt.Sprintf("−%d", cs.Removed)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true), s.MinWidth(24),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.ErrorText
				}))
		} else {
			ui.Text("·").Style(
				s.FontSize(fontCaption), s.NoShrink(true),
				s.MinWidth(52),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
		nameEl := ui.ButtonBase().Label("打开 " + f.Name).
			Disabled(!f.Exists)
		if f.Exists {
			nameEl.OnClick(func() {
				u.openOutputFile(br.hostCtx, f, false)
			})
		}
		nameEl.Style(
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Start), s.Grow(1), s.MinWidth(0),
			s.Gap(spaceMD), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if f.Exists {
					return s.TextColor(t.PrimaryText)
				}
				return s.TextColor(t.TextTertiary)
			}),
		).Children(func() {
			ui.Text(f.Display).Style(s.FontSize(13),
				s.SingleLine(true), s.MinWidth(0))
			if !f.Exists {
				ui.Text("已不存在").Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextQuaternary
					}))
			}
		})
		note := "右键定位"
		if cs.IsNew {
			note = "新建 · 右键定位"
		}
		ui.Text(note).Style(
			s.FontSize(fontCaption), s.SingleLine(true),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextQuaternary
			}))
	})
}

// changesView 是改动段:文件行逐行(+N −N/可点/右键)+
// shell 写入未统计明示;改动段外产物单独成段文件行。
func (br *bgExecBridge) changesView(u *UI, v *bgExecSnapshot) {
	tk := br.Tk
	if len(v.Changes) > 0 || v.ShellWrites {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text("改动").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			for _, cs := range v.Changes {
				br.changeRowRetained(u, cs)
			}
			if v.ShellWrites {
				ui.Text("另有 shell 写入未逐文件统计").Style(
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
		})
	}
	if len(v.ArtifactFiles) > 0 {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text("产物").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			for _, f := range v.ArtifactFiles {
				br.changeRowRetained(u, bgChangeSnap{File: f})
			}
		})
	}
}

// runFilesView 是运行记录文件引用行:文件名可点打开、
// 右键文件菜单,已删置灰明示。
func (br *bgExecBridge) runFilesView(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.RunFiles) > 0
	}, func() {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.For(func() []outputFileSnap {
				if v := br.Snap.Get(); v != nil {
					return v.RunFiles
				}
				return nil
			}, func(f outputFileSnap) string {
				return f.Raw + "|" + f.Path
			}, func(f outputFileSnap) {
				row := ui.Row().Style(
					s.Gap(spaceMD), s.Align(s.Center),
					s.Width(s.Fill))
				u.attachFileMenu(row, br.hostCtx, f)
				row.Children(func() {
					ui.Text("–").Style(s.FontSize(13),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
					nameEl := ui.ButtonBase().
						Label("打开 " + f.Name).Disabled(!f.Exists)
					if f.Exists {
						nameEl.OnClick(func() {
							u.openOutputFile(br.hostCtx, f, false)
						})
					}
					nameEl.Style(
						s.Direction(s.Horizontal),
						s.Align(s.Center), s.Justify(s.Start),
						s.Grow(1), s.MinWidth(0), s.Gap(spaceMD),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							if f.Exists {
								return s.TextColor(t.PrimaryText)
							}
							return s.TextColor(t.TextTertiary)
						}),
					).Children(func() {
						ui.Text(f.Display).Style(s.FontSize(13),
							s.SingleLine(true), s.MinWidth(0))
						if !f.Exists {
							ui.Text("已不存在").Style(
								s.FontSize(fontCaption),
								s.SingleLine(true),
								s.NoShrink(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextQuaternary
								}))
						}
					})
				})
			})
		})
	})
}
