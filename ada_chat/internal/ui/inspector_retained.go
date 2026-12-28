package ui

// 检查器 retained 视图(信息架构批1):三页签恒定存在,
// 宽窗右侧单一停靠列 360px(骨架 Row 末列入流),窄窗
// 底部 sheet 入流在消息区与输入区之间(队列与输入区在
// sheet 之下可达,不覆盖)。运行页签:当前轮次+计划任务+
// 子代理列表(复用 subPanel body)+轮次详情/协作入口;
// 产出页签复用工作台 body;能力页签复用能力栏 body。
// 中性灰阶单靛蓝,圆角 ≤6,不弹窗套弹窗。

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// dockView 是宽窗右侧停靠列(对话骨架 Row 末列)。
func (br *inspectorBridge) dockView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(inspectorWidth), s.NoShrink(true),
		s.Height(s.Fill), s.MinHeight(0), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		br.body(u, tk, false)
	})
}

// sheetView 是窄窗底部 sheet:入流占消息区下半,顶部把手+
// 发丝线,圆角 6;其下是队列与输入区,不被覆盖。
func (br *inspectorBridge) sheetView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Percent(45)),
		s.NoShrink(true), s.MinHeight(0), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(1, 0, 0, 0)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
				s.Radius(6))
		})).Children(func() {
		ui.Row().Style(s.Justify(s.Center), s.NoShrink(true),
			s.Padding(style.Pad(spaceMD, 0, 0, 0))).Children(func() {
			ui.Box().Style(s.Width(36), s.Height(4), s.Radius(2),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color {
					return t.Border
				}))
		})
		br.body(u, tk, true)
	})
}

// body 是检查器本体:页签行(运行/产出/能力恒定)+当前
// 页签内容。页签切换只改宿主状态,快照下一帧折算。
func (br *inspectorBridge) body(u *UI, tk *ui.Signal[*theme.Tokens],
	sheet bool) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center),
			s.Gap(spaceMD),
			s.Padding(style.Pad(spaceLG, space2XL, spaceSM, space2XL)),
			s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Gap(spaceSM),
				s.Align(s.Center)).Children(func() {
				for tab, label := range inspectorTabLabels {
					tab, label := tab, label
					br.tabButton(u, tk, tab, label)
				}
			})
			rkit.IconButton(tk, lucide.X(), "关闭检查器", false, func() {
				u.inspectorOpen = false
				u.subPanelSendKey = ""
				br.inv()
			})
		})
		rkit.Divider(tk)
		// 页签内容按快照 Tab 切换;三页签恒定存在,内容为空
		// 时各自明示空状态,不藏页签。
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return strconv.Itoa(v.Tab)
			}
			return "0"
		}, func(string) {
			switch br.snap().Tab {
			case inspectorTabOutput:
				br.outputTab(u, tk)
			case inspectorTabCaps:
				br.capsTab(u, tk)
			default:
				br.runTab(u, tk)
			}
		})
	})
}

// tabButton 是一枚页签:选中灰底圆角 6;运行页签带活跃
// 子代理计数(设计稿「运行 2」),异常时计数换异常数红/
// 琥珀点不藏。
func (br *inspectorBridge) tabButton(u *UI, tk *ui.Signal[*theme.Tokens],
	tab int, label string) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%d|%d|%d|%d", v.Tab, v.Run.ActiveSubs,
			v.Run.Anomaly, v.Run.AnomalyTone)
	}, func(string) {
		v := br.snap()
		selected := v.Tab == tab
		text := label
		if tab == inspectorTabRun && v.Run.ActiveSubs > 0 {
			text = label + " " + strconv.Itoa(v.Run.ActiveSubs)
		}
		ui.ButtonBase().Label("检查器页签 "+label).OnClick(func() {
			u.inspectorTab = tab
			br.inv()
		}).Style(
			s.Grow(1), s.MinHeight(28), s.PaddingX(spaceLG),
			s.Radius(6), s.Gap(spaceSM),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if selected {
					return s.Of(
						s.Background(design.SelectedSurface(t)),
						s.TextColor(t.Text),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid))
				}
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(design.HoverSurface(t))))
			}),
		).Children(func() {
			ui.Text(text).Style(s.FontSize(13), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					if selected {
						return s.FontWeight(s.Weight(600))
					}
					return s.Attr{}
				}))
			if tab == inspectorTabRun && v.Run.Anomaly > 0 {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						if v.Run.AnomalyTone >= 2 {
							return s.Background(t.Error)
						}
						return s.Background(t.Warning)
					}))
			}
		})
	})
}

// runTab 是运行页签:当前轮次、计划任务、子代理、轮次
// 详情与协作入口,单滚动列;每段空状态明示。
func (br *inspectorBridge) runTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
			s.Justify(s.Start),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
		).Children(func() {
			br.runTurnSection(u, tk)
			br.runPlanSection(u, tk)
			br.runSubSection(u, tk)
			br.runDetailSection(u, tk)
		})
	})
}

// sectionHead 是页签内段头:灰字小标题+右侧计数/动作。
func inspectorSectionHead(tk *ui.Signal[*theme.Tokens], title,
	right string) {
	ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontCaption),
			s.FontWeight(s.Weight(600)), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		if right != "" {
			ui.Text(right).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
	})
}

func inspectorEmptyText(tk *ui.Signal[*theme.Tokens], text string) {
	ui.Text(text).Style(s.FontSize(12), s.LineHeight(1.5),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color {
			return t.TextTertiary
		}))
}

func (br *inspectorBridge) runTurnSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		run := br.snap().Run
		return fmt.Sprintf("%s|%v|%d|%d", run.TurnLine,
			run.HasTurns, run.Anomaly, run.AnomalyTone)
	}, func(string) {
		run := br.snap().Run
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "当前轮次", "")
			ui.Text(run.TurnLine).Style(s.FontSize(13),
				s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			// 轮次详情入口贴当前轮次(设计稿轮次卡),窄窗
			// sheet 首屏可达,不埋在滚动底部。异常明示不藏。
			if !run.HasTurns {
				inspectorEmptyText(tk,
					"契约、验证、用量与全量过程会在轮次产生后从这里打开。")
			} else {
				if run.Anomaly > 0 {
					ui.Text(fmt.Sprintf("异常 %d 轮 · 打开详情逐轮核对",
						run.Anomaly)).Style(s.FontSize(12),
						s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							if run.AnomalyTone >= 2 {
								return t.ErrorText
							}
							return t.WarningText
						}))
				}
				ui.Row().Style(s.Justify(s.End), s.Width(s.Fill)).
					Children(func() {
						plainTextButtonRetained(tk, "打开轮次详情 ›",
							func() {
								if sess := u.App.Current(); sess != nil {
									u.openDetail(sess)
								}
								br.inv()
							})
					})
			}
		})
	})
}

func (br *inspectorBridge) runPlanSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snap()
		key := fmt.Sprintf("%v|%d/%d|%v|", v.Run.HasPlan,
			v.Run.PlanDone, v.Run.PlanTotal, v.Run.TodoOverlay)
		for _, step := range v.Run.Steps {
			key += step.Status + "\x00" + step.Content + "\x00"
		}
		return key
	}, func(string) {
		run := br.snap().Run
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			right := ""
			if run.HasPlan {
				right = fmt.Sprintf("%d/%d", run.PlanDone, run.PlanTotal)
			}
			inspectorSectionHead(tk, "计划任务", right)
			if !run.HasPlan {
				inspectorEmptyText(tk,
					"本会话还没有计划任务。机器人制定计划后，步骤与进度会出现在这里。")
				return
			}
			if run.PlanTitle != "" {
				ui.Text(run.PlanTitle).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			}
			for _, step := range run.Steps {
				step := step
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
					s.Width(s.Fill)).Children(func() {
					inspectorStepIcon(tk, step.Status)
					ui.Text(step.Content).Style(s.FontSize(13),
						s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							if step.Status == "completed" {
								return t.TextSecondary
							}
							return t.Text
						}))
					ui.Text(inspectorStepStatusLabel(step.Status)).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							switch step.Status {
							case "completed":
								return t.SuccessText
							case "in_progress":
								return t.WarningText
							case "blocked":
								return t.ErrorText
							}
							return t.TextTertiary
						}))
				})
			}
			// 任务浮层(插件卡)旧头部入口迁到这里,不让它
			// 在中间态不可达。
			ui.Row().Style(s.Justify(s.End), s.Width(s.Fill)).
				Children(func() {
					label := "打开任务浮层"
					if run.TodoOverlay {
						label = "关闭任务浮层"
					}
					plainTextButtonRetainedState(tk, label,
						run.TodoOverlay, func() {
							u.todoOverlayOpen = !u.todoOverlayOpen
							br.inv()
						})
				})
		})
	})
}

// inspectorStepIcon 是计划步骤状态图标(SVG,不用 emoji):
// 完成对勾、进行中实心点、受阻警告、待处理空心圈。
func inspectorStepIcon(tk *ui.Signal[*theme.Tokens], status string) {
	switch status {
	case "completed":
		ui.Icon(lucide.Check()).Style(s.Width(14), s.Height(14),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.SuccessText
			}))
	case "in_progress":
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4),
			s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color {
				return t.Warning
			}))
	case "blocked":
		ui.Icon(lucide.CircleAlert()).Style(s.Width(14), s.Height(14),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.ErrorText
			}))
	default:
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.TextQuaternary),
					s.BorderStyle(s.Solid))
			}))
	}
}

func (br *inspectorBridge) runSubSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		inspectorSectionHead(tk, "子代理", "")
		ui.Text(func() string {
			return br.snap().Run.SubCountLine
		}).Style(s.FontSize(fontCaption), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		// 复用子代理列表 body(发消息/停止/详情都在行内)。
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			u.subPanelBridge().panelRows(u, tk)
		})
	})
}

// runDetailSection 是协作入口(旧头部「协作」迁入;轮次
// 详情入口在当前轮次段)。无编排时整段不展示。
func (br *inspectorBridge) runDetailSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		run := br.snap().Run
		return fmt.Sprintf("%d|%d", run.LeaderID, run.CollabTasks)
	}, func(string) {
		run := br.snap().Run
		if run.LeaderID == 0 {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "协作",
				fmt.Sprintf("任务 %d", run.CollabTasks))
			ui.Row().Style(s.Gap(spaceMD), s.Justify(s.End),
				s.Width(s.Fill)).Children(func() {
				plainTextButtonRetained(tk, "协作名单 ›", func() {
					u.openCollabPage(run.LeaderID, collabTabRoster)
					br.inv()
				})
				plainTextButtonRetained(tk, "协作任务板 ›", func() {
					u.openCollabPage(run.LeaderID, collabTabBoard)
					br.inv()
				})
			})
		})
	})
}

// outputTab 是产出页签:有工作台/预览时复用工作台 body
// (四文件页签/渲染/复制都在),否则明示空状态。产出文件
// 清单迁入是批2,本批先保证工作台可达。
func (br *inspectorBridge) outputTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snap()
		return fmt.Sprintf("%v|%v", v.HasWorkbench, v.HasPreview)
	}, func(string) {
		v := br.snap()
		if v.HasWorkbench || v.HasPreview {
			u.chatShellBridge().workbenchBodyRetained(u, tk)
			return
		}
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Start), s.Gap(spaceMD),
			s.Padding(style.Pad(spaceXL, space2XL))).Children(func() {
			inspectorSectionHead(tk, "产出", "")
			inspectorEmptyText(tk,
				"本会话还没有任务工作台。机器人建立工作台后，计划、笔记、错误与交付物会出现在这里；产出文件也可从对话结论中打开预览。")
		})
	})
}

// capsTab 是能力页签:复用能力栏 body(工具/技能/插件
// 三分类与明细都在),无机器人时明示空状态。
func (br *inspectorBridge) capsTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return strconv.FormatBool(br.snap().CapsAvailable)
	}, func(string) {
		if br.snap().CapsAvailable {
			capsBr := u.capsBridge()
			capsBr.Builds++
			capsBr.view(u)
			return
		}
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Start), s.Gap(spaceMD),
			s.Padding(style.Pad(spaceXL, space2XL))).Children(func() {
			inspectorSectionHead(tk, "能力", "")
			inspectorEmptyText(tk,
				"当前会话没有绑定机器人，暂无工具、技能与插件清单。")
		})
	})
}
