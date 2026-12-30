package ui

// 任务收件箱真保留式内容(批 E,第三轮壳随 modalPush 脱旧对账),
// 壳内控制行/条目表走快照+For;
// 定位跳转先关弹窗再开任务弹窗/整页,深度 ≤1 口径不变。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type inboxSnapshot struct {
	NotifyLabel string
	MergeLabel  string
	QuietLabel  string
	Entries     []inboxItem
}

type inboxItem struct {
	ID        int
	Kind      string
	KindLabel string
	Title     string
	Detail    string
	Meta      string
	// SubLine 是子代理投影一行(状态/指标/用量/结论首句),
	// 条目定位到子任务卡时才有;与面板/看板同口径。
	SubLine string
	// 定位动作的可用性与坐标(点击时按坐标回调宿主,不持条目指针)。
	CanSub     bool
	CanTask    bool
	CanSession bool
	SessionID  int
	Turn       int
	ToolID     string
	TaskID     int
	LeaderID   int
}

type inboxBridge struct {
	*rkit.Bridge[inboxSnapshot]
	hostCtx   *hostui.Context
	rowBuilds int
}

func (u *UI) inboxBridge() *inboxBridge {
	if u.inboxRetained == nil {
		u.inboxRetained = &inboxBridge{Bridge: rkit.NewBridge[inboxSnapshot]()}
	}
	return u.inboxRetained
}

// inboxContentPush 在弹窗开着时每帧调用:折算快照推桥。
// 正文构建归保留式弹窗壳打开时调用(批 E 第三轮)。
func (u *UI) inboxContentPush(c *hostui.Context, tk *theme.Tokens) {
	br := u.inboxBridge()
	br.hostCtx = c
	br.Push(u.inboxSnapshotOf(), tk)
}

func (u *UI) inboxSnapshotOf() *inboxSnapshot {
	p := &u.App.Prefs
	snap := &inboxSnapshot{NotifyLabel: "通知：开", MergeLabel: "合并窗口：立即", QuietLabel: "静默时段：关"}
	if p.InboxNotifyOff {
		snap.NotifyLabel = "通知：关"
	}
	if p.InboxMergeMinutes > 0 {
		snap.MergeLabel = fmt.Sprintf("合并窗口：%d 分钟", p.InboxMergeMinutes)
	}
	switch p.InboxQuiet {
	case "22-8":
		snap.QuietLabel = "静默时段：22:00–08:00"
	case "23-7":
		snap.QuietLabel = "静默时段：23:00–07:00"
	}
	for i := len(u.App.Inbox) - 1; i >= 0; i-- {
		e := u.App.Inbox[i]
		if e == nil {
			continue
		}
		state := "待汇报"
		if e.Reported {
			state = "已汇报"
		}
		meta := state + " · " + e.At.Local().Format("01-02 15:04")
		if bot := u.App.BotByID(e.BotID); bot != nil {
			meta = bot.Name + " · " + meta
		}
		item := inboxItem{
			ID: e.ID, Kind: e.Kind, KindLabel: app.InboxKindLabel(e.Kind),
			Title: e.Title, Detail: e.Detail, Meta: meta,
			SessionID: e.SessionID, Turn: e.Turn, ToolID: e.ToolID,
			TaskID: e.TaskID, LeaderID: e.LeaderID,
		}
		if e.ToolID != "" && e.SessionID != 0 {
			if v, ok := u.inboxSubagentView(e); ok {
				item.CanSub = true
				parts := []string{v.StatusLine()}
				if usage := v.Usage.Line(); usage != "" {
					parts = append(parts, usage)
				}
				if detail := v.DetailLine(); detail != "" {
					parts = append(parts, detail)
				}
				item.SubLine = strings.Join(parts, " · ")
			}
		}
		item.CanTask = e.TaskID != 0 && e.LeaderID != 0 && u.App.BotTaskByID(e.TaskID) != nil
		item.CanSession = e.SessionID != 0 && u.App.SessionByID(e.SessionID) != nil
		snap.Entries = append(snap.Entries, item)
	}
	return snap
}

func (br *inboxBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Gap(spaceLG), s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		ui.Text("只报计划确认、关键产出、阻塞、需拍板、完成与失败，不报普通工具流水。"+
			"主会话忙碌时攒着，空闲时开一轮消费轮真核对真汇报；没有新结果不通知。").
			Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		br.controls(u)
		rkit.Divider(tk)
		br.entries(u)
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			rkit.Button(tk, "关闭", rkit.BtnOutline, func() {
				u.closeModalOrReturn("inbox", func() { u.inboxUp = false })
				br.hostCtx.Invalidate()
			})
		})
	})
}

// controls 是频率/静默限制的就地控制:点按循环切换并立即落盘。
// 标签随快照变,整行 DynamicOn 按三标签键重建。
func (br *inboxBridge) controls(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil {
			return ""
		}
		return snap.NotifyLabel + "\x00" + snap.MergeLabel + "\x00" + snap.QuietLabel
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil {
			return
		}
		p := &u.App.Prefs
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
				rkit.Button(tk, snap.NotifyLabel, rkit.BtnOutline, func() {
					p.InboxNotifyOff = !p.InboxNotifyOff
					u.saveInboxPrefs(br.hostCtx)
				})
				rkit.Button(tk, snap.MergeLabel, rkit.BtnOutline, func() {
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
					u.saveInboxPrefs(br.hostCtx)
				})
				rkit.Button(tk, snap.QuietLabel, rkit.BtnOutline, func() {
					switch p.InboxQuiet {
					case "":
						p.InboxQuiet = "22-8"
					case "22-8":
						p.InboxQuiet = "23-7"
					default:
						p.InboxQuiet = ""
					}
					u.saveInboxPrefs(br.hostCtx)
				})
			})
			ui.Text("关闭通知后仍记录进收件箱，只是不自动汇报；静默时段内攒着，结束后合并成一条；"+
				"合并窗口是两次汇报的最小间隔。提问/审批弹窗不受影响。").
				Style(s.FontSize(fontCaption), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	})
}

func (br *inboxBridge) entries(u *UI) {
	tk := br.Tk
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && len(snap.Entries) == 0
		}, func() {
			ui.Text("暂无新结果。子任务完成、失败或需要你拍板时会出现在这里。").
				Style(s.FontSize(13),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		ui.Column().Style(s.Gap(spaceMD),
			s.Padding(style.Pad(0, spaceMD, 0, 0)), s.Width(s.Fill)).Children(func() {
			ui.For(func() []inboxItem {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Entries
				}
				return nil
			}, func(e inboxItem) int { return e.ID }, func(e inboxItem) {
				br.entryRow(u, e)
			})
		})
	})
}

func (br *inboxBridge) entryRow(u *UI, e inboxItem) {
	br.rowBuilds++
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Padding(style.Pad(0, 0, spaceMD, 0)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					dot := t.TextTertiary
					switch e.Kind {
					case app.InboxFailed, app.InboxBlocked:
						dot = t.Error
					case app.InboxDecision:
						dot = t.Warning
					case app.InboxDone, app.InboxOutput:
						dot = t.Primary
					}
					return s.Background(dot)
				}))
			ui.Text(e.KindLabel).Style(s.FontSize(fontCaption),
				s.FontWeight(s.Weight(600)), s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Text(e.Title).Style(s.FontSize(13), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(e.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		if e.Detail != "" {
			ui.Text(e.Detail).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		}
		if e.SubLine != "" {
			ui.Text(e.SubLine).Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
		if e.CanSub || e.CanTask || e.CanSession {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
				if e.CanSub {
					rkit.Button(tk, "查看子会话", rkit.BtnOutline, func() {
						entry := &app.InboxEntry{SessionID: e.SessionID, Turn: e.Turn, ToolID: e.ToolID}
						if v, ok := u.inboxSubagentView(entry); ok {
							u.pushModalReturn("task-detail", "inbox", "收件箱",
								func() { u.inboxUp = true })
							u.inboxUp = false
							u.openTaskModalByView(v)
						}
						br.hostCtx.Invalidate()
					})
				}
				if e.CanTask {
					rkit.Button(tk, "查看任务", rkit.BtnOutline, func() {
						u.inboxUp = false
						u.openBoardCollab(e.LeaderID, collabTabBoard)
						br.hostCtx.Invalidate()
					})
				}
				if e.CanSession {
					rkit.Button(tk, "打开会话", rkit.BtnOutline, func() {
						u.inboxUp = false
						u.SelectConversation(e.SessionID)
						br.hostCtx.Invalidate()
					})
				}
			})
		}
	})
}
