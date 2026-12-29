package ui

// 输入区真保留式(批 E 第五轮):上下文提示行、浮动层(插件槽/
// 待发送队列/指令面板)、输入卡片(待发送图片/多行输入/附件与
// 指令钮/发送提示/发送·停止·排队三态)与托管任务只读条。
//
// 草稿真相仍在宿主 App.Draft:retained 草稿信号只承接编辑器,
// 打字经 OnChange 写回宿主并失效下一帧快照;外部改草稿(发送
// 清空、切会话装载)经 Watch 同步进信号,自己写回的值不回灌,
// 免得光标与撤销历史被自己打断。IME 组合期 mygo 不把键交给
// OnTextKey,Enter 发送判定与旧 旧版逐字一致。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type composerSnapshot struct {
	SessionID   int
	TaskLocked  bool
	LeaderID    int
	Assistant   string
	Placeholder string
	Draft       string
	Hint        string
	Busy        bool
	ImgPicking  bool
	CmdPanelUp  bool
	DraftImages []imageSnap
	AttachErr   string
	// Mailbox 是信箱队列条读模型（批 2）：待消费分类计数
	// +明细（未消费可撤回、dead 可重试/改道、本轮已送达
	// 明示），不与发送按钮挂钩。
	Mailbox   app.MailboxQueueView
	QueueOpen bool
	// Route 是批3 路由 chip 快照:去向文案+理由+可改道选项。
	RouteLabel    string
	RouteReason   string
	RouteOptions  []app.RouteDecision
	RouteOpen     bool
	ContextHint   string
	ContextUsed   int
	ContextHasBot bool
	SlotRow       string
	SlotLeft      string
	SlotCenter    string
	SlotRight     string
	SlotAction    string
}

type composerBridge struct {
	*rkit.Bridge[composerSnapshot]
	hostCtx *hostui.Context
	draft   *ui.Signal[string]
	written string
}

func (u *UI) composerBridge() *composerBridge {
	if u.composerRetained == nil {
		u.composerRetained = &composerBridge{
			Bridge:  rkit.NewBridge[composerSnapshot](),
			draft:   ui.NewSignal(u.App.Draft),
			written: u.App.Draft,
		}
	}
	return u.composerRetained
}

func (br *composerBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *composerBridge) snap() *composerSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &composerSnapshot{}
}

func (u *UI) prepareComposer(c *hostui.Context, tk *theme.Tokens) {
	br := u.composerBridge()
	br.hostCtx = c
	u.prepareCommands(c, tk)
	br.Push(u.composerSnapshotOf(), tk)
}

func (u *UI) composerSnapshotOf() *composerSnapshot {
	snap := &composerSnapshot{
		Assistant:   u.assistantName(),
		Draft:       u.App.Draft,
		Busy:        u.App.Busy(),
		ImgPicking:  u.imgPicking,
		CmdPanelUp:  u.cmdPanelUp,
		DraftImages: u.imageSnapsOf(u.App.DraftImages, 64, 64),
		AttachErr:   u.attachErr,
	}
	snap.Placeholder = "给 " + snap.Assistant + " 发消息…"
	if snap.Busy {
		snap.Placeholder = "生成中…输入插话，当前轮下一步读到（上方 chip 可改道排队）"
	}
	snap.Hint = u.hintForSend()
	if pct, ok := u.composerContextPct(); ok {
		snap.Hint = "上下文 " + strconv.Itoa(pct) + "% · " + snap.Hint
	}
	if sess := u.App.Current(); sess != nil {
		snap.SessionID = sess.ID
		snap.Mailbox = u.App.MailboxQueueViewOf(sess.ID)
		snap.QueueOpen = u.queueBarOpen || snap.Mailbox.Dead > 0
		if sess.TaskID != 0 {
			snap.TaskLocked = true
			snap.LeaderID = u.sessionLeaderID(sess)
		}
	}
	if route, show := u.App.RouteFor(); show {
		snap.RouteLabel = route.Label()
		snap.RouteReason = route.Reason
		if route.Overridden {
			snap.RouteLabel += "（已改道）"
		}
		snap.RouteOpen = u.routeOptionsOpen
		if snap.RouteOpen {
			snap.RouteOptions = u.App.RouteOptions()
		}
	}
	if label, used, hasBot, ok := u.contextHintSnapOf(); ok {
		snap.ContextHint, snap.ContextUsed, snap.ContextHasBot = label, used, hasBot
	}
	if u.Plugins != nil {
		snap.SlotRow = u.Plugins.SlotViewIDs(chatplugins.SlotComposerAboveRow)
		snap.SlotLeft = u.Plugins.SlotViewIDs(chatplugins.SlotComposerAboveLeft)
		snap.SlotCenter = u.Plugins.SlotViewIDs(chatplugins.SlotComposerAboveCenter)
		snap.SlotRight = u.Plugins.SlotViewIDs(chatplugins.SlotComposerAboveRight)
		snap.SlotAction = u.Plugins.SlotViewIDs(plugin.SlotComposerAction)
	}
	return snap
}

func (br *composerBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	// 外部改草稿同步进编辑器;自己打字写回的值与 written 相等,
	// 不回灌,光标/选区/撤销历史不受影响。
	ui.Watch(func() string {
		if v := br.Snap.Get(); v != nil {
			return v.Draft
		}
		return ""
	}, func(v, _ string) {
		if v != br.written {
			br.written = v
			br.draft.Set(v)
		}
	})
	ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if v := br.Snap.Get(); v != nil && v.TaskLocked {
				return s.Padding(style.Pad(spaceXL, space2XL, space2XL, space2XL))
			}
			return s.Padding(style.Pad(design.SpaceXL, design.Space2XL))
		}),
	).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.TaskLocked
		}, func() {
			br.taskLockedRetained(u)
		}, func() {
			br.composerColumnRetained(u, tk)
		})
	})
}

// taskLockedRetained 是托管任务会话的只读条:任务会话不接受
// 直接输入,结果在任务板里看。
func (br *composerBridge) taskLockedRetained(u *UI) {
	tk := br.Tk
	ui.Row().Style(
		s.Width(conversationWidth), s.MaxWidth(s.Percent(100)),
		s.Gap(spaceLG), s.Align(s.Center),
		s.Padding(style.Pad(space10, spaceXL)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Radius(t.BorderRadius), s.Background(t.FillTertiary))
		}),
	).Children(func() {
		ui.Icon(lucide.ListChecks()).Style(
			s.Width(15), s.Height(15), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.Start)).Children(func() {
			ui.Text("托管任务会话").Style(s.FontSize(12),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text("由编排任务创建，只读；在任务板里查看结果或让 leader 处理").Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.LeaderID != 0
		}, func() {
			rkit.Button(tk, "任务板", rkit.BtnOutline, func() {
				if leaderID := br.snap().LeaderID; leaderID != 0 {
					u.openBoardCollab(leaderID, collabTabBoard)
					br.inv()
				}
			})
		})
	})
}

func (br *composerBridge) composerColumnRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	var cardSize ui.Reader[ui.Size]
	ui.Column().Style(
		s.Width(conversationWidth), s.MaxWidth(s.Percent(100)),
		s.Position(s.Relative), s.Align(s.Stretch), s.Justify(s.Start),
	).Children(func() {
		// 上下文行内提示:卡片上方占一行布局,不浮动、不弹窗。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.ContextHint != ""
		}, func() {
			br.contextHintRetained(u)
		})
		// 路由 chip(批3):生成中/后台运行时明示去向,可改道。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.RouteLabel != ""
		}, func() {
			br.routeChipRetained(u, tk)
		})
		card := br.composerCardRetained(u, tk)
		cardSize = card.Size()
		// 浮动层排在卡片之后建:绝对定位不进布局,z 序压在卡片
		// 上方;底边读卡片实测高度,队列再长也不挤压输入框。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && (v.Mailbox.Pending > 0 || v.Mailbox.Dead > 0 || len(v.Mailbox.Entries) > 0 || v.SlotRow != "" ||
				v.SlotLeft != "" || v.SlotCenter != "" || v.SlotRight != "" ||
				v.CmdPanelUp)
		}, func() {
			br.composerFloatRetained(u, tk, cardSize)
		})
	})
}

// contextHintRetained 是上下文行内提示行:摘要压缩/新开会话/
// 忽略,动作点击时按当前会话回查。
func (br *composerBridge) contextHintRetained(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return v.ContextHint + "\x00" + strconv.Itoa(v.ContextUsed) +
			"\x00" + strconv.FormatBool(v.ContextHasBot)
	}, func(string) {
		snap := br.snap()
		ui.Row().Style(
			s.Padding(style.Pad(spaceSM, spaceLG)), s.Gap(spaceMD),
			s.Align(s.Center), s.Radius(design.RadiusDialog),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.FillTertiary),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Text(snap.ContextHint).Style(
				s.FontSize(fontCaption), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			rkit.Button(tk, "摘要压缩", rkit.BtnOutline, func() {
				u.runSummaryCommand(br.hostCtx)
				br.inv()
			})
			if snap.ContextHasBot {
				rkit.Button(tk, "新开会话", rkit.BtnOutline, func() {
					if sess := u.App.Current(); sess != nil {
						if bot := u.botForSession(sess); bot != nil {
							u.newBotSession(br.hostCtx, bot)
						}
					}
					br.inv()
				})
			}
			rkit.Button(tk, "忽略", rkit.BtnOutline, func() {
				if sess := u.App.Current(); sess != nil {
					if hint := u.App.ContextHintFor(sess); hint != nil {
						if u.contextHintDismissed == nil {
							u.contextHintDismissed = map[int]int{}
						}
						u.contextHintDismissed[sess.ID] = hint.Used
					}
				}
				br.inv()
			})
		})
	})
}

// routeChipRetained 是输入区上方的路由 chip(批3):明示这条
// 消息的去向与判定理由,点「改道」内联展开全部去向(单层
// 不弹窗),选中即覆盖判定。窄窗下文案单行截断不挤叠。
func (br *composerBridge) routeChipRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		key := v.RouteLabel + "\x00" + v.RouteReason
		if v.RouteOpen {
			key += "\x00open"
			for _, opt := range v.RouteOptions {
				key += "\x00" + opt.Label()
			}
		}
		return key
	}, func(string) {
		snap := br.snap()
		ui.Column().Style(s.Gap(spaceXS), s.Justify(s.Start),
			s.Padding(style.Pad(spaceSM, spaceLG)),
			s.Radius(design.RadiusDialog),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.FillTertiary),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			})).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Icon(lucide.Route()).Style(s.Width(13), s.Height(13),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
				ui.Text("去向:"+snap.RouteLabel).Style(s.FontSize(12),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				label := "改道"
				if snap.RouteOpen {
					label = "收起"
				}
				plainTextButtonRetained(tk, label, func() {
					u.routeOptionsOpen = !u.routeOptionsOpen
					br.inv()
				})
			})
			if snap.RouteReason != "" {
				ui.Text(snap.RouteReason).Style(s.FontSize(fontCaption),
					s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			if snap.RouteOpen {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
					s.Wrap(true), s.Width(s.Fill)).Children(func() {
					for _, opt := range snap.RouteOptions {
						opt := opt
						plainTextButtonRetained(tk, opt.Label(), func() {
							u.App.SetRouteOverride(opt)
							u.routeOptionsOpen = false
							br.inv()
						})
					}
				})
			}
		})
	})
}

// composerFloatRetained 是输入框上方的浮动层:插件槽位、待发送
// 队列、指令面板。整层 absolute 叠在卡片上方(底边取卡片实测
// 高度 + 8),不进布局。
func (br *composerBridge) composerFloatRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], cardSize ui.Reader[ui.Size]) {
	ui.Box().Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.ZIndex(2),
		s.Dynamic(func() s.Attr {
			return s.Bottom(cardSize.Get().Height + 8)
		}),
	).Children(func() {
		ui.Column().Style(s.Gap(spaceMD), s.Justify(s.Start)).Children(func() {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.SlotRow != ""
			}, func() {
				ui.Row().Style(
					s.Padding(style.Pad(0, spaceSM)), s.Align(s.Center),
				).Children(func() {
					br.pluginSlotRetained(u, chatplugins.SlotComposerAboveRow,
						func(v *composerSnapshot) string { return v.SlotRow })
				})
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && (v.SlotLeft != "" || v.SlotCenter != "" || v.SlotRight != "")
			}, func() {
				ui.Row().Style(
					s.Padding(style.Pad(0, spaceSM)), s.Gap(spaceLG), s.Align(s.Center),
				).Children(func() {
					ui.Show(func() bool {
						v := br.Snap.Get()
						return v != nil && v.SlotLeft != ""
					}, func() {
						br.pluginSlotRetained(u, chatplugins.SlotComposerAboveLeft,
							func(v *composerSnapshot) string { return v.SlotLeft })
					})
					ui.Spacer()
					ui.Show(func() bool {
						v := br.Snap.Get()
						return v != nil && v.SlotCenter != ""
					}, func() {
						br.pluginSlotRetained(u, chatplugins.SlotComposerAboveCenter,
							func(v *composerSnapshot) string { return v.SlotCenter })
					})
					ui.Spacer()
					ui.Show(func() bool {
						v := br.Snap.Get()
						return v != nil && v.SlotRight != ""
					}, func() {
						br.pluginSlotRetained(u, chatplugins.SlotComposerAboveRight,
							func(v *composerSnapshot) string { return v.SlotRight })
					})
				})
			})
			// 信箱队列条紧贴输入框:待消费分类计数+明细展开。
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && (v.Mailbox.Pending > 0 || v.Mailbox.Dead > 0 ||
					len(v.Mailbox.Entries) > 0)
			}, func() {
				br.messageQueueRetained(u, tk)
			})
			// 指令面板贴在卡片上方、与「+」同侧左对齐。
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.CmdPanelUp
			}, func() {
				u.commandPanelView()
			})
		})
	})
}

// pluginSlotRetained 把一个插件槽挂进 retained 子树:成员增删
// 靠快照里的 SlotViewIDs 串重建本段。
func (br *composerBridge) pluginSlotRetained(u *UI, slot string,
	ids func(*composerSnapshot) string) {
	ui.DynamicOn(func() string {
		if v := br.Snap.Get(); v != nil {
			return ids(v)
		}
		return ""
	}, func(string) {
		if u.Plugins != nil {
			u.Plugins.DrawRetained(slot)
		}
	})
}

// messageQueueRetained 是输入框上方的信箱队列条（批 2）：
// 摘要行「待消费 N 条：用户 x · 完成 y · 失败 z · 计划 p ·
// 需拍板 d」（有排队时带「待发送 N 条」、有未送达带 dead
// 数），点「明细」页内展开（弹窗深度 0）：每条分类+正文+
// 状态文字，未消费用户消息可撤回、排队中可改道插话、
// dead 可重试/改道主会话，本轮已送达/已读明示不可撤回。
// 中性灰阶+单一靛蓝、圆角 6 零阴影、字号下限 12、按钮
// 键盘可达带焦点环、窄窗条目纵向排布不挤叠。
func (br *composerBridge) messageQueueRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		key := strconv.Itoa(v.Mailbox.Pending) + "/" + strconv.Itoa(v.Mailbox.Dead) +
			"/" + strconv.Itoa(v.Mailbox.Queued)
		if v.QueueOpen {
			key += "/open"
		}
		for _, e := range v.Mailbox.Entries {
			key += "\x00" + e.ID + "\x00" + e.State + "\x00" + e.Status + "\x00" + e.Text
		}
		return key
	}, func(string) {
		snap := br.snap()
		view := snap.Mailbox
		ui.Column().Style(
			s.Gap(spaceXS), s.Padding(style.Pad(spaceLG, spaceXL)),
			s.Radius(6), s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.Border),
					s.BorderStyle(s.Solid))
			}),
		).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Icon(lucide.ListOrdered()).Style(
					s.Width(12), s.Height(12), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				ui.Text(queueBarTitle(view)).Style(
					s.FontSize(12), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				label := "明细"
				if snap.QueueOpen {
					label = "收起"
				}
				plainTextButtonRetained(tk, label, func() {
					u.queueBarOpen = !snap.QueueOpen
					br.inv()
				})
			})
			if !snap.QueueOpen {
				return
			}
			for _, e := range view.Entries {
				e := e
				ui.Column().Style(s.Gap(2), s.Justify(s.Start), s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.Text(e.Category).Style(
							s.FontSize(12), s.SingleLine(true), s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
						ui.Text(e.Text).Style(
							s.FontSize(12), s.SingleLine(true),
							s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					})
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill),
						s.Wrap(true)).Children(func() {
						status := e.Status
						if e.DeadReason != "" && e.State == app.MailboxDead {
							status += "（" + e.DeadReason + "）"
						}
						ui.Text(status).Style(
							s.FontSize(12), s.SingleLine(true),
							s.Grow(1), s.MinWidth(0),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
						if e.CanInject {
							rkit.Button(tk, "改道插话", rkit.BtnOutline, func() {
								if err := u.App.InjectQueued(e.QueueIndex); err != nil {
									hostui.ShowToast(br.hostCtx, hostui.ToastProps{
										Title: "改道插话失败", Description: err.Error(),
										Type: hostui.ToastError,
									})
								}
								br.inv()
							})
						}
						if e.CanRetry {
							rkit.Button(tk, "重试", rkit.BtnOutline, func() {
								if err := u.App.MailboxRetryDead(snap.SessionID, e.ID); err != nil {
									hostui.ShowToast(br.hostCtx, hostui.ToastProps{
										Title: "重试未送达", Description: err.Error(),
										Type: hostui.ToastError,
									})
								}
								br.inv()
							})
							rkit.Button(tk, "改道主会话", rkit.BtnOutline, func() {
								if err := u.App.MailboxRerouteDead(snap.SessionID, e.ID, "main"); err != nil {
									hostui.ShowToast(br.hostCtx, hostui.ToastProps{
										Title: "改道未送达", Description: err.Error(),
										Type: hostui.ToastError,
									})
								}
								br.inv()
							})
						}
						if e.CanWithdraw {
							rkit.IconButton(tk, lucide.X(), "撤回排队消息", false, func() {
								if e.ID != "" {
									u.App.MailboxWithdraw(snap.SessionID, e.ID)
								} else if sess := u.App.Current(); sess != nil {
									u.App.DropQueued(sess, e.QueueIndex)
								}
								br.inv()
							})
						}
					})
				})
			}
		})
	})
}

// queueBarTitle 队列条摘要：待消费总数+分类计数，排队与
// 未送达单独明示；只有本轮已送达时显示已送达数。
func queueBarTitle(view app.MailboxQueueView) string {
	if view.Pending == 0 && view.Dead == 0 {
		return "已送达 " + strconv.Itoa(len(view.Entries)) + " 条"
	}
	title := "待消费 " + strconv.Itoa(view.Pending) + " 条"
	var parts []string
	for _, part := range []struct {
		label string
		n     int
	}{
		{"用户", view.User}, {"完成", view.Done}, {"失败", view.Failed},
		{"计划", view.Plan}, {"需拍板", view.Decision}, {"通知", view.Notice},
	} {
		if part.n > 0 {
			parts = append(parts, part.label+" "+strconv.Itoa(part.n))
		}
	}
	if len(parts) > 0 {
		title += "：" + strings.Join(parts, " · ")
	}
	if view.Queued > 0 {
		title += " · 待发送 " + strconv.Itoa(view.Queued) + " 条"
	}
	if view.Dead > 0 {
		title += " · 未送达 " + strconv.Itoa(view.Dead) + " 条"
	}
	if view.Delivered > 0 {
		title += " · 已插话 " + strconv.Itoa(view.Delivered) + " 条"
	}
	return title
}

// composerCardRetained 是输入卡片:发丝边 + 主区底,圆角 6,
// 零阴影;聚焦时边框提一档。
func (br *composerBridge) composerCardRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) ui.Element {
	card := ui.Column().Style(
		s.Radius(6), s.ZIndex(1), s.Justify(s.Start),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.Border),
				s.BorderStyle(s.Solid),
				s.FocusWithin(s.BorderColor(design.ControlBorder(t))))
		}),
	)
	card.Children(func() {
		u.composerImagesRetained(tk, br)
		ui.Row().Style(
			s.Align(s.Start), s.Gap(spaceLG),
			s.Padding(style.Pad(design.SpaceXL, design.SpaceXL, design.SpaceSM, design.SpaceXL)),
		).Children(func() {
			ui.TextAreaBase(br.draft).
				Placeholder(func() string { return br.snap().Placeholder }).
				Lines(3, 10).
				OnChange(func() {
					v := br.draft.Peek()
					if v != br.written {
						br.written = v
						u.App.Draft = v
						br.inv()
					}
				}).
				OnPaste(func(text string) bool {
					// 粘贴先经过附件判定:剪贴板里是截图就挂成
					// 待发送图片,否则按普通文字粘贴。
					took := u.pasteAttachments(br.hostCtx.Services().ReadClipboardData, text)
					if took {
						br.inv()
					}
					return took
				}).
				OnTextKey(func(k ui.TextKey) bool {
					send := k.Key == ui.KeyEnter &&
						((k.Mods == 0 && u.App.Prefs.EnterToSend) || k.Mods == ui.Cmd)
					if !send {
						return false
					}
					// 以 k.Text() 为准提交(编辑器现文本),成功
					// 清空后 SetText 立即清空编辑器。
					u.submitDraft(br.hostCtx, k.Text())
					if u.App.Draft == "" {
						br.written = ""
						k.SetText("")
					} else {
						br.written = u.App.Draft
					}
					br.inv()
					return true
				}).
				Label(func() string { return "给 " + br.snap().Assistant + " 发消息" }).
				Style(
					s.Padding(style.Pad(0)), s.FontSize(14), s.LineHeight(1.55),
					s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }),
				)
		})
		ui.Row().Style(
			s.Padding(style.Pad(design.SpaceSM, design.SpaceXL, design.SpaceXL, design.SpaceXL)),
			s.Gap(spaceSM), s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
				br.attachButtonRetained(u, tk)
				u.commandButtonView()
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.Busy
				}, func() {
					plainTextButtonRetained(tk, "插入上下文", func() {
						u.contextDraft = ""
						u.contextErr = ""
						u.contextUp = true
						br.inv()
					})
				})
				br.pluginSlotRetained(u, plugin.SlotComposerAction,
					func(v *composerSnapshot) string { return v.SlotAction })
			})
			ui.Row().Style(s.Gap(space10), s.Align(s.Center)).Children(func() {
				// 上下文唯一展示处:框内右下与发送提示同一行小字。
				ui.Text(func() string { return br.snap().Hint }).Style(
					s.FontSize(12), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
				br.sendAreaRetained(u, tk)
			})
		})
	})
	return card
}

// attachButtonRetained 打开图片选择器;可见文案「附件」与旁边
// 的「+」指令钮成对,可达性标签明示实际动作「添加图片」。
func (br *composerBridge) attachButtonRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() bool {
		v := br.Snap.Get()
		return v != nil && v.ImgPicking
	}, func(picking bool) {
		label, text := "添加图片", "附件"
		if picking {
			label, text = "选择中…", "选择中…"
		}
		rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
			if !u.imgPicking {
				u.pickAndAttach()
				br.inv()
			}
		}).Style(
			s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(6),
			s.NoShrink(true), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(design.HoverSurface(t))))
			}),
		).Children(func() {
			ui.Text(text).Style(s.FontSize(13), s.SingleLine(true))
		})
	})
}

// sendAreaRetained 是右下主操作区:发送键始终在(空闲「发送」,
// 生成中「插话」steer 按 chip 去向注入当前轮/子代理,改道才
// 排队;空草稿禁用但不消失、不变停止/排队键),生成中另有
// 独立停止入口在发送键左侧。
// 段键只含忙碌与「有没有草稿」,打字不重建本段以外任何东西。
func (br *composerBridge) sendAreaRetained(u *UI, tk *ui.Signal[*theme.Tokens]) {
	ui.DynamicOn(func() string {
		busy := false
		hasImages := false
		if v := br.Snap.Get(); v != nil {
			busy = v.Busy
			hasImages = len(v.DraftImages) > 0
		}
		hasDraft := strings.TrimSpace(br.draft.Get()) != "" || hasImages
		return strconv.FormatBool(busy) + "\x00" + strconv.FormatBool(hasDraft)
	}, func(string) {
		snap := br.snap()
		hasDraft := strings.TrimSpace(br.draft.Peek()) != "" ||
			len(snap.DraftImages) > 0
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			if snap.Busy {
				br.stopButtonRetained(u, tk, true)
				br.sendButtonRetained(u, tk, !hasDraft, "插话")
				return
			}
			br.sendButtonRetained(u, tk, !hasDraft, "发送")
		})
	})
}

func (br *composerBridge) submitFromDraft(u *UI) {
	u.submitDraft(br.hostCtx, br.draft.Peek())
	if u.App.Draft == "" {
		br.written = ""
		br.draft.Set("")
	} else {
		br.written = u.App.Draft
	}
	br.inv()
}

func (br *composerBridge) sendButtonRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], empty bool, label string) {
	el := rkit.FocusRing(ui.ButtonBase()).Label(label).Disabled(empty)
	if !empty {
		el.OnClick(func() { br.submitFromDraft(u) })
	}
	cursor := s.Cursor(s.CursorPointer)
	if empty {
		cursor = s.Cursor(s.CursorNotAllowed)
	}
	el.Style(
		s.Width(30), s.Height(30), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		cursor,
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if empty {
				// 禁用态用中性的暖灰轨道 + 可读的深一档图标,
				// 仍明确不可用,但不再近乎看不见发送箭头。
				return s.Of(s.Background(design.DisabledActionSurface(t)),
					s.TextColor(t.TextTertiary))
			}
			return s.Of(s.Background(t.BgSolid), s.TextColor(t.BgContainer),
				s.Hover(s.Background(t.BgSolidHover)))
		}),
	).Children(func() {
		ui.Icon(sendGlyph).Style(s.Width(14), s.Height(14), s.NoShrink(true))
	})
}

// stopButtonRetained 停止当前回合。quiet=true 时画成中性描边
// 圆钮,给旁边的「插话」让出视觉主次;停止键始终独立存在,
// 不与插话合并。
func (br *composerBridge) stopButtonRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], quiet bool) {
	rkit.FocusRing(ui.ButtonBase()).Label("停止生成").OnClick(func() {
		if u.App.StopTurn() {
			hostui.ShowToast(br.hostCtx, hostui.ToastProps{
				Title: "已停止生成", Type: hostui.ToastInfo,
			})
		}
		br.inv()
	}).Style(
		s.Width(30), s.Height(30), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if quiet {
				return s.Of(s.Background(t.BgContainer),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(design.ControlBorder(t)),
					s.BorderStyle(s.Solid),
					s.TextColor(t.TextSecondary),
					s.Hover(s.Background(design.HoverSurface(t)),
						s.TextColor(t.Text)),
					s.Pressed(s.Background(design.SelectedSurface(t)),
						s.TextColor(t.Text)))
			}
			return s.Of(s.Background(t.BgSolid), s.TextColor(t.BgContainer),
				s.Hover(s.Background(t.BgSolidHover)))
		}),
	).Children(func() {
		ui.Icon(lucide.Square()).Style(s.Width(12), s.Height(12), s.NoShrink(true))
	})
}
