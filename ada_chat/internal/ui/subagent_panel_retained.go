package ui

// 子代理列表:只在检查器子代理页签内,旧停靠
// 列/底部 sheet 壳已整删。列表每行消费统一投影
// SubagentView:状态点+描述+状态指标+
// 当前活动/结论首句+发消息/详情。发消息分流:已结束走
// 续聊通道(行内展开输入,单层不弹窗),运行中/排队明示
// 批3 steer 不做假按钮,父轮运行中明示互斥等待。详情开
// 抽屉(面板留在抽屉下,关抽屉回面板)。批3 接口:运行中
// 行的发消息落点即本行 actions 区,steer 注册表接上后把
// 明示文本换成输入展开即可,投影坐标已带齐。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type subPanelRow struct {
	View     SubagentView
	SendOpen bool
}

type subPanelSnapshot struct {
	CountLine string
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
	snap := &subPanelSnapshot{}
	if sess := u.App.Current(); sess != nil {
		views := subagentViewsOf(sess, time.Now())
		active, queued, total := subagentCounts(views)
		snap.CountLine = subPanelCountLine(active, queued, total)
		for _, v := range views {
			v.SteerNote = u.App.SubagentSteerNote(sess.ID, v.CallID)
			snap.Rows = append(snap.Rows, subPanelRow{
				View:     v,
				SendOpen: u.subPanelSendKey == v.Key && v.Key != "",
			})
			if u.inspectorExpanded() && u.inspectorTab == inspectorTabSub &&
				v.Active() {
				c.MarkSpinnerActive()
			}
		}
	}
	br.Push(snap, theme.TokensOf(c.Beta()))
}

// subPanelCountLine 是计数口径明示:活跃(排队+运行)/总数,
// 有排队时单列。
func subPanelCountLine(active, queued, total int) string {
	if total == 0 {
		return "本会话还没有子代理"
	}
	line := fmt.Sprintf("活跃 %d · 共 %d", active, total)
	if queued > 0 {
		line = fmt.Sprintf("活跃 %d（排队 %d）· 共 %d", active, queued, total)
	}
	return line
}

// panelRows 是子代理列表本体(空状态明示或卡片列,不带滚动
// 与页头):检查器子代理页签直接挂载。For 只认行
// Key:步数/工具/用时变化只更新绑定文本,不整行替换——
// 整行替换发生在按下与抬起之间会吞发消息/停止/详情点击。
func (br *subPanelBridge) panelRows(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v == nil || len(v.Rows) == 0
	}, func() {
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text("本会话还没有子代理。机器人派发子任务后会出现在这里。").
				Style(s.FontSize(12), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			// 空状态给下一步动作(UI v2 批2):回对话派发,
			// 或看运行页签当前轮次。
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
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.Rows) > 0
	}, func() {
		ui.For(func() []string {
			v := br.Snap.Get()
			if v == nil {
				return nil
			}
			keys := make([]string, 0, len(v.Rows))
			for _, row := range v.Rows {
				keys = append(keys, row.View.Key)
			}
			return keys
		}, func(key string) string { return key },
			func(key string) {
				br.panelRowView(u, tk, key)
			})
	})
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

// panelRowView 是一张子代理卡:状态点+描述、状态指标、
// 活动/结论首句、动作区(发消息/详情或明示说明)。全部
// 文本走绑定,按钮只建一次。
func (br *subPanelBridge) panelRowView(u *UI,
	tk *ui.Signal[*theme.Tokens], key string) {
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, space2XL)), s.Radius(radiusCard),
		s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					row, _ := br.rowOf(key)
					return s.Background(
						subagentDotColor(tk.Get(), row.View))
				}))
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return row.View.Title()
			}).Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Show(func() bool {
				row, ok := br.rowOf(key)
				return ok && row.View.Agent != "" &&
					row.View.Description != ""
			}, func() {
				ui.Text(func() string {
					row, _ := br.rowOf(key)
					return row.View.Agent
				}).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		ui.Text(func() string {
			row, _ := br.rowOf(key)
			return row.View.StatusLine()
		}).Style(s.FontSize(fontCaption),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.View.DetailLine() != ""
		}, func() {
			ui.Text(func() string {
				row, _ := br.rowOf(key)
				return row.View.DetailLine()
			}).Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		br.panelRowActions(u, tk, key)
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.SendOpen
		}, func() {
			if row, ok := br.rowOf(key); ok {
				br.panelSendRow(u, tk, row.View)
			}
		})
	})
}

// panelRowActions 是动作区:详情恒在;发消息按状态分流——
// 运行中/排队走 steer(批3,可单独停止),已结束走续聊,
// 不能发时明示原因(父轮互斥/无子会话),不假按钮。分支
// 用 Show 切换,按钮元素不随指标变化重建。
func (br *subPanelBridge) panelRowActions(u *UI,
	tk *ui.Signal[*theme.Tokens], key string) {
	ui.Show(func() bool {
		row, ok := br.rowOf(key)
		return ok && row.View.SteerNote != ""
	}, func() {
		ui.Text(func() string {
			row, _ := br.rowOf(key)
			return row.View.SteerNote
		}).Style(s.FontSize(fontCaption),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
	sendButton := func() {
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.SendOpen
		}, func() {
			plainTextButtonRetained(tk, "发消息", func() {
				u.subPanelSendKey = key
				u.subPanelDraft = ""
				br.inv()
			})
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.SendOpen
		}, func() {
			plainTextButtonRetained(tk, "收起", func() {
				u.subPanelSendKey = ""
				br.inv()
			})
		})
	}
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Justify(s.End), s.Width(s.Fill)).Children(func() {
		// 运行中/排队:发消息(steer)+停止。
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && row.View.Active()
		}, func() {
			sendButton()
			plainTextButtonRetained(tk, "停止", func() {
				row, ok := br.rowOf(key)
				if !ok {
					return
				}
				v := row.View
				if _, err := u.App.StopSubagent(v.SessionID,
					v.TurnID, v.CallID); err != nil {
					if br.hostCtx != nil {
						hostui.ShowToast(br.hostCtx,
							hostui.ToastProps{
								Title:       "停止子代理失败",
								Description: err.Error(),
								Type:        hostui.ToastError,
							})
					}
				}
				br.inv()
			})
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && !row.View.CanSend
		}, func() {
			ui.Text("无子会话 id，不能续聊").Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && row.View.CanSend &&
				row.View.ParentRunning
		}, func() {
			ui.Text("主轮结束后续聊").Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		ui.Show(func() bool {
			row, ok := br.rowOf(key)
			return ok && !row.View.Active() && row.View.CanSend &&
				!row.View.ParentRunning
		}, func() {
			sendButton()
		})
		plainTextButtonRetained(tk, "详情 ›", func() {
			if row, ok := br.rowOf(key); ok {
				u.openSubagentByView(row.View)
			}
			br.inv()
		})
	})
}

// panelSendRow 是行内发消息输入:运行中/排队走 steer
// (批3,送达状态 toast+行内明示),已结束走续聊通道;
// 成功收起,失败 toast 明示且保留草稿。
func (br *subPanelBridge) panelSendRow(u *UI, tk *ui.Signal[*theme.Tokens], v SubagentView) {
	field := newDraftField(u.subPanelDraft, func() string {
		_ = br.Snap.Get()
		return u.subPanelDraft
	})
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			field.input(tk, "给子代理发消息",
				"继续发消息给「"+v.Title()+"」…",
				func(val string) { u.subPanelDraft = val }, br.inv)
		})
		rkit.Button(tk, "发送", rkit.BtnPrimary, func() {
			text := strings.TrimSpace(u.subPanelDraft)
			if text == "" {
				return
			}
			if v.Active() {
				delivery, err := u.App.SteerSubagent(v.SessionID, v.TurnID,
					v.CallID, text)
				if err != nil {
					if br.hostCtx != nil {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "发送失败,未送达", Description: err.Error(),
							Type: hostui.ToastError,
						})
					}
					br.inv()
					return
				}
				title := "已送达「" + v.Title() + "」,下一步读到"
				if delivery == "queued" {
					title = "已排入「" + v.Title() + "」,启动后送达"
				}
				u.subPanelDraft = ""
				u.subPanelSendKey = ""
				if br.hostCtx != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: title, Type: hostui.ToastSuccess,
					})
				}
				br.inv()
				return
			}
			if err := u.App.ContinueSubagent(v.SessionID, v.TurnID,
				v.CallID, text); err != nil {
				if br.hostCtx != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "续聊发送失败", Description: err.Error(),
						Type: hostui.ToastError,
					})
				}
				return
			}
			u.subPanelDraft = ""
			u.subPanelSendKey = ""
			if br.hostCtx != nil {
				hostui.ShowToast(br.hostCtx, hostui.ToastProps{
					Title: "已发送给「" + v.Title() + "」子代理",
					Type:  hostui.ToastSuccess,
				})
			}
			br.inv()
		})
	})
}
