package ui

// 单机器人看板真保留式实现(批 E)。快照折算在 宿主帧完成
// (BotBoard/plan/任务图/子代理全折成字符串与行项目),retained
// 子树只读快照;动作回调宿主字段/方法。相对时间在折算时取,
// 每帧折算但快照等值跳过——分钟级变化自然推入。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type boardDotTone int

const (
	boardDotGray boardDotTone = iota
	boardDotWarning
	boardDotPrimary
	boardDotSuccess
)

func boardDotToneOf(bs app.BotBoardSession) boardDotTone {
	counts := boardCounts(bs.Session)
	switch {
	case counts["blocked"] > 0:
		return boardDotWarning
	case bs.Running || counts["in_progress"] > 0:
		return boardDotPrimary
	case counts["completed"] > 0:
		return boardDotSuccess
	default:
		return boardDotGray
	}
}

type boardSnapshot struct {
	BotName     string
	Meta        string
	SidebarOpen bool
	Empty       bool
	Chips       []boardChip
	Detail      *boardDetail
	Others      []boardCompact
	ShowAll     bool
}

type boardChip struct {
	Key       string
	Label     string
	Dot       boardDotTone
	Selected  bool
	SessionID int // 0=全部
}

type boardCompact struct {
	SessionID int
	Title     string
	Summary   string
	Meta      string
	Dot       boardDotTone
}

type boardDetail struct {
	SessionID  int
	Title      string
	Mode       string
	Meta       string
	Running    bool
	SteerOpen  bool
	PlanEmpty  string // 空状态一行计数;无计划时「暂无计划」
	Sections   []boardPlanSection
	GraphLines []string
	// Subagents 是统一投影(批2,Coarse 去秒级用时防整页
	// 每帧重建),不再拼字符串丢状态/结论。
	Subagents []SubagentView
}

type boardPlanSection struct {
	Head  string
	Steps []boardStep
}

type boardStep struct {
	Key        string
	ID         string
	Content    string
	Status     string
	BriefRefs  string
	Acceptance string
	Evidence   string
	Open       bool
}

type boardBridge struct {
	*rkit.Bridge[boardSnapshot]
	hostCtx   *hostui.Context
	rowBuilds int
}

func (u *UI) boardBridge() *boardBridge {
	if u.boardRetained == nil {
		u.boardRetained = &boardBridge{Bridge: rkit.NewBridge[boardSnapshot]()}
	}
	return u.boardRetained
}

// botBoardPageView 画看板整页(宿主每帧调用):折算快照推桥,挂子树。
func (u *UI) botBoardPageView(c *hostui.Context, tk *theme.Tokens) {
	bot := u.App.BotByID(u.boardBotID)
	if bot == nil {
		u.boardPage = false
		u.chatPanel(c)
		return
	}
	br := u.boardBridge()
	br.hostCtx = c
	br.Push(u.boardSnapshotOf(c.Now(), bot), tk)
}

func (u *UI) boardSnapshotOf(now time.Time, bot *app.Bot) *boardSnapshot {
	board := u.App.BotBoard(bot.ID)
	sel := -1
	if u.boardSelSession > 0 {
		for i, bs := range board {
			if bs.Session.ID == u.boardSelSession {
				sel = i
				break
			}
		}
	}
	if sel < 0 && u.boardSelSession != 0 && len(board) > 0 {
		sel = 0
	}
	snap := &boardSnapshot{
		BotName:     bot.Name,
		Meta:        strconv.Itoa(len(board)) + " 个会话",
		SidebarOpen: u.sidebarOpen,
		Empty:       len(board) == 0,
		ShowAll:     u.boardShowAll,
	}
	snap.Chips = append(snap.Chips, boardChip{
		Key: "all", Label: fmt.Sprintf("全部 %d", len(board)),
		Dot: boardDotGray, Selected: sel < 0,
	})
	for i, bs := range board {
		if i >= 4 {
			break
		}
		snap.Chips = append(snap.Chips, boardChip{
			Key:       "s" + strconv.Itoa(bs.Session.ID),
			Label:     app.Clip(boardTitle(bs.Session), 14) + " · " + boardStatusSummary(bs),
			Dot:       boardDotToneOf(bs),
			Selected:  i == sel,
			SessionID: bs.Session.ID,
		})
	}
	compact := func(bs app.BotBoardSession) boardCompact {
		summary := boardStatusSummary(bs)
		if u.App.EffectiveExecMode(bs.Session) == app.ExecModeAgent {
			summary = "AGENT · " + summary
		}
		return boardCompact{
			SessionID: bs.Session.ID,
			Title:     boardTitle(bs.Session),
			Summary:   summary,
			Meta:      app.RelativeTime(now, bs.Session.Updated) + " · " + botBoardMeta(bs),
			Dot:       boardDotToneOf(bs),
		}
	}
	if sel >= 0 {
		snap.Detail = u.boardDetailOf(now, board[sel])
		for i, bs := range board {
			if i != sel {
				snap.Others = append(snap.Others, compact(bs))
			}
		}
	} else {
		for _, bs := range board {
			snap.Others = append(snap.Others, compact(bs))
		}
	}
	return snap
}

func (u *UI) boardDetailOf(now time.Time, bs app.BotBoardSession) *boardDetail {
	sess := bs.Session
	mode := "机器人"
	if u.App.EffectiveExecMode(sess) == app.ExecModeAgent {
		mode = "AGENT"
	}
	if sess.Kind == app.SessionKindMain {
		mode += " · 主会话"
	}
	d := &boardDetail{
		SessionID: sess.ID,
		Title:     boardTitle(sess),
		Mode:      mode + " · " + app.RelativeTime(now, sess.Updated),
		Meta:      botBoardMeta(bs),
		Running:   bs.Running,
		SteerOpen: u.boardSteerSession == sess.ID,
	}
	if sess.Todo == nil || len(sess.Todo.Steps) == 0 {
		d.PlanEmpty = "暂无计划"
	} else {
		byStatus := map[string][]app.TodoStep{}
		for _, step := range sess.Todo.Steps {
			byStatus[step.Status] = append(byStatus[step.Status], step)
		}
		var empty []string
		for _, st := range []struct{ status, label string }{
			{"pending", "待办"}, {"in_progress", "进行"}, {"blocked", "阻塞"}, {"completed", "完成"},
		} {
			if len(byStatus[st.status]) == 0 {
				empty = append(empty, st.label+" 0")
			}
		}
		d.PlanEmpty = strings.Join(empty, " · ")
		for _, st := range boardStatuses {
			steps := byStatus[st.status]
			if len(steps) == 0 {
				continue
			}
			sec := boardPlanSection{Head: fmt.Sprintf("%s %d", st.label, len(steps))}
			for i, step := range steps {
				key := strconv.Itoa(sess.ID) + "/" + step.ID
				if step.ID == "" {
					key = strconv.Itoa(sess.ID) + "/#" + strconv.Itoa(i) + "/" + step.Status
				}
				bs2 := boardStep{
					Key: key, ID: step.ID, Content: step.Content, Status: step.Status,
					Acceptance: step.Acceptance, Evidence: step.Evidence,
					Open: (step.Acceptance != "" || step.Evidence != "") && u.boardStepOpen[key],
				}
				if len(step.BriefRefs) > 0 {
					bs2.BriefRefs = "契约 " + strings.Join(step.BriefRefs, " · ")
				}
				sec.Steps = append(sec.Steps, bs2)
			}
			d.Sections = append(d.Sections, sec)
		}
	}
	for _, line := range app.TaskGraphLines(app.SessionTaskGraph(sess)) {
		if line = strings.TrimSpace(line); line != "" && line != "无" {
			d.GraphLines = append(d.GraphLines, line)
		}
	}
	for _, v := range subagentViewsOf(sess, now) {
		d.Subagents = append(d.Subagents, v.Coarse())
	}
	return d
}

func (br *boardBridge) dot(tone boardDotTone, size float32) {
	tk := br.Tk
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			switch tone {
			case boardDotWarning:
				return s.Background(t.Warning)
			case boardDotPrimary:
				return s.Background(t.Primary)
			case boardDotSuccess:
				return s.Background(t.Success)
			default:
				return s.Background(t.TextTertiary)
			}
		}))
}

func (br *boardBridge) sectionHead(title string) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceXL), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Box().Style(s.Height(1), s.Grow(1),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
	})
}

func (br *boardBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			attrs := []s.Attr{s.Background(t.BgContainer)}
			if snap := br.Snap.Get(); snap != nil && snap.SidebarOpen {
				attrs = append(attrs, s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Row().Style(
			s.Height(chatHeaderHeight), s.NoShrink(true),
			s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG), s.Align(s.Center),
		).Children(func() {
			ui.Icon(lucide.ListTodo()).Style(s.Width(16), s.Height(16),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if snap := br.Snap.Get(); snap != nil {
						return "看板 · " + snap.BotName
					}
					return "看板"
				}).Style(s.FontSize(15), s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(func() string {
					if snap := br.Snap.Get(); snap != nil {
						return snap.Meta
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
			rkit.BackButton(tk, "返回对话", func() {
				u.boardPage = false
				br.hostCtx.Invalidate()
			})
		})
		rkit.Divider(tk)
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Empty
		}, func() {
			ui.Column().Style(s.Grow(1), s.Padding(style.Pad(space2XL)),
				s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Icon(lucide.ListTodo()).Style(s.Width(28), s.Height(28),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				ui.Text("还没有会话").Style(s.FontSize(20), s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("和这个机器人开始对话后,计划与工具健康会出现在这里。").
					Style(s.FontSize(fontLabel), s.LineHeight(1.6),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && !snap.Empty
		}, func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				br.chips(u)
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(spaceXL), s.Padding(style.Pad(space2XL)),
						s.Width(s.Fill)).Children(func() {
						br.body(u)
					})
				})
			})
		})
	})
}

func (br *boardBridge) chips(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Padding(style.Pad(spaceXL, space2XL)),
		s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.For(func() []boardChip {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Chips
			}
			return nil
		}, func(ch boardChip) string { return ch.Key }, func(ch boardChip) {
			ui.ButtonBase().Label(ch.Label).OnClick(func() {
				u.boardSelSession = ch.SessionID
				if ch.SessionID == 0 {
					u.boardShowAll = false
				}
				br.hostCtx.Invalidate()
			}).Style(
				s.Direction(s.Horizontal), s.Gap(spaceMD), s.Align(s.Center),
				s.Padding(style.Pad(spaceSM, spaceXL)), s.Radius(radiusCard),
				s.NoShrink(true), s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					border := t.BorderSecondary
					if ch.Selected {
						border = t.Primary
					}
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)), s.BorderColor(border),
						s.BorderStyle(s.Solid),
						s.Hover(s.Background(t.PrimaryFillQuaternary)))
				}),
			).Children(func() {
				br.dot(ch.Dot, 6)
				weight := 400
				if ch.Selected {
					weight = 600
				}
				ui.Text(ch.Label).Style(s.FontSize(fontLabel),
					s.FontWeight(s.Weight(weight)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		})
	})
}

// body 是详情+其他会话:整区 DynamicOn 按快照摘要键重建(详情结构
// 随选中会话变;行级复用在紧凑行/步骤行内部靠结构稳定,区重建
// 成本是详情一屏,等值帧零重跑由桥保证)。
func (br *boardBridge) body(u *UI) {
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil {
			return ""
		}
		return fmt.Sprintf("%#v", snap)
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceXL), s.Width(s.Fill)).Children(func() {
			if snap.Detail != nil {
				br.detail(u, snap.Detail)
				if len(snap.Others) > 0 {
					br.sectionHead("其他会话")
				}
			}
			br.compactRows(u, snap)
		})
	})
}

func (br *boardBridge) detail(u *UI, d *boardDetail) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(d.Title).Style(s.FontSize(fontTitle), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(d.Mode).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Spacer()
			if d.Running {
				label := "留言纠偏"
				if d.SteerOpen {
					label = "收起"
				}
				rkit.Button(tk, label, rkit.BtnOutline, func() {
					if u.boardSteerSession == d.SessionID {
						u.boardSteerSession = 0
					} else {
						u.boardSteerSession = d.SessionID
						u.boardSteerText = ""
					}
					br.hostCtx.Invalidate()
				})
			}
			rkit.Button(tk, "打开会话", rkit.BtnOutline, func() {
				u.SelectConversation(d.SessionID)
				br.hostCtx.Invalidate()
			})
		})
		ui.Text(d.Meta).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		if d.SteerOpen {
			br.steerRow(u, d)
		}
		if d.PlanEmpty != "" {
			ui.Text(d.PlanEmpty).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
		for _, sec := range d.Sections {
			br.sectionHead(sec.Head)
			for _, step := range sec.Steps {
				br.stepRow(u, step)
			}
		}
		if len(d.GraphLines) > 0 {
			ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill)).Children(func() {
				ui.Text("子任务任务图（会话合并）").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				for _, line := range d.GraphLines {
					ui.Text("– "+line).Style(s.FontSize(13), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				}
			})
		}
		if len(d.Subagents) > 0 {
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
				ui.Text(fmt.Sprintf("子代理（%d）", len(d.Subagents))).Style(
					s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				for _, sub := range d.Subagents {
					br.subagentRow(u, sub)
				}
			})
		}
	})
}

// subagentRow 是看板子代理行:状态点+标题+状态指标+活动/
// 结论首句+查看子会话(抽屉覆盖看板,关闭回看板)。
func (br *boardBridge) subagentRow(u *UI, sub SubagentView) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
			s.Margin(style.Pad(5, 0, 0, 0)),
			s.Dynamic(func() s.Attr {
				return s.Background(subagentDotColor(tk.Get(), sub))
			}))
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Text(sub.Title()).Style(s.FontSize(13), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			line := sub.StatusLine()
			if detail := sub.DetailLine(); detail != "" {
				line += " · " + detail
			}
			ui.Text(line).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		rkit.Button(tk, "查看子会话", rkit.BtnOutline, func() {
			u.openSubagentByView(sub)
			br.hostCtx.Invalidate()
		})
	})
}

func (br *boardBridge) steerRow(u *UI, d *boardDetail) {
	tk := br.Tk
	draft := ui.NewSignal(u.boardSteerText)
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
		rkit.Input(tk, draft, "看板留言", "给正在跑的回合留言纠偏…", func() {
			u.boardSteerText = draft.Peek()
		})
		rkit.Button(tk, "注入", rkit.BtnPrimary, func() {
			text := strings.TrimSpace(u.boardSteerText)
			if text == "" {
				return
			}
			if err := u.App.InsertContext(d.SessionID, "【看板留言】"+text, "看板"); err != nil {
				hostui.ShowToast(br.hostCtx, hostui.ToastProps{
					Title: "注入失败", Description: err.Error(), Type: hostui.ToastError})
				return
			}
			u.boardSteerText = ""
			u.boardSteerSession = 0
			hostui.ShowToast(br.hostCtx, hostui.ToastProps{
				Title: "已注入,下一步生效", Type: hostui.ToastSuccess})
			br.hostCtx.Invalidate()
		})
	})
}

func (br *boardBridge) stepRow(u *UI, step boardStep) {
	br.rowBuilds++
	tk := br.Tk
	icon := lucide.Circle()
	tone := boardDotGray
	switch step.Status {
	case "completed":
		icon, tone = lucide.CheckCircle2(), boardDotSuccess
	case "in_progress":
		icon, tone = lucide.Play(), boardDotPrimary
	case "blocked":
		icon, tone = lucide.CircleAlert(), boardDotWarning
	}
	rkit.Card(tk, false, spaceMD, func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(16), s.Height(16), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					switch tone {
					case boardDotSuccess:
						return s.TextColor(t.Success)
					case boardDotPrimary:
						return s.TextColor(t.Primary)
					case boardDotWarning:
						return s.TextColor(t.Warning)
					default:
						return s.TextColor(t.TextTertiary)
					}
				}))
			if step.ID != "" {
				ui.Text(step.ID).Style(s.FontSize(fontCaption), s.SingleLine(true),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			ui.Text(step.Content).Style(s.FontSize(fontLabel), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if step.BriefRefs != "" {
				ui.Text(step.BriefRefs).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			}
			if step.Acceptance != "" || step.Evidence != "" {
				label := "展开证据"
				if step.Open {
					label = "收起"
				}
				rkit.Button(tk, label, rkit.BtnOutline, func() {
					if u.boardStepOpen == nil {
						u.boardStepOpen = map[string]bool{}
					}
					u.boardStepOpen[step.Key] = !step.Open
					br.hostCtx.Invalidate()
				})
			}
		})
		if step.Open {
			rkit.Divider(tk)
			if step.Acceptance != "" {
				br.stepDetail("验收", step.Acceptance)
			}
			if step.Evidence != "" {
				br.stepDetail("证据", step.Evidence)
			}
		}
	})
}

func (br *boardBridge) stepDetail(label, text string) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG)).Children(func() {
		ui.Text(label).Style(s.FontSize(fontCaption), s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Text(text).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
			s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
}

func (br *boardBridge) compactRows(u *UI, snap *boardSnapshot) {
	tk := br.Tk
	rows := snap.Others
	shown := rows
	if !snap.ShowAll && len(rows) > 4 {
		shown = rows[:4]
	}
	for _, row := range shown {
		br.compactRow(u, row)
	}
	if len(rows) > 4 {
		label := fmt.Sprintf("展开其余 %d 个会话", len(rows)-4)
		if snap.ShowAll {
			label = "收起"
		}
		ui.ButtonBase().Label(label).OnClick(func() {
			u.boardShowAll = !u.boardShowAll
			br.hostCtx.Invalidate()
		}).Style(
			s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Center),
			s.Padding(style.Pad(spaceLG, spaceXL)), s.Radius(radiusCard),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgContainer),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Hover(s.Background(t.PrimaryFillQuaternary)))
			}),
		).Children(func() {
			ui.Text(label).Style(s.FontSize(fontLabel), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Spacer()
			ui.Icon(lucide.ChevronRight()).Style(s.Width(14), s.Height(14),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	}
}

func (br *boardBridge) compactRow(u *UI, row boardCompact) {
	br.rowBuilds++
	tk := br.Tk
	ui.Row().Style(
		s.Gap(spaceXL), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, spaceXL)), s.Radius(radiusCard),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		br.dot(row.Dot, 7)
		ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(fontLabel),
					s.FontWeight(s.Weight(600)), s.SingleLine(true), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(row.Summary).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
			ui.Text(row.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		rkit.Button(tk, "打开", rkit.BtnOutline, func() {
			u.SelectConversation(row.SessionID)
			br.hostCtx.Invalidate()
		})
	})
}
