package ui

// 检查器 retained 视图(信息架构批1 壳+批2 内容):三页签
// 恒定存在,宽窗右侧单一停靠列 360px(骨架 Row 末列入流),
// 窄窗底部 sheet 入流在消息区与输入区之间(队列与输入区在
// sheet 之下可达,不覆盖)。运行页签:当前轮次+计划任务
// (含 overlay 插件槽)+子代理列表+轮次详情/协作入口+
// header_action 插件槽;产出页签:产出文件清单+工作台四
// 文件合并单滚动;能力页签:技能/工具/插件+记忆块入口+
// panel.right 插件槽。旧壳整删,内容只在此出现。
// 中性灰阶单靛蓝,圆角 ≤6,不弹窗套弹窗。

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/design"
	chatplugins "ada_chat/internal/plugins"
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
				return strconv.Itoa(v.Tab) + "|" +
					strconv.FormatBool(v.DetailDrill)
			}
			return "0|false"
		}, func(string) {
			switch br.snap().Tab {
			case inspectorTabOutput:
				br.outputTab(u, tk)
			case inspectorTabCaps:
				br.capsTab(u, tk)
			default:
				if br.snap().DetailDrill {
					br.detailDrillTab(u, tk)
				} else {
					br.runTab(u, tk)
				}
			}
		})
	})
}

// tabButton 是一枚页签:选中灰底圆角 6;运行页签带活跃
// 子代理计数(设计稿「运行 2」),异常时红/琥珀点不藏。
// 按钮元素只建一次:计数/选中态/异常点走绑定,不随快照
// 变化整钮重建——重建发生在按下与抬起之间会吞点击,
// 右侧按钮要点几次才生效即由此来。
func (br *inspectorBridge) tabButton(u *UI, tk *ui.Signal[*theme.Tokens],
	tab int, label string) {
	selected := func() bool {
		v := br.Snap.Get()
		return v != nil && v.Tab == tab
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
			if selected() {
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
		ui.Text(func() string {
			if tab == inspectorTabRun {
				if v := br.Snap.Get(); v != nil &&
					v.Run.ActiveSubs > 0 {
					return label + " " +
						strconv.Itoa(v.Run.ActiveSubs)
				}
			}
			return label
		}).Style(s.FontSize(13), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if selected() {
					return s.FontWeight(s.Weight(600))
				}
				return s.Attr{}
			}))
		if tab == inspectorTabRun {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.Run.Anomaly > 0
			}, func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						if v := br.Snap.Get(); v != nil &&
							v.Run.AnomalyTone >= 2 {
							return s.Background(t.Error)
						}
						return s.Background(t.Warning)
					}))
			})
		}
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
			br.runStatusCardSection(u, tk)
			br.runDetailSection(u, tk)
			br.runPluginSection(u, tk)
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

// runTurnSection 是当前轮次段:轮次行/异常行走绑定,
// 「打开轮次详情」按钮只建一次不随用时逐秒重建吞点击;
// 结构只随有无轮次切换。
func (br *inspectorBridge) runTurnSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		inspectorSectionHead(tk, "当前轮次", "")
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.Run.TurnLine
			}
			return ""
		}).Style(s.FontSize(13), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		// 轮次详情入口贴当前轮次(设计稿轮次卡),窄窗
		// sheet 首屏可达,不埋在滚动底部。异常明示不藏。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || !v.Run.HasTurns
		}, func() {
			inspectorEmptyText(tk,
				"契约、验证、用量与全量过程会在轮次产生后从这里打开。")
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Run.HasTurns && v.Run.Anomaly > 0
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return fmt.Sprintf(
						"异常 %d 轮 · 打开详情逐轮核对", v.Run.Anomaly)
				}
				return ""
			}).Style(s.FontSize(12), s.LineHeight(1.5),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if v := br.Snap.Get(); v != nil &&
						v.Run.AnomalyTone >= 2 {
						return s.TextColor(t.ErrorText)
					}
					return s.TextColor(t.WarningText)
				}))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Run.HasTurns
		}, func() {
			ui.Row().Style(s.Justify(s.End), s.Width(s.Fill)).
				Children(func() {
					plainTextButtonRetained(tk, "打开轮次详情 ›",
						func() {
							if sess := u.App.Current(); sess != nil {
								u.openLatestTurnDetail(sess)
							}
							br.inv()
						})
				})
		})
	})
}

func (br *inspectorBridge) runPlanSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		key := fmt.Sprintf("%v|%d/%d|%s|%v|", v.Run.HasPlan,
			v.Run.PlanDone, v.Run.PlanTotal, v.Run.OverlaySlot,
			v.Run.TodoCard)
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
			}
			// 去重(批3):todo 卡在槽且有计划时步骤只由卡
			// 呈现,宿主不重复画标题/步骤;卡不在槽(停用)
			// 时宿主步骤兜底,计划不因插件停用而消失。
			hostSteps := run.HasPlan && !run.TodoCard
			if hostSteps && run.PlanTitle != "" {
				ui.Text(run.PlanTitle).Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
			}
			steps := run.Steps
			if !hostSteps {
				steps = nil
			}
			for _, step := range steps {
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
			// 计划段只画 todo 卡(批3 分段):回顾/宠物等
			// 状态卡在状态卡段,不再挤计划段冒充计划内容。
			// 无计划时任务卡自隐。
			if run.TodoCard && u.Plugins != nil {
				ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					u.Plugins.DrawOwnedRetained(
						chatplugins.SlotChatOverlayTopRight,
						todoPanelPluginID)
				})
			}
		})
	})
}

// runStatusCardSection 是 overlay 槽状态卡段(批3 从计划段
// 分出):回顾/宠物等卡在此,不冒充计划内容。检查器关时卡
// 不出现是既定口径(桌面宠物独立窗口不受影响),段内明示。
func (br *inspectorBridge) runStatusCardSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		return v.Run.OverlaySlot + "|" +
			strconv.FormatBool(v.Run.StatusCards)
	}, func(string) {
		run := br.snap().Run
		if !run.StatusCards || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "状态卡", "")
			inspectorEmptyText(tk,
				"回顾、宠物等插件卡随检查器开合展示；桌面宠物不受影响。")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetainedExcept(
					chatplugins.SlotChatOverlayTopRight,
					todoPanelPluginID)
			})
		})
	})
}

// runPluginSection 是 chat.header_action 插件槽段(批2 从
// 头部迁入运行页签):插件的会话动作在此,不再挤头部;
// 无插件占槽时整段不展示。
func (br *inspectorBridge) runPluginSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return br.snapTracked().Run.HeaderSlot
	}, func(string) {
		if br.snap().Run.HeaderSlot == "" || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "插件动作", "")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetained(plugin.SlotChatHeader)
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
			if v := br.Snap.Get(); v != nil {
				return v.Run.SubCountLine
			}
			return ""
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
		run := br.snapTracked().Run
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
					u.openBoardCollab(run.LeaderID, collabTabRoster)
					br.inv()
				})
				plainTextButtonRetained(tk, "协作任务板 ›", func() {
					u.openBoardCollab(run.LeaderID, collabTabBoard)
					br.inv()
				})
			})
		})
	})
}

// outputTab 是产出页签(批2):产出文件清单(本会话全部轮次
// 聚合,打开/定位/复制/右键菜单与结论下清单同行)+工作台
// 四文件(计划/笔记/错误/交付物)合并单滚动列;无产出/无
// 工作台各自明示空状态,页签恒定不藏。工作台旧页头已去,
// 标题在此段头、关闭收敛到检查器页签行,打开目录在路径行。
func (br *inspectorBridge) outputTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
			s.Justify(s.Start),
			s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
		).Children(func() {
			br.outputFilesSection(u, tk)
			rkit.Divider(tk)
			br.outputWorkbenchSection(u, tk)
		})
	})
}

func (br *inspectorBridge) outputFilesSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		key := ""
		for _, f := range v.Outputs {
			key += f.Path + "\x00" + f.Raw + "\x00" +
				strconv.FormatBool(f.Exists) + "\x00"
		}
		return key
	}, func(string) {
		files := br.snap().Outputs
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			right := ""
			if len(files) > 0 {
				right = strconv.Itoa(len(files)) + " 个"
			}
			inspectorSectionHead(tk, "产出文件", right)
			if len(files) == 0 {
				inspectorEmptyText(tk,
					"本会话还没有产出文件。机器人交付文件后会出现在这里，单击打开、右键可定位/复制路径/预览。")
				return
			}
			for _, f := range files {
				outputFileRowRetained(u, tk, br.hostCtx, f)
			}
		})
	})
}

func (br *inspectorBridge) outputWorkbenchSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		return fmt.Sprintf("%v|%v", v.HasWorkbench, v.HasPreview)
	}, func(string) {
		v := br.snap()
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			inspectorSectionHead(tk, "任务工作台", "")
			if v.HasWorkbench || v.HasPreview {
				u.chatShellBridge().workbenchBodyRetained(u, tk)
				return
			}
			inspectorEmptyText(tk,
				"本会话还没有任务工作台。机器人建立工作台后，计划、笔记、错误与交付物会出现在这里。")
		})
	})
}

// capsTab 是能力页签(批2):技能/工具/该机器人插件+记忆块
// 入口+panel.right 插件槽(见 caps_retained.go),旧能力栏
// 页头已去;无机器人且无插件卡时明示空状态。
func (br *inspectorBridge) capsTab(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return strconv.FormatBool(br.snapTracked().CapsAvailable)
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
				"当前会话没有绑定机器人，暂无技能、工具与插件清单。")
		})
	})
}

// detailDrillTab 是运行页签轮次详情下钻(批3):复用详情
// body 单栏纵贯,顶部返回运行;与运行列表互斥呈现,深度 1。
func (br *inspectorBridge) detailDrillTab(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start),
		s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
	).Children(func() {
		bg := u.bgExecBridge()
		bg.Builds++
		bg.view(u)
	})
}
