package ui

// 单机器人看板:一个机器人的全部直聊会话一张页——会话 chips 切换、
// 选中会话 plan 分段(空状态合并一行、步骤一行证据折叠)、其他会话
// 紧凑行,数据直读 App 状态(见 app.BotBoard)。机器人有人格家目录、
// 有看板可见,而不是聊天框+黑盒循环。整页仿协作页,弹窗深度 0。

import (
	"fmt"
	"strconv"
	"strings"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// openBotBoard 打开某机器人的看板页;与协作页同占主区,互斥。
func (u *UI) openBotBoard(botID int) {
	if u.App.BotByID(botID) == nil {
		return
	}
	u.boardBotID = botID
	u.boardPage = true
	u.boardSelSession = -1 // -1=默认选第一个(运行中/最近更新);0=全部
	u.boardShowAll = false
	u.boardSteerSession = 0
	u.boardSteerText = ""
	u.collabPage = false
	u.memoryPage = false
	u.pluginListPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	if u.Plugins != nil {
		u.Plugins.ClosePage()
	}
}

var boardStatuses = []struct{ status, label string }{
	{"in_progress", "进行"}, {"blocked", "阻塞"}, {"pending", "待办"}, {"completed", "完成"},
}

// boardCounts 统计会话 plan 各状态步数。
func boardCounts(s *app.Session) map[string]int {
	counts := map[string]int{}
	if s.Todo != nil {
		for _, step := range s.Todo.Steps {
			counts[step.Status]++
		}
	}
	return counts
}

// boardStatusSummary 是会话状态摘要短语:进行/阻塞优先,其次完成数。
func boardStatusSummary(bs app.BotBoardSession) string {
	counts := boardCounts(bs.Session)
	var parts []string
	if bs.Running {
		parts = append(parts, "运行中")
	}
	for _, st := range boardStatuses {
		if counts[st.status] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", st.label, counts[st.status]))
		}
	}
	if len(parts) == 0 {
		return "无计划"
	}
	return strings.Join(parts, " · ")
}

// boardDotColor 是会话状态点颜色:阻塞琥珀、运行/进行靛蓝、完成绿、其余灰。
func boardDotColor(tk *theme.Tokens, bs app.BotBoardSession) mui.Color {
	counts := boardCounts(bs.Session)
	switch {
	case counts["blocked"] > 0:
		return tk.Warning
	case bs.Running || counts["in_progress"] > 0:
		return tk.Primary
	case counts["completed"] > 0:
		return tk.Success
	default:
		return tk.TextTertiary
	}
}

func boardTitle(s *app.Session) string {
	if s.Title != "" {
		return s.Title
	}
	return "会话 #" + strconv.Itoa(s.ID)
}

// botBoardPageView 画看板整页:chips 切换 + 选中详情 + 其他会话紧凑行。
func (u *UI) botBoardPageView(c *mui.Context, tk *theme.Tokens) {
	bot := u.App.BotByID(u.boardBotID)
	if bot == nil {
		u.boardPage = false
		u.chatPanel(c)
		return
	}
	board := u.App.BotBoard(bot.ID)
	// 解析选中会话:-1 或已消失的 id 回落到第一个;0=全部。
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
	u.pageFrame(c, tk, func() {
		u.pageHeader(c, tk, pageHeaderSpec{
			Icon:  lucide.ListTodo(),
			Title: "看板 · " + bot.Name,
			Meta:  strconv.Itoa(len(board)) + " 个会话",
			Actions: func() {
				if kit.BackButton(c, "返回对话").Clicked() {
					u.boardPage = false
				}
			},
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		if len(board) == 0 {
			mui.Column(c).Grow(1).Padding(space2XL).Children(func() {
				emptyState(c, emptyStateProps{
					Icon: lucide.ListTodo(), Title: "还没有会话",
					Description: "和这个机器人开始对话后,计划与工具健康会出现在这里。",
				})
			})
			return
		}
		u.botBoardChips(c, tk, board, sel)
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(spaceXL).Padding(space2XL).Children(func() {
				if sel >= 0 {
					u.botBoardDetail(c, tk, board[sel])
					others := make([]app.BotBoardSession, 0, len(board)-1)
					for i, bs := range board {
						if i != sel {
							others = append(others, bs)
						}
					}
					if len(others) > 0 {
						u.botBoardSectionHead(c, tk, "其他会话")
						u.botBoardCompactRows(c, tk, others)
					}
				} else {
					u.botBoardCompactRows(c, tk, board)
				}
			})
		})
	})
}

// botBoardChips 是顶部会话切换 chips:全部 + 前 4 个会话,选中描边强调。
func (u *UI) botBoardChips(c *mui.Context, tk *theme.Tokens, board []app.BotBoardSession, sel int) {
	mui.Row(c).Gap(spaceLG).Padding(spaceXL, space2XL).AlignItems(mui.Center).Children(func() {
		chip := func(label string, dot mui.Color, selected bool, onClick func()) {
			el := mui.ButtonBase(c).Label(label).Row().Gap(spaceMD).AlignItems(mui.Center).
				Padding(spaceSM, spaceXL).Radius(radiusCard).Shrink(0).
				Border(1, tk.BorderSecondary).Background(tk.BgContainer).
				Cursor(mui.CursorPointer).Unselectable()
			if selected {
				el.Border(1, tk.Primary)
			} else if el.Hovered() {
				el.Background(design.HoverSurface(tk))
			}
			el.Children(func() {
				mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
				weight := 400
				if selected {
					weight = 600
				}
				mui.Text(c, label).FontSize(fontLabel).FontWeight(weight).TextColor(tk.Text).SingleLine()
			})
			if el.Clicked() {
				onClick()
			}
		}
		chip(fmt.Sprintf("全部 %d", len(board)), tk.TextTertiary, sel < 0, func() {
			u.boardSelSession = 0
			u.boardShowAll = false
		})
		for i, bs := range board {
			if i >= 4 {
				break
			}
			label := app.Clip(boardTitle(bs.Session), 14) + " · " + boardStatusSummary(bs)
			id := bs.Session.ID
			chip(label, boardDotColor(tk, bs), i == sel, func() {
				u.boardSelSession = id
			})
		}
	})
}

// botBoardSectionHead 是分段标题:小字标题 + 发丝线。
func (u *UI) botBoardSectionHead(c *mui.Context, tk *theme.Tokens, title string) {
	mui.Row(c).Gap(spaceXL).AlignItems(mui.Center).Children(func() {
		mui.Text(c, title).FontSize(fontCaption).FontWeight(600).TextColor(tk.Text).Shrink(0)
		mui.Box(c).Height(1).Grow(1).Background(tk.BorderSecondary)
	})
}

// botBoardMeta 是会话元信息一行:工具健康 + 用量。
func botBoardMeta(bs app.BotBoardSession) string {
	s := bs.Session
	meta := fmt.Sprintf("工具 %d 次 · 失败 %d", bs.ToolTotal, bs.ToolFailed)
	if bs.ToolStreak >= 2 {
		meta += fmt.Sprintf(" · 连错 %d", bs.ToolStreak)
	}
	if bs.LastTool != "" {
		meta += " · 最近 " + bs.LastTool
	}
	if s.Usage != nil && s.Usage.ContextWindow > 0 {
		meta += fmt.Sprintf(" · 上下文 %d%%", s.Usage.ContextUsed*100/s.Usage.ContextWindow)
	}
	if s.Usage != nil && (s.Usage.InputTokens > 0 || s.Usage.OutputTokens > 0) {
		meta += fmt.Sprintf(" · 本轮入 %d / 出 %d token", s.Usage.InputTokens, s.Usage.OutputTokens)
	}
	// 思考占比:供应商没报 reasoning_tokens 时不显示,不假装 0%。
	if pct, ok := app.ReasoningShare(s.Usage); ok {
		meta += fmt.Sprintf(" · 思考占输出 %d%%", pct)
	}
	return meta
}

// botBoardDetail 是选中会话详情:标题行 + 元信息 + plan 分段 + 任务图/子代理。
func (u *UI) botBoardDetail(c *mui.Context, tk *theme.Tokens, bs app.BotBoardSession) {
	s := bs.Session
	mui.Column(c).Gap(spaceLG).Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, boardTitle(s)).FontSize(fontTitle).FontWeight(600).TextColor(tk.Text).
				SingleLine().Shrink(1).MinWidth(0)
			mode := "机器人"
			if u.App.EffectiveExecMode(s) == app.ExecModeAgent {
				mode = "AGENT"
			}
			if s.Kind == app.SessionKindMain {
				mode += " · 主会话"
			}
			mui.Text(c, mode+" · "+app.RelativeTime(c.Now(), s.Updated)).
				FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			mui.Spacer(c)
			if bs.Running {
				label := "留言纠偏"
				if u.boardSteerSession == s.ID {
					label = "收起"
				}
				if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
					if u.boardSteerSession == s.ID {
						u.boardSteerSession = 0
					} else {
						u.boardSteerSession = s.ID
						u.boardSteerText = ""
					}
				}
			}
			if kit.Button(c, "打开会话", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.boardPage = false
				u.App.SelectSession(s.ID)
			}
		})
		mui.Text(c, botBoardMeta(bs)).FontSize(fontCaption).TextColor(tk.TextSecondary)
		if u.boardSteerSession == s.ID {
			u.botBoardSteerRow(c, tk, s)
		}
		u.botBoardPlan(c, tk, s)
		// 子任务任务图:会话级合并图(批 E,按 taskId 跨轮合并,
		// 行内带最近声明轮次;无子任务不展示)。
		if lines := app.TaskGraphLines(app.SessionTaskGraph(s)); len(lines) > 0 {
			reportSection(c, tk, "子任务任务图（会话合并）", lines)
		}
		u.botBoardSubagents(c, tk, s)
	})
}

// botBoardCompactRows 是紧凑会话行列表:超过 4 行折叠成「展开其余 N 个会话」。
func (u *UI) botBoardCompactRows(c *mui.Context, tk *theme.Tokens, rows []app.BotBoardSession) {
	shown := rows
	if !u.boardShowAll && len(rows) > 4 {
		shown = rows[:4]
	}
	for _, bs := range shown {
		u.botBoardCompactRow(c, tk, bs)
	}
	if len(rows) > 4 {
		label := fmt.Sprintf("展开其余 %d 个会话", len(rows)-4)
		if u.boardShowAll {
			label = "收起"
		}
		el := mui.ButtonBase(c).Label(label).Row().FillWidth().AlignItems(mui.Center).
			Padding(spaceLG, spaceXL).Radius(radiusCard).
			Border(1, tk.BorderSecondary).Background(tk.BgContainer).
			Cursor(mui.CursorPointer).Unselectable()
		if el.Hovered() {
			el.Background(design.HoverSurface(tk))
		}
		el.Children(func() {
			mui.Text(c, label).FontSize(fontLabel).TextColor(tk.TextSecondary)
			mui.Spacer(c)
			mui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(tk.TextTertiary)
		})
		if el.Clicked() {
			u.boardShowAll = !u.boardShowAll
		}
	}
}

// botBoardCompactRow 是一行会话:状态点 + 标题 + 状态摘要 + 元信息 + 打开。
// 点行切换为详情,点「打开」进会话。
func (u *UI) botBoardCompactRow(c *mui.Context, tk *theme.Tokens, bs app.BotBoardSession) {
	s := bs.Session
	mui.Row(c).Gap(spaceXL).AlignItems(mui.Center).
		Padding(spaceLG, spaceXL).Radius(radiusCard).
		Border(1, tk.BorderSecondary).Background(tk.BgContainer).Children(func() {
		mui.Box(c).Size(7, 7).Radius(4).Shrink(0).Background(boardDotColor(tk, bs))
		mui.Column(c).Gap(spaceXS).Grow(1).Basis(0).MinWidth(0).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Text(c, boardTitle(s)).FontSize(fontLabel).FontWeight(600).TextColor(tk.Text).
					SingleLine().Shrink(1).MinWidth(0)
				summary := boardStatusSummary(bs)
				if u.App.EffectiveExecMode(s) == app.ExecModeAgent {
					summary = "AGENT · " + summary
				}
				mui.Text(c, summary).FontSize(fontCaption).TextColor(tk.TextSecondary).Shrink(0)
			})
			mui.Text(c, app.RelativeTime(c.Now(), s.Updated)+" · "+botBoardMeta(bs)).
				FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		})
		if kit.Button(c, "打开", action.ButtonProps{Size: theme.Small}).Clicked() {
			u.boardPage = false
			u.App.SelectSession(s.ID)
		}
	})
}

// botBoardSteerRow 是行内留言纠偏:注入当前回合下一步上下文,不开新轮、不弹窗。
func (u *UI) botBoardSteerRow(c *mui.Context, tk *theme.Tokens, s *app.Session) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Box(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			kit.Input(c, &u.boardSteerText, field.InputProps{Variant: field.InputOutlined, Placeholder: "给正在跑的回合留言纠偏…"}).Label("看板留言")
		})
		if kit.Button(c, "注入", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
			text := strings.TrimSpace(u.boardSteerText)
			if text == "" {
				return
			}
			if err := u.App.InsertContext(s.ID, "【看板留言】"+text, "看板"); err != nil {
				feedback.ShowToast(c, feedback.ToastProps{
					Title: "注入失败", Description: err.Error(), Type: feedback.ToastError,
				})
				return
			}
			u.boardSteerText = ""
			u.boardSteerSession = 0
			feedback.ShowToast(c, feedback.ToastProps{Title: "已注入,下一步生效", Type: feedback.ToastSuccess})
		}
	})
}

// botBoardPlan 画 plan 分段:空状态合并一行计数,非空状态逐段列步骤行。
func (u *UI) botBoardPlan(c *mui.Context, tk *theme.Tokens, s *app.Session) {
	if s.Todo == nil || len(s.Todo.Steps) == 0 {
		mui.Text(c, "暂无计划").FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	byStatus := map[string][]app.TodoStep{}
	for _, step := range s.Todo.Steps {
		byStatus[step.Status] = append(byStatus[step.Status], step)
	}
	// 空状态一行:待办 0 · 进行 0 · 阻塞 0,不再占列。
	var empty []string
	for _, st := range []struct{ status, label string }{
		{"pending", "待办"}, {"in_progress", "进行"}, {"blocked", "阻塞"}, {"completed", "完成"},
	} {
		if len(byStatus[st.status]) == 0 {
			empty = append(empty, st.label+" 0")
		}
	}
	if len(empty) > 0 {
		mui.Text(c, strings.Join(empty, " · ")).FontSize(fontCaption).TextColor(tk.TextTertiary)
	}
	for _, st := range boardStatuses {
		steps := byStatus[st.status]
		if len(steps) == 0 {
			continue
		}
		u.botBoardSectionHead(c, tk, fmt.Sprintf("%s %d", st.label, len(steps)))
		for i, step := range steps {
			u.botBoardStepRow(c, tk, s, step, i)
		}
	}
}

// botBoardStepRow 是一步一行:状态图标 + 标题 + 契约引用 + 证据折叠开关;
// 展开后页内显示验收/证据,不弹窗。
func (u *UI) botBoardStepRow(c *mui.Context, tk *theme.Tokens, s *app.Session, step app.TodoStep, idx int) {
	key := strconv.Itoa(s.ID) + "/" + step.ID
	if step.ID == "" {
		key = strconv.Itoa(s.ID) + "/#" + strconv.Itoa(idx) + "/" + step.Status
	}
	hasDetail := step.Acceptance != "" || step.Evidence != ""
	open := hasDetail && u.boardStepOpen[key]
	icon, tone := lucide.Circle(), tk.TextTertiary
	switch step.Status {
	case "completed":
		icon, tone = lucide.CheckCircle2(), tk.Success
	case "in_progress":
		icon, tone = lucide.Play(), tk.Primary
	case "blocked":
		icon, tone = lucide.CircleAlert(), tk.Warning
	}
	mui.Column(c).Gap(spaceMD).Padding(spaceLG, spaceXL).Radius(radiusCard).
		Border(1, tk.BorderSecondary).Background(tk.BgContainer).Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, icon).FontSize(16).TextColor(tone).Shrink(0)
			if step.ID != "" {
				mui.Text(c, step.ID).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			}
			mui.Text(c, step.Content).FontSize(fontLabel).TextColor(tk.Text).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			if len(step.BriefRefs) > 0 {
				mui.Text(c, "契约 "+strings.Join(step.BriefRefs, " · ")).
					FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			}
			if hasDetail {
				label := "展开证据"
				if open {
					label = "收起"
				}
				if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
					if u.boardStepOpen == nil {
						u.boardStepOpen = map[string]bool{}
					}
					u.boardStepOpen[key] = !open
				}
			}
		})
		if open {
			mui.Box(c).Height(1).Background(tk.BorderSecondary)
			if step.Acceptance != "" {
				mui.Row(c).Gap(spaceLG).Children(func() {
					mui.Text(c, "验收").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
					mui.Text(c, step.Acceptance).FontSize(fontCaption).LineHeight(1.5).
						TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
				})
			}
			if step.Evidence != "" {
				mui.Row(c).Gap(spaceLG).Children(func() {
					mui.Text(c, "证据").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
					mui.Text(c, step.Evidence).FontSize(fontCaption).LineHeight(1.5).
						TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
				})
			}
		}
	})
}

// botBoardSubagents 扫会话工具卡里的 subagent 调用,列成行(状态/档案/摘要)。
func (u *UI) botBoardSubagents(c *mui.Context, tk *theme.Tokens, s *app.Session) {
	type card struct{ d subagentDetails }
	var cards []card
	for _, m := range s.Messages {
		for _, tc := range m.Tools {
			if tc.Name != "subagent" {
				continue
			}
			if d, ok := parseSubagentDetails(tc.Details); ok {
				cards = append(cards, card{d})
			}
		}
	}
	if len(cards) == 0 {
		return
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, "子代理").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
		for _, cd := range cards {
			d := cd.d.Subagent
			line := d.Agent + " · " + d.Description
			if d.Status != "" {
				line += " · " + d.Status
			}
			if d.ToolCalls > 0 {
				line += fmt.Sprintf(" · %d 工具", d.ToolCalls)
			}
			mui.Text(c, line).FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
		}
	})
}
