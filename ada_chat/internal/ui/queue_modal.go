package ui

// 信箱队列弹窗：队列入口在左侧栏「任务」上方（窄轨图标+
// 计数徽标），点击弹窗展示明细，对话区输入框上方不再放
// 队列条。弹窗内可撤回未消费用户消息、dead 重试/改道、
// 排队改道插话；计划/完成/失败条目点「查看任务」切换到
// 任务弹窗（先关本弹窗，互斥深度≤1 不叠层）。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// queueScopeNote 是队列口径说明:只认当前会话,与跨机器人
// 的任务列表不同——入口 tooltip 与弹窗顶部同文案明示,
// 切走会话后条目不是没了,是要回原会话看。
const queueScopeNote = "只显示当前会话的队列；其他会话的待消费条目切到对应会话查看（任务列表跨机器人）。"

type queueModalSnapshot struct {
	SessionID int
	View      app.MailboxQueueView
	// ConfirmID 是撤回内联确认武装的条目 id(空=未武装)。
	ConfirmID string
}

type queueModalBridge struct {
	*rkit.Bridge[queueModalSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) queueModalBridge() *queueModalBridge {
	if u.queueModalRetained == nil {
		u.queueModalRetained = &queueModalBridge{
			Bridge: rkit.NewBridge[queueModalSnapshot](),
		}
	}
	return u.queueModalRetained
}

func (br *queueModalBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// openQueueModal 打开队列明细弹窗（与任务/收件箱/会话三
// 弹窗互斥，先关它们免得在协调器里排队不可见）。
func (u *UI) openQueueModal() {
	u.noteReturnSessionSource()
	u.noteModalOpened("mailbox-queue")
	u.taskModalUp, u.inboxUp = false, false
	u.turnDetailUp, u.outputsUp, u.capsUp = false, false, false
	u.queueModalUp = true
	u.userMenu = false
}

// OpenQueueModal 是托盘等宿主入口的导出包装:打开队列弹窗。
func (u *UI) OpenQueueModal() {
	if u == nil || u.App == nil {
		return
	}
	u.openQueueModal()
}

// queueModalDialog 是弹窗帧入口：快照推送+协调器单开。
func (u *UI) queueModalDialog(c *hostui.Context) {
	br := u.queueModalBridge()
	br.hostCtx = c
	title := "队列"
	if u.queueModalUp {
		snap := &queueModalSnapshot{}
		if sess := u.App.Current(); sess != nil {
			snap.SessionID = sess.ID
			snap.View = u.App.MailboxQueueViewOf(sess.ID)
			for _, e := range snap.View.Entries {
				if u.confirmArmed(withdrawConfirmKey(e.ID)) {
					snap.ConfirmID = e.ID
				}
			}
		}
		br.Push(snap, theme.TokensOf(c.Beta()))
		title = queueBarTitle(snap.View)
	}
	u.modalPush(c, "mailbox-queue", &u.queueModalUp, modalSpec{
		Title: title, Width: 560, Tall: true, NoFooter: true,
	}, func() {
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.queueModalUp = false
		c.Invalidate()
	})
}

// queueRowItem 是队列行身份:ui.For 只认条目 id 复用行元素。
// 旧整表 DynamicOn key 含每条状态+全文,任一条状态变化就
// 整表重建——滚动重置、正在按的按钮被替换吞点击、焦点
// 丢失(UED 批5,M4)。行内容走快照反应式绑定原地更新,
// 动作区只按本行可操作标志小范围重建。
type queueRowItem struct{ ID string }

func (r queueRowItem) Equal(other queueRowItem) bool { return r.ID == other.ID }

func (br *queueModalBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
		s.Grow(1), s.MinHeight(0), s.Height(s.Fill),
		s.Justify(s.Start)).Children(func() {
		// 返回会话:关弹窗回进入前的会话(与整页同一
		// 组件/目标口径);Esc 只关弹窗,留在当前页。
		ui.Row().Style(s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			returnSessionButton(tk, func() {
				u.queueModalUp = false
				u.backToReturnSession()
				br.inv()
			})
		})
		ui.Text(queueScopeNote).Style(
			s.FontSize(12), s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || len(v.View.Entries) == 0
		}, func() {
			ui.Text("队列已清空，没有待消费条目。发送的消息与子代理完成通知会先进入这里。").Style(
				s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(spaceMD), s.Justify(s.Start),
				s.Width(s.Fill)).Children(func() {
				pagedFor(tk, 100, func() []queueRowItem {
					v := br.Snap.Get()
					if v == nil {
						return nil
					}
					rows := make([]queueRowItem, 0, len(v.View.Entries))
					for _, e := range v.View.Entries {
						rows = append(rows, queueRowItem{ID: e.ID})
					}
					return rows
				}, func(r queueRowItem) string { return r.ID },
					func(r queueRowItem) { br.entryRow(u, r.ID) })
			})
		})
	})
}

// entryOf 按 id 回查最新条目(行复用后捕获值会过期)。
func (br *queueModalBridge) entryOf(id string) (app.MailboxQueueEntry, int, bool) {
	if v := br.Snap.Get(); v != nil {
		for _, e := range v.View.Entries {
			if e.ID == id {
				return e, v.SessionID, true
			}
		}
	}
	return app.MailboxQueueEntry{}, 0, false
}

func (br *queueModalBridge) entryRow(u *UI, id string) {
	tk := br.Tk
	ui.Column().Style(s.Gap(2), s.Justify(s.Start), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				e, _, _ := br.entryOf(id)
				return e.Category
			}).Style(
				s.FontSize(12), s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
			textEl := ui.Text(func() string {
				e, _, _ := br.entryOf(id)
				return e.Text
			}).Style(
				s.FontSize(12), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			// 条目正文单行截断:全文进 tooltip,撤回/改道/
			// 重试前能看全(信封正文不变,构建时取一次)。
			if e, _, ok := br.entryOf(id); ok && e.Text != "" {
				textEl.Tooltip(e.Text)
			}
		})
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill),
			s.Wrap(true)).Children(func() {
			statusEl := ui.Text(func() string {
				e, _, _ := br.entryOf(id)
				status := e.Status
				if e.DeadReason != "" && e.State == app.MailboxDead {
					status += "（" + e.DeadReason + "）"
				}
				return status
			}).Style(
				s.FontSize(12), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			if e, _, ok := br.entryOf(id); ok && e.Status != "" {
				statusEl.Tooltip(e.Status)
			}
			// 动作区只随本行标志/确认态重建,不连带整表。
			ui.DynamicOn(func() string {
				e, _, ok := br.entryOf(id)
				if !ok {
					return ""
				}
				confirm := false
				if v := br.Snap.Get(); v != nil {
					confirm = v.ConfirmID == id
				}
				return strconv.FormatBool(e.TaskToolID != "") +
					strconv.FormatBool(e.CanInject) +
					strconv.FormatBool(e.CanRetry) +
					strconv.FormatBool(e.CanWithdraw) +
					strconv.FormatBool(confirm)
			}, func(string) {
				e, sessionID, ok := br.entryOf(id)
				if !ok {
					return
				}
				confirm := false
				if v := br.Snap.Peek(); v != nil {
					confirm = v.ConfirmID == id
				}
				br.entryActions(u, sessionID, e, confirm)
			})
		})
	})
}

func (br *queueModalBridge) entryActions(u *UI, sessionID int, e app.MailboxQueueEntry, confirm bool) {
	tk := br.Tk
	{
		if e.TaskToolID != "" {
			rkit.Button(tk, "查看任务", rkit.BtnOutline, func() {
				// 切换不叠层：先关队列弹窗再开任务弹窗;
				// 登记返回层,关任务弹窗回队列逐条看。
				u.pushModalReturn("task-detail", "mailbox-queue", "队列",
					func() { u.queueModalUp = true })
				u.queueModalUp = false
				u.openTaskModal(e.TaskSessionID, e.TaskTurnID, e.TaskToolID)
				// 带子会话 id 与条目留存文本:坐标卡片已不在
				// 记录时按子会话回查真卡,仍找不到明示留存
				// 内容,不出「子任务」空壳弹窗。
				u.taskModalChildID = e.ChildSessionID
				u.taskModalFallbackTitle = e.Text
				u.taskModalFallbackText = e.Text
				br.inv()
			})
		}
		if e.CanInject {
			rkit.Button(tk, "改道插话", rkit.BtnOutline, func() {
				if err := u.App.InjectQueued(e.ID); err != nil {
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
				if err := u.App.MailboxRetryDead(sessionID, e.ID); err != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "重试未送达", Description: err.Error(),
						Type: hostui.ToastError,
					})
				}
				br.inv()
			})
			rkit.Button(tk, "改道主会话", rkit.BtnOutline, func() {
				if err := u.App.MailboxRerouteDead(sessionID, e.ID, "main"); err != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "改道未送达", Description: err.Error(),
						Type: hostui.ToastError,
					})
				}
				br.inv()
			})
		}
		if e.CanWithdraw && confirm {
			// 内联确认:撤回不可逆,确认后原文回填草稿。
			rkit.Button(tk, "确认撤回", rkit.BtnDanger, func() {
				u.clearInlineConfirm()
				if text, ok := u.App.MailboxWithdrawText(sessionID, e.ID); ok && text != "" {
					// 原文回填主输入草稿:已有草稿时
					// 追加不覆盖,两份都不丢。
					if u.App.Draft == "" {
						u.App.Draft = text
					} else {
						u.App.Draft += "\n" + text
					}
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "已撤回，原文已回填输入框", Type: hostui.ToastInfo,
					})
				}
				br.inv()
			})
			rkit.Button(tk, "取消", rkit.BtnGhost, func() {
				u.clearInlineConfirm()
				br.inv()
			})
		} else if e.CanWithdraw {
			rkit.IconButton(tk, lucide.X(), "撤回排队消息（需确认，原文回填输入框）", false, func() {
				u.armInlineConfirm(withdrawConfirmKey(e.ID))
				br.inv()
			})
		}
	}
}

// queueBarTitle 队列摘要：待消费总数+分类计数，排队与
// 未送达单独明示；只有本轮已送达时显示已送达数。侧栏
// 入口徽标与队列弹窗标题共用。
func queueBarTitle(view app.MailboxQueueView) string {
	if len(view.Entries) == 0 {
		return "队列"
	}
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
