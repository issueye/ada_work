package ui

// 后台执行弹窗:机器人模式状态行点开的单层弹窗,看这一轮后台在干什么。
// 只记来源(session/turn),每帧从 App 读最新快照,执行中实时刷新;
// 完成后同一弹窗转汇报摘要,不再开第二层。查看子会话时先关本弹窗
// 再开抽屉,弹窗深度始终 ≤1。

import (
	"fmt"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// bgRecentTools 是弹窗工具流水最多展示的条数:最近的在下面,更早的
// 在对话过程回看里看全量。
const bgRecentTools = 8

func (u *UI) openBgExec(s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	u.bgSessionID, u.bgTurn = s.ID, m.ID
	u.bgUp = true
}

// bgExecNow 返回弹窗这一刻的会话与轮次;已被删除时返回 nil。
func (u *UI) bgExecNow() (*app.Session, *app.Message) {
	for _, s := range u.App.Sessions {
		if s.ID != u.bgSessionID {
			continue
		}
		for _, m := range s.Messages {
			if m.ID == u.bgTurn {
				return s, m
			}
		}
		return s, nil
	}
	return nil, nil
}

func (u *UI) bgExecDialog(c *mui.Context) {
	if !u.bgUp {
		return
	}
	tk := theme.TokensOf(c)
	s, m := u.bgExecNow()
	if s == nil || m == nil {
		u.bgUp = false
		return
	}
	// 左右两栏:左契约/计划(完成后为汇报),右工具流水/子任务/运行记录;
	// 窗口窄于 980 时弹窗收窄并纵向堆叠,避免两栏挤叠。
	winW, _ := c.Size()
	twoCol := winW >= 980
	width := float32(560)
	if twoCol {
		width = 880
	}
	left := func() {
		if m.Streaming {
			reportSection(c, tk, "任务契约", briefLines(m.Brief))
			u.bgExecPlan(c, tk, s)
		} else {
			u.bgExecReport(c, tk, m)
		}
	}
	right := func() {
		u.bgExecTools(c, tk, m)
		if cost := u.bgExecCost(s, m); cost != "" {
			reportSection(c, tk, "本轮成本", []string{cost})
		}
		reportSection(c, tk, "子任务任务图", app.TaskGraphLines(app.TaskGraph(m)))
		u.bgExecSubagents(c, tk, s, m)
		u.bgExecRunState(c, tk, s, m)
	}
	// 高度固定为窗体 80%(kit.ModalTall):顶部元信息与底部按钮固定,
	// 中间左右两栏各自滚动;窄窗堆叠为单列滚动。
	kit.ModalTall(c, &u.bgUp, feedback.ModalProps{
		Title: "后台执行", Width: width, NoFooter: true,
	}, func() {
		mui.Column(c).Gap(spaceLG).Grow(1).Basis(0).MinHeight(0).Children(func() {
			u.bgExecMeta(c, tk, s, m)
			if twoCol {
				mui.Row(c).Gap(spaceXL).AlignItems(mui.Stretch).
					Grow(1).Basis(0).MinHeight(0).Children(func() {
					mui.Scroll(c).Width(320).Shrink(0).MinWidth(0).Children(func() {
						mui.Column(c).Gap(spaceLG).Padding(0, spaceMD, 0, 0).Children(left)
					})
					mui.Box(c).Width(1).Shrink(0).Background(tk.BorderSecondary)
					mui.Scroll(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						mui.Column(c).Gap(spaceLG).Padding(0, spaceMD, 0, 0).Children(right)
					})
				})
			} else {
				mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
					mui.Column(c).Gap(spaceLG).Padding(0, spaceMD, 0, 0).Children(func() {
						left()
						right()
					})
				})
			}
			mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Justify(mui.End).Children(func() {
				if m.Streaming {
					stop := kit.Button(c, "停止本轮", action.ButtonProps{Size: theme.Small})
					stop.Radius(6)
					if stop.Clicked() && u.App.StopTurn() {
						feedback.ShowToast(c, feedback.ToastProps{
							Title: "已停止本轮", Type: feedback.ToastInfo,
						})
						c.Invalidate()
					}
				}
				closeBtn := kit.Button(c, "关闭", action.ButtonProps{Size: theme.Small})
				closeBtn.Radius(6)
				if closeBtn.Clicked() {
					u.bgUp = false
					c.Invalidate()
				}
			})
		})
	})
}

// bgExecCost 是弹窗「本轮成本」冻结值:已收尾认汇报落盘成本/
// 本轮快照,回看旧轮次不串下一轮用量;执行中才读实时用量。
func (u *UI) bgExecCost(s *app.Session, m *app.Message) string {
	if m.Report != nil && m.Report.Cost != "" {
		return m.Report.Cost
	}
	if frozen := u.App.TurnCostLine(m); frozen != "" {
		return frozen
	}
	if m.Streaming {
		return u.App.CostLine(s)
	}
	return ""
}

// bgExecMeta 是弹窗顶部一行元信息:状态/已用时/思考占比/工具数/当前步。
func (u *UI) bgExecMeta(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	elapsed := m.Elapsed
	if m.Streaming && !m.At.IsZero() {
		elapsed = time.Since(m.At)
	}
	parts := []string{"已完成"}
	if m.Streaming {
		parts[0] = "执行中"
	} else if m.Failed {
		parts[0] = "已中断"
	}
	if elapsed > 0 {
		parts = append(parts, "已用时 "+formatElapsed(elapsed))
	}
	if m.ReasoningElapsed > 0 && elapsed > 0 {
		pct := int(m.ReasoningElapsed * 100 / elapsed)
		if pct > 100 {
			pct = 100
		}
		parts = append(parts, fmt.Sprintf("思考约 %s（%d%%）", formatElapsed(m.ReasoningElapsed), pct))
	}
	parts = append(parts, fmt.Sprintf("%d 个工具", len(m.Tools)))
	if m.Streaming {
		if step := robotCurrentStep(s, m); step != "" {
			parts = append(parts, "当前："+step)
		}
	}
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		dot := tk.TextTertiary
		if m.Streaming {
			dot = tk.Primary
		} else if m.Failed {
			dot = tk.Error
		}
		mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
		mui.Text(c, strings.Join(parts, " · ")).FontSize(fontCaption).
			TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
	})
}

// bgExecPlan 展示 plan 进度:每步一行,状态用文字不用色块。
func (u *UI) bgExecPlan(c *mui.Context, tk *theme.Tokens, s *app.Session) {
	if s.Todo == nil || len(s.Todo.Steps) == 0 {
		return
	}
	done, total := s.Todo.Counts()
	mui.Column(c).Gap(spaceSM).Children(func() {
		title := fmt.Sprintf("计划 %d/%d", done, total)
		if t := strings.TrimSpace(s.Todo.Title); t != "" {
			title += " · " + app.Clip(t, 48)
		}
		mui.Text(c, title).FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
		for _, step := range s.Todo.Steps {
			label, color := "待处理", tk.TextTertiary
			switch step.Status {
			case "completed":
				label, color = "已完成", tk.TextTertiary
			case "in_progress":
				label, color = "进行中", tk.Primary
			case "blocked":
				label, color = "阻塞", tk.Error
			}
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(color)
				mui.Text(c, app.Clip(planStepLabel(step), 72)).FontSize(13).
					TextColor(tk.Text).SingleLine().Grow(1).Basis(0).MinWidth(0)
				mui.Text(c, label).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			})
		}
	})
}

// bgExecTools 是最近工具流水:名称+参数摘要+状态,发丝线分隔。
func (u *UI) bgExecTools(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	if len(m.Tools) == 0 {
		mui.Text(c, "还在思考，尚未调用工具。").FontSize(13).TextColor(tk.TextSecondary)
		return
	}
	start := 0
	if len(m.Tools) > bgRecentTools {
		start = len(m.Tools) - bgRecentTools
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, fmt.Sprintf("最近工具（共 %d）", len(m.Tools))).
			FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
		for _, call := range m.Tools[start:] {
			if call == nil {
				continue
			}
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Text(c, call.Name).FontSize(12).FontWeight(500).
					TextColor(tk.TextSecondary).Shrink(0)
				if param := toolParamLine(call); param != "" {
					mui.Text(c, param).FontSize(fontCaption).TextColor(tk.TextTertiary).
						SingleLine().Grow(1).Shrink(1).Basis(0).MinWidth(0)
				} else {
					mui.Spacer(c)
				}
				toolStatus(c, tk, call)
				if took := toolTook(call); took != "" {
					mui.Text(c, took).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
				}
			})
		}
	})
}

// bgExecSubagents 列子任务:运行中/已完成与时长,可查看子会话
// (先关本弹窗再开抽屉,深度 ≤1)。
func (u *UI) bgExecSubagents(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	type sub struct {
		call *app.ToolCall
		d    subagentDetails
	}
	var subs []sub
	for _, call := range m.Tools {
		if call == nil || call.Name != "subagent" {
			continue
		}
		d, _ := parseSubagentDetails(call.Details)
		subs = append(subs, sub{call, d})
	}
	if len(subs) == 0 {
		return
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, fmt.Sprintf("子任务（%d）", len(subs))).
			FontSize(fontCaption).FontWeight(600).TextColor(tk.TextSecondary)
		for _, it := range subs {
			label := "子任务"
			if desc := strings.TrimSpace(it.d.Subagent.Description); desc != "" {
				label = app.Clip(desc, 40)
			} else if ag := strings.TrimSpace(it.d.Subagent.Agent); ag != "" {
				label = ag + " 子任务"
			}
			status := subagentStatusText(it.d)
			if it.call.State == app.ToolRunning && !subagentRunning(it.d) {
				status = "运行中"
			}
			if el := subagentElapsed(it.d); el != "" {
				status += " · " + el
			}
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				dot := tk.TextTertiary
				if it.call.State == app.ToolRunning {
					dot = tk.Primary
				} else if it.call.State == app.ToolFailed {
					dot = tk.Error
				}
				mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
				mui.Text(c, label).FontSize(13).TextColor(tk.Text).
					SingleLine().Grow(1).Basis(0).MinWidth(0)
				mui.Text(c, status).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
				if _, ok := parseSubagentDetails(it.call.Details); ok {
					btn := kit.Button(c, "查看子会话", action.ButtonProps{Size: theme.Small})
					btn.Radius(6)
					if btn.Clicked() {
						u.bgUp = false
						u.openSubagent(s.ID, m.ID, it.call.ID, it.d)
						c.Invalidate()
					}
				}
			})
		}
	})
}

// bgExecReport 是完成后的汇报摘要:与对话区汇报卡同口径
// (含批 3 插件 Extra 段,判定段之后、恒标来源)。
func (u *UI) bgExecReport(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	if m.Report != nil {
		r := m.Report
		mui.Column(c).Gap(spaceMD).Children(func() {
			reportSection(c, tk, "结论", []string{r.Conclusion})
			reportSection(c, tk, "契约核对", briefCheckLines(r))
			reportSection(c, tk, "改动", changeLines(r))
			reportSection(c, tk, "产物", r.Artifacts)
			reportSection(c, tk, "验证", r.Validation)
			reportSection(c, tk, "未完成", r.Unfinished)
			reportSection(c, tk, "风险", r.Risks)
			for _, sec := range extraReportSections(r) {
				reportSection(c, tk, sec.title, sec.lines)
			}
		})
		return
	}
	if text := strings.TrimSpace(m.Text); text != "" {
		mui.Text(c, app.Clip(text, 600)).FontSize(13).LineHeight(1.55).TextColor(tk.Text)
		return
	}
	mui.Text(c, "本轮没有汇报内容。").FontSize(13).TextColor(tk.TextSecondary)
}

// planStepLabel plan 步一行:内容+契约条目引用,核对链路可见。
func planStepLabel(step app.TodoStep) string {
	if len(step.BriefRefs) == 0 {
		return step.Content
	}
	return step.Content + "（契约 " + strings.Join(step.BriefRefs, ",") + "）"
}
