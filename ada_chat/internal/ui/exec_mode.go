package ui

import (
	"fmt"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// execModeToggle 是对话页的详细/静默切换(输入框工具行内,不弹窗)。
// 每会话记住;执行中切换立即改变正在跑那一轮的呈现。
func (u *UI) execModeToggle(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil || s.TaskID != 0 {
		return
	}
	idx := 0
	if u.App.EffectiveExecMode(s) == app.ExecModeQuiet {
		idx = 1
	}
	tabs := components.Tabs(c, &idx, components.TabsSegmented, "详细", "静默")
	tabs.List.Label("执行模式")
	want := app.ExecModeDetail
	if idx == 1 {
		want = app.ExecModeQuiet
	}
	if want != u.App.EffectiveExecMode(s) {
		_ = u.App.SetSessionExecMode(s.ID, want)
		c.Invalidate()
	}
}

// quietTurn 判断这一轮现在是否按静默呈现:发送时快照为静默,或会话
// 当前模式为静默(执行中切到静默也收起过程;切回详细则展开)。
func (u *UI) quietTurn(s *app.Session, m *app.Message) bool {
	if m == nil {
		return false
	}
	if m.Streaming {
		return u.App.EffectiveExecMode(s) == app.ExecModeQuiet
	}
	return m.ExecMode == app.ExecModeQuiet
}

// quietAssistant 画静默轮次:应答 + 状态行(执行中)/完成报告(结束后),
// 过程可展开回看;ask/审批/强纠正冒泡不吞。
func (u *UI) quietAssistant(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message, view messageView) {
	if ack := strings.TrimSpace(m.Ack); ack != "" {
		mui.Text(c, ack).FontSize(14).LineHeight(1.55).TextColor(tk.Text)
	}
	u.quietBubbleEvents(c, tk, s, m)
	if m.Streaming {
		u.quietStatusRow(c, tk, s, m)
	} else if m.Report != nil {
		u.execReportCard(c, tk, m)
	} else {
		u.finalText(c, m)
	}
	// 过程回看:与详细模式同一套折叠行,点开看工具/思考全过程。
	if !m.Streaming && (hasCollapsibleProcess(m) || len(m.Tools) > 0) {
		u.processSummary(c, tk, m)
		if u.processOpen[m.ID] {
			u.processBody(c, tk, m, view)
			if !m.Streaming {
				u.finalText(c, m)
			}
		}
	}
	if m.Retry != nil {
		u.retryStatus(c, m.Retry)
	}
}

// quietStatusRow 是静默执行中的状态行:执行中/已用时/当前步/工具数。
func (u *UI) quietStatusRow(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	elapsed := time.Since(m.At)
	if m.At.IsZero() {
		elapsed = 0
	}
	step := quietCurrentStep(s, m)
	label := fmt.Sprintf("后台执行中 · 已用时 %s · %d 个工具", formatElapsed(elapsed), len(m.Tools))
	if step != "" {
		label += " · 当前：" + step
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(spaceSM, space10).
		Radius(tk.BorderRadiusSM).Background(tk.PrimaryFillQuaternary).Children(func() {
		kit.Spin(c, feedback.SpinProps{CustomSize: 12}, nil).AlignSelf(mui.Center)
		mui.Text(c, label).FontSize(fontCaption).TextColor(tk.TextSecondary).
			SingleLine().Grow(1).Basis(0).MinWidth(0)
	})
}

func quietCurrentStep(s *app.Session, m *app.Message) string {
	if s != nil && s.Todo != nil {
		for _, step := range s.Todo.Steps {
			if step.Status == "in_progress" {
				return app.Clip(step.Content, 48)
			}
		}
	}
	for i := len(m.Tools) - 1; i >= 0; i-- {
		if m.Tools[i].State == app.ToolRunning {
			return m.Tools[i].Name
		}
	}
	if n := len(m.Tools); n > 0 {
		return m.Tools[n-1].Name
	}
	return "思考中"
}

// quietBubbleEvents 把必须用户知道的事冒泡到静默状态行上方:
// 待回答提问、待审批、最近一次监听强纠正。静默不吞关键事件。
func (u *UI) quietBubbleEvents(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	var lines []string
	for _, q := range u.App.Questions {
		if q.Turn == m.ID && len(q.Items) > 0 {
			lines = append(lines, "需要你回答："+app.Clip(q.Items[0].Question, 80))
		}
	}
	for _, ap := range u.App.Approvals {
		if ap.Turn == m.ID {
			lines = append(lines, "等待审批："+app.Clip(ap.Op+" "+ap.Target, 80))
		}
	}
	if s != nil {
		for i := len(s.WatchEvents) - 1; i >= 0; i-- {
			ev := s.WatchEvents[i]
			if ev.Level == "correct" && !ev.At.Before(m.At) {
				lines = append(lines, "监听强纠正："+app.Clip(ev.Text, 100))
				break
			}
		}
	}
	for _, line := range lines {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(spaceSM, space10).
			Radius(tk.BorderRadiusSM).Background(tk.WarningBg).Children(func() {
			mui.Icon(c, lucide.CircleAlert()).FontSize(13).TextColor(tk.Warning).Shrink(0)
			mui.Text(c, line).FontSize(fontCaption).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0)
		})
	}
}

// execReportCard 画静默完成报告:结论/改动/验证/未完成四段。
func (u *UI) execReportCard(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	r := m.Report
	if r == nil {
		return
	}
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).FillWidth().Background(tk.PrimaryFillQuaternary)
	card.Children(func() {
		mui.Column(c).Padding(spaceLG, space10, space10, space10).Gap(spaceMD).Children(func() {
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Icon(c, lucide.ListChecks()).FontSize(14).TextColor(tk.PrimaryText)
				kit.Text(c, "完成报告", display.TextProps{Strong: true, FontSize: 13})
				if m.Elapsed > 0 {
					kit.Text(c, "用时 "+formatElapsed(m.Elapsed), display.TextProps{
						Type: display.TextSecondary, FontSize: fontCaption,
					})
				}
			})
			reportSection(c, tk, "结论", []string{r.Conclusion})
			reportSection(c, tk, "改动", r.Changes)
			reportSection(c, tk, "验证", r.Validation)
			reportSection(c, tk, "未完成", r.Unfinished)
		})
	})
}

func reportSection(c *mui.Context, tk *theme.Tokens, title string, items []string) {
	var kept []string
	for _, it := range items {
		if strings.TrimSpace(it) != "" {
			kept = append(kept, it)
		}
	}
	if len(kept) == 0 {
		return
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Text(c, title).FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary)
		for _, it := range kept {
			if title == "结论" {
				markdownView(c, it, markdown.MarkdownProps{Variant: markdown.Chat})
			} else {
				mui.Text(c, "· "+it).FontSize(13).LineHeight(1.5).TextColor(tk.Text)
			}
		}
	})
}
