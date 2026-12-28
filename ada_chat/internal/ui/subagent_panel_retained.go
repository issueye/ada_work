package ui

// 子代理面板(批2):头部「子代理 N」/对话状态行打开。
// 宽窗右侧停靠列(入流,头部动作不被盖),窄窗底部 sheet;
// 列表每行消费统一投影 SubagentView:状态点+描述+状态指标+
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

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// subPanelNarrowBelow 是面板切底部 sheet 的窗口宽度断点,
// 与侧栏窄轨/头部副标题同一口径(900)。
const subPanelNarrowBelow = 900

type subPanelRow struct {
	View     SubagentView
	SendOpen bool
}

type subPanelSnapshot struct {
	Open      bool
	Narrow    bool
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

// subagentPanel 是面板宿主帧入口:折算当前会话投影推送,
// Esc 关闭(抽屉开着时 Esc 先关抽屉),有活跃子代理时
// 保帧刷新用时/活动。
func (u *UI) subagentPanel(c *hostui.Context) {
	br := u.subPanelBridge()
	br.hostCtx = c
	if u.subPanelOpen && !u.subagentUp && c.Shortcut(0, ui.KeyEscape) {
		u.subPanelOpen = false
		c.Invalidate()
	}
	width, _ := c.Size()
	snap := &subPanelSnapshot{
		Open:   u.subPanelOpen,
		Narrow: width > 0 && width < subPanelNarrowBelow,
	}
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
			if u.subPanelOpen && v.Active() {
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

// subagentHeaderLabel 是头部入口文案与口径说明:有活跃时
// 「子代理 活跃/总数」,全结束只报总数;无子代理不展示入口。
func subagentHeaderLabel(active, queued, total int) (label, tip string, show bool) {
	if total == 0 {
		return "", "", false
	}
	if active > 0 {
		tip = fmt.Sprintf("子代理：活跃 %d（运行中/排队）/ 共 %d，点击打开面板", active, total)
		if queued > 0 {
			tip = fmt.Sprintf("子代理：活跃 %d（其中排队 %d）/ 共 %d，点击打开面板", active, queued, total)
		}
		return fmt.Sprintf("子代理 %d/%d", active, total), tip, true
	}
	return fmt.Sprintf("子代理 %d", total),
		fmt.Sprintf("子代理：共 %d 个（已结束），点击打开面板", total), true
}

func (br *subPanelBridge) panelView(u *UI) {
	tk := br.Tk
	shown := ui.AnimateTo(func() float32 {
		if v := br.Snap.Get(); v != nil && v.Open {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 220_000_000, Ease: ui.EaseOut})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return (v != nil && v.Open) || shown.Get() > 0.01
	}, func() {
		// 宽窗停靠列由对话骨架挂载(dockView),覆盖层只画
		// 窄窗底部 sheet。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Narrow
		}, func() {
			br.sheetShell(u, tk, shown)
		})
	})
}

// dockView 是宽窗右侧停靠列(对话骨架 Row 第三列,批2):
// 入流不覆盖头部动作与状态行,对话列相应收窄。窄窗走
// sheetShell 覆盖形态(panelView)。
func (br *subPanelBridge) dockView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(340), s.NoShrink(true),
		s.Height(s.Fill), s.MinHeight(0),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainerSecondary),
				s.TextColor(t.Text),
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		br.panelBody(u, tk, false)
	})
}

// sheetShell 是窄窗底部 sheet:全宽、50% 高、顶部圆角与
// 把手,对话与输入区不被横向挤叠。
func (br *subPanelBridge) sheetShell(u *UI, tk *ui.Signal[*theme.Tokens], shown *ui.Animated) {
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Position(s.Relative)).Children(func() {
		ui.Box().Style(s.Position(s.Absolute),
			s.Left(0), s.Right(0), s.Bottom(0),
			s.Height(s.Percent(50)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgContainerSecondary),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1, 0, 0, 0)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Radius(12),
					s.TranslatePercent(0, 100*(1-shown.Get())))
			})).OnClick(func() {}).Children(func() {
			br.panelBody(u, tk, true)
		})
	})
}

func (br *subPanelBridge) panelBody(u *UI, tk *ui.Signal[*theme.Tokens], sheet bool) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Start)).Children(func() {
		if sheet {
			ui.Row().Style(s.Justify(s.Center), s.NoShrink(true),
				s.Padding(style.Pad(spaceMD, 0, 0, 0))).Children(func() {
				ui.Box().Style(s.Width(36), s.Height(4), s.Radius(2),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color {
						return t.Border
					}))
			})
		}
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center),
			s.Gap(spaceMD),
			s.Padding(style.Pad(spaceLG, space2XL, spaceSM, space2XL)),
			s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
				s.Justify(s.Start)).Children(func() {
				ui.Text("子代理").Style(s.FontSize(14),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("主对话只留结论，过程都在这里").Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.CountLine
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			rkit.IconButton(tk, lucide.X(), "关闭子代理面板", false, func() {
				u.subPanelOpen = false
				u.subPanelSendKey = ""
				br.inv()
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || len(v.Rows) == 0
		}, func() {
			ui.Row().Style(s.Grow(1), s.Padding(space2XL),
				s.Align(s.Center)).Children(func() {
				ui.Text("本会话还没有子代理。机器人派发子任务后会出现在这里。").
					Style(s.FontSize(12), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.Rows) > 0
		}, func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(spaceMD),
					s.Padding(style.Pad(spaceSM, space2XL, space2XL, space2XL)),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					ui.For(func() []subPanelRow {
						if v := br.Snap.Get(); v != nil {
							return v.Rows
						}
						return nil
					}, func(row subPanelRow) string { return row.View.Key },
						func(row subPanelRow) {
							br.panelRowView(u, tk, row)
						})
				})
			})
		})
	})
}

// panelRowView 是一张子代理卡:状态点+描述、状态指标、
// 活动/结论首句、动作区(发消息/详情或明示说明)。
func (br *subPanelBridge) panelRowView(u *UI, tk *ui.Signal[*theme.Tokens], row subPanelRow) {
	v := row.View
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
					return s.Background(subagentDotColor(tk.Get(), v))
				}))
			ui.Text(v.Title()).Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if v.Agent != "" && v.Description != "" {
				ui.Text(v.Agent).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
		})
		ui.Text(v.StatusLine()).Style(s.FontSize(fontCaption),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		if detail := v.DetailLine(); detail != "" {
			ui.Text(detail).Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		}
		br.panelRowActions(u, tk, row)
		if row.SendOpen {
			br.panelSendRow(u, tk, v)
		}
	})
}

// panelRowActions 是动作区:详情恒在;发消息按状态分流——
// 运行中/排队走 steer(批3,可单独停止),已结束走续聊,
// 不能发时明示原因(父轮互斥/无子会话),不假按钮。
func (br *subPanelBridge) panelRowActions(u *UI, tk *ui.Signal[*theme.Tokens], row subPanelRow) {
	v := row.View
	if v.SteerNote != "" {
		ui.Text(v.SteerNote).Style(s.FontSize(fontCaption),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	}
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
		s.Justify(s.End), s.Width(s.Fill)).Children(func() {
		switch {
		case v.Active():
			label := "发消息"
			if row.SendOpen {
				label = "收起"
			}
			plainTextButtonRetained(tk, label, func() {
				if u.subPanelSendKey == v.Key {
					u.subPanelSendKey = ""
				} else {
					u.subPanelSendKey = v.Key
					u.subPanelDraft = ""
				}
				br.inv()
			})
			plainTextButtonRetained(tk, "停止", func() {
				if _, err := u.App.StopSubagent(v.SessionID, v.TurnID, v.CallID); err != nil {
					if br.hostCtx != nil {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "停止子代理失败", Description: err.Error(),
							Type: hostui.ToastError,
						})
					}
				}
				br.inv()
			})
		case !v.CanSend:
			ui.Text("无子会话 id，不能续聊").Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		case v.ParentRunning:
			ui.Text("主轮结束后续聊").Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		default:
			label := "发消息"
			if row.SendOpen {
				label = "收起"
			}
			plainTextButtonRetained(tk, label, func() {
				if u.subPanelSendKey == v.Key {
					u.subPanelSendKey = ""
				} else {
					u.subPanelSendKey = v.Key
					u.subPanelDraft = ""
				}
				br.inv()
			})
		}
		plainTextButtonRetained(tk, "详情 ›", func() {
			u.openSubagentByView(v)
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
