package ui

// 会话面板 retained 视图(检查器移除批):轮次详情/产出/
// 能力三弹窗正文,复用原检查器页签段组件——轮次详情一级
// 呈现后接状态卡/协作/插件动作段;产出文件清单+任务
// 工作台合并单滚动;能力技能/工具/插件+记忆块入口+
// panel.right 插件槽。子代理列表整删,归任务列表/弹窗。
// 中性灰阶单靛蓝,不弹窗套弹窗。

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/plugin"

	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// panelHead 是弹窗标题行:标题+上下文+关闭(弹窗壳 Bare,
// 标题在此自绘;Esc/遮罩关闭归原生 Dialog)。
func (br *sessionPanelBridge) panelHead(u *UI,
	tk *ui.Signal[*theme.Tokens], key, title string, closeFn func()) {
	br.panelHeadCtx(u, tk, key, title, nil, closeFn)
}

// panelHeadCtx 同 panelHead,标题后带灰字上下文(机器人 ·
// 第 N 轮),ctx 为 nil 时不展示。
func (br *sessionPanelBridge) panelHeadCtx(u *UI,
	tk *ui.Signal[*theme.Tokens], key, title string,
	ctx func() string, closeFn func()) {
	ui.Row().Style(s.NoShrink(true), s.Align(s.Center),
		s.Gap(spaceMD), s.MinHeight(44),
		s.Padding(style.Pad(spaceSM, spaceLG, spaceSM, space2XL)),
		s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontTitle),
			s.FontWeight(s.Weight(600)), s.SingleLine(true),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		if ctx != nil {
			ui.Text(ctx).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextQuaternary
				}))
		} else {
			ui.Box().Style(s.Grow(1))
		}
		rkit.IconButton(tk, lucide.X(), "关闭"+title, false, func() {
			// 关闭本层:有返回层时重开源弹窗(同 Esc 口径)。
			u.closeModalOrReturn(key, closeFn)
			br.inv()
		})
	})
	rkit.Divider(tk)
}

// sectionHead 是页签内段头:灰字小标题+右侧计数/动作。
func panelSectionHead(tk *ui.Signal[*theme.Tokens], title,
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

func panelEmptyText(tk *ui.Signal[*theme.Tokens], text string) {
	ui.Text(text).Style(s.FontSize(12), s.LineHeight(1.5),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color {
			return t.TextTertiary
		}))
}

// runStatusCardSection 是 overlay 槽状态卡段:宠物等卡在
// 轮次详情弹窗内;任务卡/回顾卡在对话区浮卡,不在此重复。
// 弹窗关时卡不出现(桌面宠物独立窗口不受影响)。
func (br *sessionPanelBridge) runStatusCardSection(u *UI,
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
			panelSectionHead(tk, "状态卡", "")
			panelEmptyText(tk,
				"宠物等插件卡随轮次详情展示；桌面宠物不受影响。")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetainedExcept(
					chatplugins.SlotChatOverlayTopRight,
					todoPanelPluginID, reviewPanelPluginID)
			})
		})
	})
}

// runPluginSection 是 chat.header_action 插件槽段:插件的
// 会话动作在轮次详情弹窗内,不挤头部;无插件占槽时整段
// 不展示。
func (br *sessionPanelBridge) runPluginSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		return br.snapTracked().Run.HeaderSlot
	}, func(string) {
		if br.snap().Run.HeaderSlot == "" || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			panelSectionHead(tk, "插件动作", "")
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				u.Plugins.DrawRetained(plugin.SlotChatHeader)
			})
		})
	})
}

// panelStepIcon 是计划步骤状态图标(SVG,不用 emoji):
// 完成对勾、进行中实心点、受阻警告、待处理空心圈。
func panelStepIcon(tk *ui.Signal[*theme.Tokens], status string) {
	switch status {
	case "completed":
		ui.Icon(lucide.Check()).Style(s.Width(14), s.Height(14),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.SuccessText
			}))
	case "in_progress":
		ui.Box().Label("进行中").Tooltip("进行中").
			Style(s.Width(8), s.Height(8), s.Radius(4),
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
		ui.Box().Label("待处理").Tooltip("待处理").
			Style(s.Width(8), s.Height(8), s.Radius(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.TextQuaternary),
						s.BorderStyle(s.Solid))
				}))
	}
}

// runDetailSection 是协作入口(轮次详情弹窗内)。
// 无编排时整段不展示;点击先关弹窗再开看板协作页。
func (br *sessionPanelBridge) runDetailSection(u *UI,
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
			panelSectionHead(tk, "协作",
				fmt.Sprintf("任务 %d", run.CollabTasks))
			ui.Row().Style(s.Gap(spaceMD), s.Justify(s.End),
				s.Width(s.Fill)).Children(func() {
				plainTextButtonRetained(tk, "协作名单 ›", func() {
					u.turnDetailUp = false
					u.clearModalReturn()
					u.openBoardCollab(run.LeaderID, collabTabRoster)
					br.inv()
				})
				plainTextButtonRetained(tk, "协作任务板 ›", func() {
					u.turnDetailUp = false
					u.clearModalReturn()
					u.openBoardCollab(run.LeaderID, collabTabBoard)
					br.inv()
				})
			})
		})
	})
}

// turnDetailView 是轮次详情弹窗正文:第一级即选中轮次
// 详情(标题+执行中徽标+步进器/四格/先回复/契约/核对/
// 验证/改动/风险/全量过程+筛选,见 bgExecBridge.
// runDetailView),其后状态卡/协作/插件动作,单滚动列。
// 子代理不在此(任务列表/任务弹窗)。
func (br *sessionPanelBridge) turnDetailView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		br.panelHeadCtx(u, tk, "bg-exec", "轮次详情", func() string {
			v := br.snapTracked()
			ctx := v.OutputBotName
			if v.OutputTurn > 0 {
				if ctx != "" {
					ctx += " · "
				}
				ctx += fmt.Sprintf("第 %d 轮", v.OutputTurn)
			}
			return ctx
		}, func() { u.turnDetailUp = false })
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
			s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
				s.Justify(s.Start),
				s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL)),
			).Children(func() {
				bg := u.bgExecBridge()
				bg.Builds++
				bg.runDetailView(u)
				br.runStatusCardSection(u, tk)
				br.runDetailSection(u, tk)
				br.runPluginSection(u, tk)
			})
		})
	})
}

// outputsView 是产出弹窗正文:计数行(本轮 N·本会话 N 个
// 文件)+本轮产出组(空态明示原因+下一步)+本会话产出组
// (类型徽标/路径/说明·大小·相对时间/打开/定位/···,
// 已不存在明示禁用)+任务工作台段,单滚动列;无产出/无
// 工作台各自明示空状态+下一步。
func (br *sessionPanelBridge) outputsView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		br.panelHeadCtx(u, tk, "session-outputs", "产出", func() string {
			v := br.snapTracked()
			ctx := v.OutputBotName
			if v.OutputTurn > 0 {
				if ctx != "" {
					ctx += " · "
				}
				ctx += fmt.Sprintf("第 %d 轮", v.OutputTurn)
			}
			return ctx
		}, func() { u.outputsUp = false })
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
	})
}

// outputEmptyBlock 是产出弹窗空状态块:粗标题+原因+下一步。
func outputEmptyBlock(tk *ui.Signal[*theme.Tokens], title, body, next string) {
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Text(title).Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		panelEmptyText(tk, body)
		if next != "" {
			panelEmptyText(tk, next)
		}
	})
}

// outputRowItem 是产出行身份:ui.For 按组+路径复用行元素,
// 仅本文件存在性/大小/修改时间或窄档变化时重建本行——
// 旧整段 DynamicOn 任一文件变化整段重建,滚动重置、已展开
// ··· 菜单被关、焦点丢失,且 key 不含大小/时间致说明行
// 不更新(UED 批5,M5)。
type outputRowItem struct {
	Key    string
	File   outputFileSnap
	Narrow bool
}

func (r outputRowItem) Equal(other outputRowItem) bool {
	return r.Key == other.Key && r.Narrow == other.Narrow &&
		r.File.Exists == other.File.Exists &&
		r.File.Size == other.File.Size &&
		r.File.ModTime.Equal(other.File.ModTime) &&
		r.File.Turn == other.File.Turn
}

func outputRowItems(prefix string, files []outputFileSnap, narrow bool) []outputRowItem {
	rows := make([]outputRowItem, 0, len(files))
	for _, f := range files {
		key := prefix + f.Path
		if f.Path == "" {
			key = prefix + f.Raw
		}
		rows = append(rows, outputRowItem{Key: key, File: f, Narrow: narrow})
	}
	return rows
}

func (br *sessionPanelBridge) outputFilesSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		// 计数行:本轮 N 粗字+本会话 N 个文件,含 0 恒显示,
		// 文本绑定原地更新不重建。
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("本轮 %d", len(br.snapTracked().TurnOutputs))
			}).Style(
				s.FontSize(13), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Text(func() string {
				return fmt.Sprintf("· 本会话 %d 个文件", len(br.snapTracked().Outputs))
			}).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		// 本会话无产出:空状态+下一步,不再画分组。
		ui.Show(func() bool {
			return len(br.snapTracked().Outputs) == 0
		}, func() {
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				bot := br.snap().OutputBotName
				if bot == "" {
					bot = "机器人"
				}
				outputEmptyBlock(tk, "本会话还没有产出文件",
					"机器人交付文件后会出现在这里，单击打开、右键可定位 / 复制路径 / 预览。",
					"下一步：让"+bot+"把结论落盘成文件，或建立任务工作台。")
				ui.Row().Style(s.Gap(spaceMD)).Children(func() {
					rkit.Button(tk, "去对话派发", rkit.BtnOutline, func() {
						u.outputsUp = false
						u.clearModalReturn()
						br.inv()
					})
					plainTextButtonRetained(tk, "查看轮次详情 ›", func() {
						u.pushModalReturn("bg-exec", "session-outputs", "产出",
							func() { u.outputsUp = true })
						u.outputsUp = false
						if sess := u.App.Current(); sess != nil {
							u.openLatestTurnDetail(sess)
						}
						br.inv()
					})
				})
			})
		})
		ui.Show(func() bool {
			return len(br.snapTracked().Outputs) > 0
		}, func() {
			ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				// 本轮产出组:有文件逐行复用,无文件明示原因+下一步。
				panelSectionHead(tk, "本轮产出", "")
				ui.Show(func() bool {
					return len(br.snapTracked().TurnOutputs) == 0
				}, func() {
					v := br.snap()
					outputEmptyBlock(tk, "本轮没有产出文件",
						v.OutputEmptyBody, v.OutputEmptyNext)
				})
				ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					ui.For(func() []outputRowItem {
						v := br.snapTracked()
						return outputRowItems("turn:", v.TurnOutputs, v.Narrow)
					}, func(r outputRowItem) string { return r.Key },
						func(r outputRowItem) {
							outputFileRowRetained(u, tk, br.hostCtx, r.File, true, r.Narrow)
						})
				})
				// 此前轮次组:本会话产出排除本轮已列文件,不
				// 重复两遍;全部文件都在本轮时整组不展示。
				ui.Show(func() bool {
					v := br.snapTracked()
					return len(priorOutputFiles(v.Outputs, v.TurnOutputs)) > 0
				}, func() {
					ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
						s.Justify(s.Start)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
							ui.Text("此前轮次").Style(s.FontSize(fontCaption),
								s.FontWeight(s.Weight(600)), s.SingleLine(true),
								s.Grow(1), s.MinWidth(0),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextSecondary
								}))
							ui.Text(func() string {
								v := br.snapTracked()
								return strconv.Itoa(len(priorOutputFiles(v.Outputs, v.TurnOutputs)))
							}).Style(s.FontSize(fontCaption), s.SingleLine(true),
								s.NoShrink(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextTertiary
								}))
						})
						ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
							ui.For(func() []outputRowItem {
								v := br.snapTracked()
								return outputRowItems("prior:",
									priorOutputFiles(v.Outputs, v.TurnOutputs), v.Narrow)
							}, func(r outputRowItem) string { return r.Key },
								func(r outputRowItem) {
									outputFileRowRetained(u, tk, br.hostCtx, r.File, true, r.Narrow)
								})
						})
					})
				})
				panelEmptyText(tk,
					"单击文件名或「打开」用系统默认应用打开；右键与 ··· 菜单同口径，键盘可达。")
			})
		})
	})
}

func (br *sessionPanelBridge) outputWorkbenchSection(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.snapTracked()
		return fmt.Sprintf("%v|%v", v.HasWorkbench, v.HasPreview)
	}, func(string) {
		v := br.snap()
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			panelSectionHead(tk, "任务工作台", "")
			if v.HasWorkbench || v.HasPreview {
				u.chatShellBridge().workbenchBodyRetained(u, tk)
				return
			}
			outputEmptyBlock(tk, "还没有任务工作台",
				"机器人建立工作台后，计划、笔记、错误与交付物会出现在这里。",
				"下一步：在对话里派发一个长任务，机器人会建立工作台记录计划与交付物。")
			ui.Row().Style(s.Gap(spaceMD)).Children(func() {
				rkit.Button(tk, "去对话派发", rkit.BtnOutline, func() {
					u.outputsUp = false
					u.clearModalReturn()
					br.inv()
				})
			})
		})
	})
}

// capsView 是能力弹窗正文:技能/工具/该机器人插件+记忆块
// 入口+panel.right 插件槽(见 caps_retained.go);无机器人
// 且无插件卡时明示空状态。
func (br *sessionPanelBridge) capsView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		br.panelHead(u, tk, "session-caps", "能力", func() { u.capsUp = false })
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
				panelEmptyText(tk,
					"当前会话没有绑定机器人，暂无技能、工具与插件清单。")
			})
		})
	})
}
