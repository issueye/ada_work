package ui

// 后台任务收件箱（批 C）：侧栏底部入口（未读计数）+ 单层弹窗。
// 弹窗里看里程碑条目、定位到任务/子会话/来源会话，并就地调
// 主动通知的频率/静默限制（可关闭、合并窗口、静默时段）。
// 去 AI 味口径：中性灰阶、发丝线、圆角 ≤6、零阴影、SVG 图标；
// 定位跳转先关本弹窗再开抽屉/整页，弹窗深度始终 ≤1。

import (
	"fmt"
	"strconv"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// inboxBadge 是收件箱未读数徽标:靛蓝胶囊+白字(单一强调色只绑
// 未读这类小信号),宽侧栏与窄窗图标轨共用。
func inboxBadge(c *mui.Context, tk *theme.Tokens, unread int) {
	mui.Row(c).MinWidth(18).Height(18).PaddingX(5).Radius(9).Shrink(0).
		AlignItems(mui.Center).Justify(mui.Center).Background(tk.Primary).Children(func() {
		mui.Text(c, strconv.Itoa(unread)).FontSize(11).FontWeight(600).
			TextColor(mui.Hex("#FFFFFF")).SingleLine()
	})
}

// inboxSidebarButton 是侧栏底部的收件箱入口：图标+文字+未读徽标。
// 无新结果时只显示入口，不弹任何通知。
func (u *UI) inboxSidebarButton(c *mui.Context, tk *theme.Tokens) {
	unread := u.App.InboxUnread()
	b := mui.ButtonBase(c).Label("任务收件箱").Row().Gap(spaceLG).AlignItems(mui.Center).
		Grow(1).Basis(0).MinWidth(0).MinHeight(28).Padding(spaceSM, spaceSM, spaceSM, spaceMD).
		Radius(6).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if u.inboxUp {
		b.Background(design.SelectedSurface(tk))
	} else if b.Hovered() {
		b.Background(design.HoverSurface(tk))
	}
	b.Children(func() {
		mui.Icon(c, lucide.Inbox()).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
		mui.Text(c, "任务收件箱").FontSize(13).TextColor(tk.Text).SingleLine().
			Grow(1).Basis(0).MinWidth(0)
		if unread > 0 {
			inboxBadge(c, tk, unread)
		}
	})
	if b.Clicked() {
		u.inboxUp = true
		u.App.MarkInboxRead()
		c.Invalidate()
	}
}

func (u *UI) inboxDialog(c *mui.Context) {
	if !u.inboxUp {
		return
	}
	tk := theme.TokensOf(c)
	// 大弹窗口径:高度固定窗体 80%,说明/控制/关闭固定,条目区滚动。
	kit.ModalTall(c, &u.inboxUp, feedback.ModalProps{Title: "任务收件箱", Width: 560, NoFooter: true}, func() {
		mui.Column(c).Gap(spaceLG).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Text(c, "只报计划确认、关键产出、阻塞、需拍板、完成与失败，不报普通工具流水。"+
				"主会话忙碌时攒着合并，空闲时一条合并汇报落主会话；没有新结果不通知。").
				FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
			u.inboxControls(c, tk)
			mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			u.inboxEntries(c, tk)
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Justify(mui.End).Children(func() {
				closeBtn := kit.Button(c, "关闭", action.ButtonProps{Size: theme.Small})
				closeBtn.Radius(6)
				if closeBtn.Clicked() {
					u.inboxUp = false
					c.Invalidate()
				}
			})
		})
	})
}

// inboxControls 是频率/静默限制的就地控制：点按循环切换并立即
// 落盘生效。口径明示在按钮文案与下方一行说明里。
func (u *UI) inboxControls(c *mui.Context, tk *theme.Tokens) {
	p := &u.App.Prefs
	notifyLabel := "通知：开"
	if p.InboxNotifyOff {
		notifyLabel = "通知：关"
	}
	mergeLabel := "合并窗口：立即"
	if p.InboxMergeMinutes > 0 {
		mergeLabel = fmt.Sprintf("合并窗口：%d 分钟", p.InboxMergeMinutes)
	}
	quietLabel := "静默时段：关"
	switch p.InboxQuiet {
	case "22-8":
		quietLabel = "静默时段：22:00–08:00"
	case "23-7":
		quietLabel = "静默时段：23:00–07:00"
	}
	mui.Column(c).Gap(spaceMD).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			b := kit.Button(c, notifyLabel, action.ButtonProps{Size: theme.Small})
			b.Radius(6)
			if b.Clicked() {
				p.InboxNotifyOff = !p.InboxNotifyOff
				u.saveInboxPrefs(c)
			}
			b = kit.Button(c, mergeLabel, action.ButtonProps{Size: theme.Small})
			b.Radius(6)
			if b.Clicked() {
				switch p.InboxMergeMinutes {
				case 0:
					p.InboxMergeMinutes = 1
				case 1:
					p.InboxMergeMinutes = 5
				case 5:
					p.InboxMergeMinutes = 15
				default:
					p.InboxMergeMinutes = 0
				}
				u.saveInboxPrefs(c)
			}
			b = kit.Button(c, quietLabel, action.ButtonProps{Size: theme.Small})
			b.Radius(6)
			if b.Clicked() {
				switch p.InboxQuiet {
				case "":
					p.InboxQuiet = "22-8"
				case "22-8":
					p.InboxQuiet = "23-7"
				default:
					p.InboxQuiet = ""
				}
				u.saveInboxPrefs(c)
			}
		})
		mui.Text(c, "关闭通知后仍记录进收件箱，只是不自动汇报；静默时段内攒着，结束后合并成一条；"+
			"合并窗口是两次汇报的最小间隔。提问/审批弹窗不受影响。").
			FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextTertiary)
	})
}

func (u *UI) saveInboxPrefs(c *mui.Context) {
	_ = u.App.SavePrefs()
	u.App.FlushInbox() // 重新打开/结束静默后，攒着的立即收敛
	c.Invalidate()
}

// inboxEntries 列条目（新在前）：种类、标题、明细、归属与状态，
// 以及定位按钮（子会话/任务/来源会话）。发丝线分隔，无卡片底。
func (u *UI) inboxEntries(c *mui.Context, tk *theme.Tokens) {
	mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).MaxWidthPercent(100).Children(func() {
		if len(u.App.Inbox) == 0 {
			mui.Text(c, "暂无新结果。子任务完成、失败或需要你拍板时会出现在这里。").
				FontSize(13).TextColor(tk.TextSecondary)
			return
		}
		mui.Column(c).Gap(spaceMD).Padding(0, spaceMD, 0, 0).Children(func() {
			for i := len(u.App.Inbox) - 1; i >= 0; i-- {
				e := u.App.Inbox[i]
				if e == nil {
					continue
				}
				if i < len(u.App.Inbox)-1 {
					mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				}
				u.inboxEntryRow(c, tk, e)
			}
		})
	})
}

func (u *UI) inboxEntryRow(c *mui.Context, tk *theme.Tokens, e *app.InboxEntry) {
	state := "待汇报"
	if e.Reported {
		state = "已汇报"
	}
	meta := state + " · " + e.At.Local().Format("01-02 15:04")
	if bot := u.App.BotByID(e.BotID); bot != nil {
		meta = bot.Name + " · " + meta
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			dot := tk.TextTertiary
			switch e.Kind {
			case app.InboxFailed, app.InboxBlocked:
				dot = tk.Error
			case app.InboxDecision:
				dot = tk.Warning
			case app.InboxDone, app.InboxOutput:
				dot = tk.Primary
			}
			mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
			mui.Text(c, app.InboxKindLabel(e.Kind)).FontSize(fontCaption).
				FontWeight(600).TextColor(tk.TextSecondary).Shrink(0)
			mui.Text(c, e.Title).FontSize(13).TextColor(tk.Text).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			mui.Text(c, meta).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
		})
		if e.Detail != "" {
			mui.Text(c, e.Detail).FontSize(fontCaption).LineHeight(1.5).
				TextColor(tk.TextSecondary)
		}
		u.inboxEntryActions(c, e)
	})
}

// inboxEntryActions 是条目的定位按钮。跳转先关收件箱弹窗，深度 ≤1。
func (u *UI) inboxEntryActions(c *mui.Context, e *app.InboxEntry) {
	type act struct {
		label string
		fn    func()
	}
	var acts []act
	if e.ToolID != "" && e.SessionID != 0 {
		if d, ok := u.inboxSubagentDetails(e); ok {
			acts = append(acts, act{"查看子会话", func() {
				u.inboxUp = false
				u.SelectConversation(e.SessionID)
				u.openSubagent(e.SessionID, e.Turn, e.ToolID, d)
			}})
		}
	}
	if e.TaskID != 0 && e.LeaderID != 0 && u.App.BotTaskByID(e.TaskID) != nil {
		acts = append(acts, act{"查看任务", func() {
			u.inboxUp = false
			u.openCollabPage(e.LeaderID, collabTabBoard)
		}})
	}
	if e.SessionID != 0 && u.App.SessionByID(e.SessionID) != nil {
		acts = append(acts, act{"打开会话", func() {
			u.inboxUp = false
			u.SelectConversation(e.SessionID)
		}})
	}
	if len(acts) == 0 {
		return
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		for _, a := range acts {
			b := kit.Button(c, a.label, action.ButtonProps{Size: theme.Small})
			b.Radius(6)
			if b.Clicked() {
				a.fn()
				c.Invalidate()
			}
		}
	})
}

// inboxSubagentDetails 按条目定位找回子任务工具卡片的 details；
// 来源会话/卡片已被删除时返回 false，按钮不展示。
func (u *UI) inboxSubagentDetails(e *app.InboxEntry) (subagentDetails, bool) {
	s := u.App.SessionByID(e.SessionID)
	if s == nil {
		return subagentDetails{}, false
	}
	for _, m := range s.Messages {
		if m == nil || m.ID != e.Turn {
			continue
		}
		for _, call := range m.Tools {
			if call != nil && call.ID == e.ToolID {
				return parseSubagentDetails(call.Details)
			}
		}
	}
	return subagentDetails{}, false
}
