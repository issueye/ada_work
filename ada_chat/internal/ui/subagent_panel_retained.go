package ui

// 子代理列表:只在检查器子代理页签内(检查器深化批6,
// 设计稿 inspector3)。计数行(活跃/排队/共,失败右置)+
// 全部/活跃/已结束筛选段+活跃组/已结束组,状态只在行首
// meta 行报一次(色字+档案/模型/派发方式或步数指标)。
// 同一时刻只展开一行:展开区含计划步骤清单(宿主投影
// details.planSteps,无计划明示)、步数/工具/用时、输入
// 输出缓存 token、steer 输入+送达状态、停止行内确认
// (弹窗深度≤1,不叠弹窗)、详情入口。已结束行报完成
// 摘要/失败原因,可续聊,主轮运行中明示不可续聊。
// steer/stop 走 d5a27f44 句柄口径(App.SteerSubagent/
// StopSubagent 按 details.handle 寻址),失败 toast 明示
// 不静默、草稿保留。

import (
	"fmt"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// 子代理筛选段:全部/活跃/已结束。
const (
	subFilterAll = iota
	subFilterActive
	subFilterDone
)

type subPanelRow struct {
	View        SubagentView
	Expanded    bool
	StopConfirm bool
}

type subPanelSnapshot struct {
	CountLine string
	FailLine  string
	Filter    int
	Active    int
	Done      int
	Total     int
	Rows      []subPanelRow
}

type subPanelBridge struct {
	*rkit.Bridge[subPanelSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) subPanelBridge() *subPanelBridge {
	if u.subPanelRetained == nil {
		u.subPanelRetained = &subPanelBridge{
			Bridge: rkit.NewBridge[subPanelSnapshot](),
		}
	}
	return u.subPanelRetained
}

func (br *subPanelBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// subagentPanel 是列表宿主帧入口:折算当前会话投影推送,
// 检查器子代理页签打开且有活跃子代理时保帧刷新用时/活动。
// Esc 关闭归检查器壳,不在此抢。
func (u *UI) subagentPanel(c *hostui.Context) {
	br := u.subPanelBridge()
	br.hostCtx = c
	snap := &subPanelSnapshot{Filter: u.subPanelFilter}
	if sess := u.App.Current(); sess != nil {
		views := subagentViewsOf(sess, time.Now())
		active, queued, total := subagentCounts(views)
		failed := 0
		for _, v := range views {
			if v.Status == SubagentFailed {
				failed++
			}
		}
		snap.Active, snap.Total = active, total
		snap.Done = total - active
		snap.CountLine = subPanelCountLine(active, queued, total)
		if failed > 0 {
			snap.FailLine = fmt.Sprintf("失败 %d", failed)
		}
		for _, v := range views {
			if u.subPanelFilter == subFilterActive && !v.Active() {
				continue
			}
			if u.subPanelFilter == subFilterDone && v.Active() {
				continue
			}
			v.SteerNote = u.App.SubagentSteerNote(sess.ID, v.CallID)
			snap.Rows = append(snap.Rows, subPanelRow{
				View:        v,
				Expanded:    u.subPanelSendKey == v.Key && v.Key != "",
				StopConfirm: u.subPanelStopKey == v.Key && v.Key != "",
			})
			if u.inspectorExpanded() && u.inspectorTab == inspectorTabSub &&
				v.Active() {
				c.MarkSpinnerActive()
			}
		}
	}
	br.Push(snap, theme.TokensOf(c.Beta()))
}

// subPanelCountLine 是计数口径明示(设计稿 inspector3):
// 活跃 · 排队 · 共;无排队时不单列排队,空会话活跃 0 共 0。
func subPanelCountLine(active, queued, total int) string {
	if queued > 0 {
		return fmt.Sprintf("活跃 %d · 排队 %d · 共 %d", active, queued, total)
	}
	return fmt.Sprintf("活跃 %d · 共 %d", active, total)
}

// panelRows 是子代理页签本体:计数行+筛选段+分组列表,
// 空状态明示下一步。For 只认行 Key(组头为伪行):步数/
// 工具/用时变化只更新绑定文本,不整行替换——整行替换
// 发生在按下与抬起之间会吞点击。
func (br *subPanelBridge) panelRows(u *UI, tk *ui.Signal[*theme.Tokens]) {
	// 计数行:左计数、右失败数(无失败不占位)。
	ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.CountLine
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.FailLine
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
	// 筛选段(有子代理才显示,空状态设计稿无筛选)。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Total > 0
	}, func() {
		ui.Row().Label("子代理筛选").Role(ui.RoleTabList).
			FocusGroup(ui.Horizontal).
			Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
			br.filterChip(u, tk, subFilterAll, "全部", func(v *subPanelSnapshot) int {
				return v.Total
			})
			br.filterChip(u, tk, subFilterActive, "活跃", func(v *subPanelSnapshot) int {
				return v.Active
			})
			br.filterChip(u, tk, subFilterDone, "已结束", func(v *subPanelSnapshot) int {
				return v.Done
			})
		})
	})
	// 空状态:本会话还没有子代理+下一步。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v == nil || v.Total == 0
	}, func() {
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start), s.PaddingY(spaceLG)).Children(func() {
			ui.Text("本会话还没有子代理").Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text("机器人派发子任务后会出现在这里，可看计划、发消息纠偏或单独停止。").
				Style(s.FontSize(12), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			ui.Text("下一步：在对话里让机器人把可并行的核查拆出去派发。").
				Style(s.FontSize(12), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			ui.Row().Style(s.Gap(spaceMD)).Children(func() {
				rkit.Button(tk, "去对话派发", rkit.BtnOutline, func() {
					u.closeInspector()
					br.inv()
				})
				plainTextButtonRetained(tk, "查看运行 ›", func() {
					u.openInspector(inspectorTabRun)
					br.inv()
				})
			})
		})
	})
	// 筛选后无行(有子代理但该组为空)明示,不空白。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Total > 0 && len(v.Rows) == 0
	}, func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil &&
				v.Filter == subFilterActive {
				return "没有活跃的子代理，已结束的在「已结束」筛选里。"
			}
			return "还没有已结束的子代理，活跃的在「活跃」筛选里。"
		}).Style(s.FontSize(12), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
	})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.Rows) > 0
	}, func() {
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.For(func() []string {
				v := br.Snap.Get()
				if v == nil {
					return nil
				}
				var keys []string
				group := ""
				for _, row := range v.Rows {
					g := "group:done"
					if row.View.Active() {
						g = "group:active"
					}
					if g != group {
						keys = append(keys, g)
						group = g
					}
					keys = append(keys, row.View.Key)
				}
				return keys
			}, func(key string) string { return key },
				func(key string) {
					if strings.HasPrefix(key, "group:") {
						br.groupHead(tk, key)
						return
					}
					br.panelRowView(u, tk, key)
				})
		})
	})
}

// filterChip 是一枚筛选段:选中中性灰底+600,未选描边;
// 计数恒显示,无障碍名带筛选口径,方向键移焦点同步选中。
func (br *subPanelBridge) filterChip(u *UI, tk *ui.Signal[*theme.Tokens],
	filter int, label string, count func(*subPanelSnapshot) int) {
	selected := func() bool {
		v := br.Snap.Get()
		return v != nil && v.Filter == filter
	}
	el := rkit.FocusRing(ui.ButtonBase().
		Label("筛选" + label + "子代理").Role(ui.RoleTab).
		AccessSelected(selected).Checked(selected).
		OnClick(func() {
			u.subPanelFilter = filter
			br.inv()
		}))
	el.OnKey(func(ev ui.KeyEvent) bool {
		rkit.TabIndexPick(ev, 3, filter, func(to int) {
			u.subPanelFilter = to
			br.inv()
		})
		return false
	})
	el.Style(s.Height(26), s.PaddingX(spaceLG), s.Radius(6),
		s.Gap(spaceSM), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if selected() {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(s.Transparent), s.BorderStyle(s.Solid))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid),
				s.Hover(s.Background(design.HoverSurface(t))))
		})).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if selected() {
					return s.FontWeight(s.Weight(600))
				}
				return s.FontWeight(s.Weight(400))
			}))
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return fmt.Sprintf("%d", count(v))
			}
			return "0"
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextQuaternary
			}))
	})
}

// groupHead 是活跃/已结束组头(灰字+计数)。
func (br *subPanelBridge) groupHead(tk *ui.Signal[*theme.Tokens], key string) {
	ui.Text(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		if key == "group:active" {
			return fmt.Sprintf("活跃 %d", v.Active)
		}
		return fmt.Sprintf("已结束 %d", v.Done)
	}).Style(s.FontSize(fontCaption), s.SingleLine(true),
		s.PaddingY(spaceSM),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color {
			return t.TextQuaternary
		}))
}

// rowOf 按 Key 取当前行快照(绑定内读信号被跟踪)。
func (br *subPanelBridge) rowOf(key string) (subPanelRow, bool) {
	v := br.Snap.Get()
	if v == nil {
		return subPanelRow{}, false
	}
	for _, row := range v.Rows {
		if row.View.Key == key {
			return row, true
		}
	}
	return subPanelRow{}, false
}

// subStatusColor 是行首状态色字/点色(设计稿 inspector3):
// 运行靛蓝、排队/超时/中断琥珀、完成绿、失败红。
func subStatusColor(t *theme.Tokens, v SubagentView) s.Color {
	switch v.Status {
	case SubagentRunning:
		return t.PrimaryText
	case SubagentQueued, SubagentTimeout, SubagentStopped:
		return t.WarningText
	case SubagentDone:
		return t.SuccessText
	case SubagentFailed:
		return t.ErrorText
	}
	return t.TextTertiary
}

func subDotColor(t *theme.Tokens, v SubagentView) s.Color {
	switch v.Status {
	case SubagentRunning:
		return t.Primary
	case SubagentQueued, SubagentTimeout, SubagentStopped:
		return t.Warning
	case SubagentDone:
		return t.Success
	case SubagentFailed:
		return t.Error
	}
	return t.TextTertiary
}

// subMetaRest 是状态字之后的 meta:活跃报档案·模型·派发
// 方式,已结束报步数/工具/用时。状态只在此报一次。
func subMetaRest(v SubagentView) string {
	if !v.Active() {
		return v.MetricsShort()
	}
	var parts []string
	if v.Agent != "" {
		parts = append(parts, v.Agent)
	}
	if v.Status == SubagentQueued {
		parts = append(parts, "排队等待执行")
	} else {
		if v.Model != "" {
			parts = append(parts, v.Model)
		}
		if v.Async {
			parts = append(parts, "异步派发")
		} else {
			parts = append(parts, "同步派发")
		}
	}
	return strings.Join(parts, " · ")
}

// panelRowView 是一行子代理:行首(点+标题+右侧时间,点按
// 展开/收起)+meta 行+活动/结论行+动作行;展开时多计划/
// 指标/用量/输入/停止确认。全部文本走绑定,按钮只建一次。
func (br *subPanelBridge) panelRowView(u *UI,
	tk *ui.Signal[*theme.Tokens], key string) {
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, spaceXL)), s.Radius(radiusCard),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			row, _ := br.rowOf(key)
			if row.Expanded {
				return s.Background(tk.Get().BgLayout)
			}
			return s.Background(s.Transparent)
		})).Children(func() {
		// 行首:整行可点展开/收起(同一时刻只展开一行)。
		head := rkit.FocusRing(ui.ButtonBase().Label(func() string {
			row, _ := br.rowOf(key)
			verb := "展开"
			if row.Expanded {
				verb = "收起"
			}
			return verb + "子代理「" + row.View.Title() + "」"
		}).OnClick(func() {
			if u.subPanelSendKey == key {
				u.subPanelSendKey = ""
				u.subPanelStopKey = ""
			} else {
				u.subPanelSendKey = key
				u.subPanelDraft = ""
				u.subPanelStopKey = ""
			}
			br.inv()
		}))
		head.Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill),
			s.Direction(s.Horizontal), s.Cursor(s.CursorPointer),
			s.Radius(6),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(design.HoverSurface(tk.Get())))
			})).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					row, _ := br.rowOf(key)
					return s.Background(subDotColor(tk.Get(), row.View))
				}))
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return row.View.Title()
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return row.View.RightLabel
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextQuaternary
				}))
		})
		// meta 行:状态色字只报一次+档案/模型或指标。
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingX(spaceLG)).Children(func() {
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return row.View.StatusLabel()
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					row, _ := br.rowOf(key)
					return s.TextColor(subStatusColor(tk.Get(), row.View))
				}))
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return subMetaRest(row.View)
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		// 活动/结论/失败原因一行(可换行,320 不挤叠)。
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && subDetailText(row.View) != ""
		}, func() {
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return subDetailText(row.View)
			}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				s.PaddingX(spaceLG),
				s.Dynamic(func() s.Attr {
					row, _ := br.rowOf(key)
					if row.View.Status == SubagentFailed {
						return s.TextColor(tk.Get().ErrorText)
					}
					return s.TextColor(tk.Get().TextSecondary)
				}))
		})
		// 展开区:计划/指标/用量/输入/停止确认。
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.Expanded
		}, func() {
			br.panelExpanded(u, tk, key)
		})
		br.panelRowActions(u, tk, key)
	})
}

// subDetailText 是行内活动/结论:活跃看当前活动,已结束
// 看结论首句,失败优先报失败原因原文。
func subDetailText(v SubagentView) string {
	if v.Status == SubagentFailed && v.Error != "" {
		return v.Error
	}
	if v.Status == SubagentQueued {
		return "" // 排队口径已在 meta 行,不重复报
	}
	return v.DetailLine()
}

// panelExpanded 是展开区:计划清单(左竖线+勾选/进行中/
// 待办,无计划明示)+步数工具用时+用量+steer/续聊输入
// 或不可发原因+停止确认。计划区按计划签名重建,输入区
// 不随计划刷新重建(不丢焦点/草稿)。
func (br *subPanelBridge) panelExpanded(u *UI,
	tk *ui.Signal[*theme.Tokens], key string) {
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start), s.PaddingX(spaceLG)).Children(func() {
		ui.DynamicOn(func() string {
			row, _ := br.rowOf(key)
			var b strings.Builder
			for _, st := range row.View.PlanSteps {
				b.WriteString(st.ID + "\x00" + st.Content + "\x00" +
					st.Status + "\x01")
			}
			return b.String()
		}, func(string) {
			row, ok := br.rowOf(key)
			if !ok {
				return
			}
			if len(row.View.PlanSteps) == 0 {
				ui.Text("还没有计划：子代理建计划后步骤会显示在这里。").
					Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				return
			}
			ui.Row().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(1), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.Background(tk.Get().BorderSecondary)
					}))
				ui.Column().Style(s.Gap(spaceSM), s.Grow(1),
					s.MinWidth(0), s.Justify(s.Start)).Children(func() {
					for _, st := range row.View.PlanSteps {
						st := st
						ui.Row().Style(s.Gap(spaceMD),
							s.Align(s.Center), s.Width(s.Fill)).Children(func() {
							subPlanStepIcon(tk, st.Status)
							ui.Text(st.Content).Style(
								s.FontSize(12), s.LineHeight(1.5),
								s.Grow(1), s.MinWidth(0),
								s.Dynamic(func() s.Attr {
									t := tk.Get()
									if st.Status == "in_progress" {
										return s.Of(s.TextColor(t.Text),
											s.FontWeight(s.Weight(600)))
									}
									return s.TextColor(t.TextSecondary)
								}))
						})
					}
				})
			})
		})
		// 步数/工具/用时+用量(无数据明示,不编造 0)。
		ui.Text(func() string {
			row, _ := br.rowOf(key)
			parts := []string{}
			if m := row.View.MetricsLine(); m != "" {
				parts = append(parts, m)
			}
			if u := row.View.Usage.InspectorLine(); u != "" {
				parts = append(parts, u)
			}
			if len(parts) == 0 {
				return "暂无步数与用量数据。"
			}
			return strings.Join(parts, "\n")
		}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		// 输入区:活跃 steer、已结束可续聊;不可发明示原因。
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && subCanInput(row.View)
		}, func() {
			if row, ok := br.rowOf(key); ok {
				br.panelSendRow(u, tk, row.View)
			}
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && !subCanInput(row.View)
		}, func() {
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				if !row.View.CanSend {
					return "无子会话 id，不能续聊。"
				}
				return "主轮运行中，结束后可续聊重派。"
			}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		// 停止确认(行内展开,不叠弹窗):后果明示+确认/取消。
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.StopConfirm && row.View.Active()
		}, func() {
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start), s.Padding(style.Pad(spaceLG)),
				s.Radius(radiusCard),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid))
				})).Children(func() {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
					ui.Icon(lucide.CircleAlert()).Style(
						s.Width(14), s.Height(14), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.ErrorText
						}))
					ui.Text(func() string {
						row, _ := br.rowOf(key)
						return "停止「" + row.View.Title() + "」？"
					}).Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				})
				ui.Text("停止后已完成的步骤保留，结论按已中断汇报。").
					Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				ui.Row().Style(s.Gap(spaceMD), s.Justify(s.End),
					s.Width(s.Fill)).Children(func() {
					rkit.Button(tk, "取消", rkit.BtnOutline, func() {
						u.subPanelStopKey = ""
						br.inv()
					})
					rkit.Button(tk, "确认停止", rkit.BtnDanger, func() {
						row, ok := br.rowOf(key)
						if !ok {
							return
						}
						v := row.View
						u.subPanelStopKey = ""
						if _, err := u.App.StopSubagent(v.SessionID,
							v.TurnID, v.CallID); err != nil {
							br.toast("停止子代理失败", err.Error(), true)
						}
						br.inv()
					})
				})
			})
		})
	})
}

// subPlanStepIcon 是展开区计划步骤图标(设计稿
// inspector3):完成绿勾、进行中靛蓝实心点、受阻红警示、
// 待办空心圈。与任务浮卡共享图标只差进行中色(此处随
// 运行中状态色)。
func subPlanStepIcon(tk *ui.Signal[*theme.Tokens], status string) {
	if status != "in_progress" {
		inspectorStepIcon(tk, status)
		return
	}
	ui.Box().Label("进行中").Tooltip("进行中").
		Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Primary }))
}

// subCanInput 报告展开区能否发消息:活跃 steer 恒可,
// 已结束需有子会话且主轮不在跑(互斥明示不假按钮)。
func subCanInput(v SubagentView) bool {
	if v.Active() {
		return true
	}
	return v.CanSend && !v.ParentRunning
}

func (br *subPanelBridge) toast(title, desc string, isErr bool) {
	if br.hostCtx == nil {
		return
	}
	typ := hostui.ToastSuccess
	if isErr {
		typ = hostui.ToastError
	}
	hostui.ShowToast(br.hostCtx, hostui.ToastProps{
		Title: title, Description: desc, Type: typ,
	})
}

// panelRowActions 是动作行:左送达状态(展开时),右动作。
// 活跃:发消息(未展开)/停止/详情;已结束:续聊(未展开,
// 不可续聊明示)/详情。停止先行内确认,不直接停。
func (br *subPanelBridge) panelRowActions(u *UI,
	tk *ui.Signal[*theme.Tokens], key string) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill), s.PaddingX(spaceLG)).Children(func() {
		ui.Text(func() string {
			row, _ := br.rowOf(key)
			if row.Expanded {
				return row.View.SteerNote
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		expand := func() {
			u.subPanelSendKey = key
			u.subPanelDraft = ""
			u.subPanelStopKey = ""
			br.inv()
		}
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.View.Active() && !row.Expanded
		}, func() {
			plainTextButtonRetained(tk, "发消息", expand)
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.View.Active() && !row.StopConfirm
		}, func() {
			// 停止红字(设计稿):纯文字危险动作。
			el := rkit.FocusRing(ui.ButtonBase().Label("停止").OnClick(func() {
				u.subPanelSendKey = key
				u.subPanelStopKey = key
				br.inv()
			}))
			el.Style(s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(6),
				s.NoShrink(true), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.TextColor(t.ErrorText),
						s.Hover(s.Background(design.HoverSurface(t))))
				})).Children(func() {
				ui.Text("停止").Style(s.FontSize(12), s.SingleLine(true))
			})
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && !row.Expanded &&
				row.View.CanSend && !row.View.ParentRunning
		}, func() {
			plainTextButtonRetained(tk, "续聊", expand)
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && !row.Expanded &&
				(!row.View.CanSend || row.View.ParentRunning)
		}, func() {
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				if !row.View.CanSend {
					return "不能续聊"
				}
				return "主轮运行中，结束后可续聊重派"
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		plainTextButtonRetained(tk, "详情 ›", func() {
			if row, ok := br.rowOf(key); ok {
				u.openTaskModalByView(row.View)
			}
			br.inv()
		})
	})
}

// panelSendRow 是展开区发消息输入:活跃走 steer(送达状态
// toast+行内 SteerNote 明示,失败不静默保留草稿),已结束
// 走续聊通道。发送后保持展开看送达/计划。
func (br *subPanelBridge) panelSendRow(u *UI, tk *ui.Signal[*theme.Tokens], v SubagentView) {
	field := newDraftField(u.subPanelDraft, func() string {
		_ = br.Snap.Get()
		return u.subPanelDraft
	})
	placeholder := "补充要求，下一步读到…"
	if !v.Active() {
		placeholder = "续聊「" + v.Title() + "」，带上下文继续…"
	}
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			field.input(tk, "给子代理发消息", placeholder,
				func(val string) { u.subPanelDraft = val }, br.inv)
		})
		rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
			text := strings.TrimSpace(u.subPanelDraft)
			if text == "" {
				return
			}
			row, ok := br.rowOf(v.Key)
			if ok {
				v = row.View
			}
			if v.Active() {
				delivery, err := u.App.SteerSubagent(v.SessionID, v.TurnID,
					v.CallID, text)
				if err != nil {
					br.toast("发送失败，未送达", err.Error(), true)
					br.inv()
					return
				}
				title := "已送达「" + v.Title() + "」，下一步读到"
				if delivery == "queued" {
					title = "已排入「" + v.Title() + "」，启动后送达"
				}
				u.subPanelDraft = ""
				br.toast(title, "", false)
				br.inv()
				return
			}
			if err := u.App.ContinueSubagent(v.SessionID, v.TurnID,
				v.CallID, text); err != nil {
				br.toast("续聊发送失败", err.Error(), true)
				br.inv()
				return
			}
			u.subPanelDraft = ""
			br.toast("已发送给「"+v.Title()+"」子代理", "", false)
			br.inv()
		})
	})
}
