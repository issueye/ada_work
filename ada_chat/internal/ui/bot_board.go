package ui

// 单机器人看板(批 M):一个机器人的全部直聊会话一张页——plan 四列、监听
// 事件流、工具健康、subagent 卡片与用量,数据直读 App 状态(见 app.BotBoard)。
// 这是 ada 与常规 agent 的差异点落点:机器人有人格家目录、有监听陪跑、
// 有看板可见,而不是聊天框+黑盒循环。整页仿协作页,弹窗深度 0。

import (
	"fmt"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// openBotBoard 打开某机器人的看板页;与协作页同占主区,互斥。
func (u *UI) openBotBoard(botID int) {
	if u.App.BotByID(botID) == nil {
		return
	}
	u.boardBotID = botID
	u.boardPage = true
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

var boardColumns = []struct{ status, label string }{
	{"pending", "待办"}, {"in_progress", "进行"}, {"blocked", "阻塞"}, {"completed", "完成"},
}

// botBoardPageView 画看板整页;宽窗 plan 四列横排,窄窗纵向堆叠不挤叠。
func (u *UI) botBoardPageView(c *mui.Context, tk *theme.Tokens) {
	bot := u.App.BotByID(u.boardBotID)
	if bot == nil {
		u.boardPage = false
		u.chatPanel(c)
		return
	}
	board := u.App.BotBoard(bot.ID)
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
		mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			mui.Column(c).Gap(space2XL).Padding(space2XL).Children(func() {
				if len(board) == 0 {
					emptyState(c, emptyStateProps{
						Icon: lucide.ListTodo(), Title: "还没有会话",
						Description: "和这个机器人开始对话后,计划、监听事件与工具健康会出现在这里。",
					})
					return
				}
				for _, bs := range board {
					u.botBoardSession(c, tk, bs)
				}
			})
		})
	})
}

// botBoardSession 是一个会话的看板卡:标题行(状态/工具健康/用量/steer 入口)
// + plan 四列 + subagent 卡片 + 监听事件流。
func (u *UI) botBoardSession(c *mui.Context, tk *theme.Tokens, bs app.BotBoardSession) {
	s := bs.Session
	mui.Column(c).Gap(spaceXL).Padding(space20).Radius(radiusCard).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			title := s.Title
			if title == "" {
				title = "会话 #" + strconv.Itoa(s.ID)
			}
			mui.Text(c, title).FontSize(fontLabel).FontWeight(600).TextColor(tk.Text).SingleLine()
			if bs.Running {
				kit.Tag(c, "运行中", display.TagProps{Variant: display.TagOutlined, Size: theme.Small, Round: true})
			}
			mui.Spacer(c)
			if kit.Button(c, "打开会话", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.boardPage = false
				u.App.SelectSession(s.ID)
			}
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
		})
		// 工具健康 + 用量一行元信息。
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
		// 批 S 思考占比:供应商没报 reasoning_tokens 时不显示,不假装 0%。
		if pct, ok := app.ReasoningShare(s.Usage); ok {
			meta += fmt.Sprintf(" · 思考占输出 %d%%", pct)
		}
		mui.Text(c, meta).FontSize(fontCaption).TextColor(tk.TextSecondary)
		if u.boardSteerSession == s.ID {
			u.botBoardSteerRow(c, tk, s)
		}
		if s.Todo != nil && len(s.Todo.Steps) > 0 {
			u.botBoardPlan(c, tk, s.Todo)
		}
		u.botBoardSubagents(c, tk, s)
		// 监听区常驻:空态明示「监听开着,暂无干预」,不让用户以为没装。
		mui.Column(c).Gap(spaceSM).Children(func() {
			mui.Text(c, "监听事件").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
			if len(bs.WatchEvents) == 0 {
				mui.Text(c, "监听开着,暂无干预").FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
			for i, ev := range bs.WatchEvents {
				if i >= 5 {
					break
				}
				src := ev.Source
				if src == "" {
					src = "慢路"
				}
				mui.Text(c, ev.At.Format("15:04")+" · "+ev.Level+" · "+src+" · "+ev.Text).
					FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
			}
		})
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

// botBoardPlan 画 plan 四列;窗口窄于 900 时纵向堆叠,避免四列挤叠。
func (u *UI) botBoardPlan(c *mui.Context, tk *theme.Tokens, todo *app.Todo) {
	width, _ := c.Size()
	byStatus := map[string][]app.TodoStep{}
	for _, step := range todo.Steps {
		byStatus[step.Status] = append(byStatus[step.Status], step)
	}
	col := func(status, label string, grow bool) {
		column := mui.Column(c).Gap(spaceMD).MinWidth(0)
		if grow {
			column = column.Grow(1).Basis(0)
		}
		column.Children(func() {
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, label).FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
				mui.Text(c, strconv.Itoa(len(byStatus[status]))).FontSize(fontCaption).TextColor(tk.TextTertiary)
			})
			for _, step := range byStatus[status] {
				u.botBoardStepCard(c, tk, step)
			}
		})
	}
	if width < 900 {
		mui.Column(c).Gap(spaceXL).Children(func() {
			for _, bc := range boardColumns {
				if len(byStatus[bc.status]) > 0 {
					col(bc.status, bc.label, false)
				}
			}
		})
		return
	}
	mui.Row(c).Gap(spaceXL).AlignItems(mui.Stretch).Children(func() {
		for _, bc := range boardColumns {
			col(bc.status, bc.label, true)
		}
	})
}

// botBoardStepCard 是一步的卡片:内容 + 验收/证据(有才显示)。
func (u *UI) botBoardStepCard(c *mui.Context, tk *theme.Tokens, step app.TodoStep) {
	mui.Column(c).Gap(spaceSM).Padding(spaceXL).Radius(radiusControl).
		Background(tk.PrimaryFillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
		mui.Text(c, step.Content).FontSize(fontLabel).LineHeight(1.5).TextColor(tk.Text)
		if step.Acceptance != "" {
			mui.Text(c, "验收: "+step.Acceptance).FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
		}
		if step.Evidence != "" {
			mui.Text(c, "证据: "+step.Evidence).FontSize(fontCaption).LineHeight(1.5).TextColor(tk.TextSecondary)
		}
	})
}

// botBoardSubagents 扫会话工具卡里的 subagent 调用,列成卡片(状态/档案/摘要)。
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
