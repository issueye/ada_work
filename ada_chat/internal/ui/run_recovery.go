package ui

// 断点恢复提示（批 B）：被中断的一轮在会话内原地展示恢复入口，
// 数据来自 Run 事件日志重放（Message.Recovery 快照 + RunStateFor），
// 与后台执行弹窗同一事件源。不可恢复明示原因，会话不丢。

import (
	"fmt"
	"strings"

	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// runStatusLabel 是 Run 状态的人话标签（弹窗与恢复提示共用）。
func runStatusLabel(status string) string {
	switch status {
	case app.RunRunning:
		return "执行中"
	case app.RunDone:
		return "已完成"
	case app.RunFailed:
		return "已失败"
	case app.RunStopped:
		return "已停止"
	case app.RunInterrupted:
		return "已中断，可恢复"
	case app.RunRecovered:
		return "已恢复续跑"
	case app.RunDismissed:
		return "已关闭恢复提示"
	}
	return status
}

// continueMainButton 画统一继续的主按钮（中性实心，强调色只绑
// 小信号）：点击走 ExecuteContinue 分发选中层；成功回调 onDone
// （弹窗里关弹窗），失败 toast 明示原因不静默。
func (u *UI) continueMainButton(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message, plan app.ContinuePlan, onDone func()) {
	btn := kit.Button(c, plan.Label, action.ButtonProps{Variant: action.Primary, Size: theme.Small})
	bg := tk.BgSolid
	if btn.Hovered() {
		bg = tk.BgSolidHover
	}
	btn.Background(bg).TextColor(tk.BgContainer).Border(1, bg).Radius(6)
	if btn.Clicked() {
		if err := u.App.ExecuteContinue(s.ID, m.ID); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "无法继续", Description: err.Error(), Type: feedback.ToastInfo,
			})
		} else if onDone != nil {
			onDone()
		}
		c.Invalidate()
	}
}

// continueBanner 在一轮下方画统一继续行：副文案明示选中层语义，
// 一个主按钮执行，关闭按钮只摘提示。生成中无入口；本会话忙碌
// 时只留副文案与关闭（先等本轮结束，不排队假装已继续）；
// 不可恢复无降级时只有原因与「知道了」，不给假按钮。
func (u *UI) continueBanner(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	plan := u.App.ContinuePlanFor(s, m)
	if plan.Kind == app.ContinueNone {
		return
	}
	mui.Column(c).Gap(spaceSM).PaddingY(spaceSM).Children(func() {
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Start).Children(func() {
			dot := tk.TextTertiary
			switch {
			case plan.Kind == app.ContinueBlocked:
				dot = tk.Error
			case plan.Degraded || plan.Kind == app.ContinueRecover:
				dot = tk.Warning
			}
			mui.Box(c).PaddingY(5).Shrink(0).Children(func() {
				mui.Box(c).Size(6, 6).Radius(3).Background(dot)
			})
			mui.Text(c, plan.Detail).FontSize(fontCaption).
				TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
			if plan.Label != "" && !u.App.Busy() {
				u.continueMainButton(c, tk, s, m, plan, nil)
			}
			if plan.DismissLabel != "" {
				dismiss := kit.Button(c, plan.DismissLabel, action.ButtonProps{Size: theme.Small})
				dismiss.Radius(6)
				if dismiss.Clicked() {
					u.App.DismissContinue(s.ID, m.ID)
					c.Invalidate()
				}
			}
		})
	})
}

// bgExecContinue 是后台执行弹窗里的统一继续行：与会话内同一
// ContinuePlan 同一主按钮，执行成功关弹窗回会话看新一轮；
// 无可继续/忙碌/不可恢复无降级时不画（原因在运行记录段与
// 会话内副文案明示）。弹窗深度仍 ≤1。
func (u *UI) bgExecContinue(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	plan := u.App.ContinuePlanFor(s, m)
	if plan.Label == "" || u.App.Busy() {
		return
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Start).Children(func() {
		u.continueMainButton(c, tk, s, m, plan, func() { u.bgUp = false })
		mui.Text(c, plan.Detail).FontSize(fontCaption).TextColor(tk.TextTertiary).
			Grow(1).Basis(0).MinWidth(0)
	})
}

// bgExecRunState 是后台执行弹窗里的运行记录段：直接读 Run 事件
// 日志重放状态，与会话内统一继续同一事件源（批 B）；继续按钮
// 由 bgExecContinue 同一 ContinuePlan 给出，不在此另设入口。
func (u *UI) bgExecRunState(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	st, ok := u.App.RunStateFor(s.ID, m.ID)
	if !ok {
		return
	}
	lines := []string{"状态：" + runStatusLabel(st.Status)}
	if st.Checkpoints > 0 {
		line := fmt.Sprintf("已保存 %d 个恢复点", st.Checkpoints)
		if st.LastStep != "" {
			line += "，最近完成：" + app.Clip(st.LastStep, 60)
		}
		lines = append(lines, line)
	}
	if len(st.CompletedWrites) > 0 {
		// 人话摘要:只报笔数与涉及文件,不露幂等键原文。
		seen := map[string]bool{}
		var files []string
		for _, w := range st.CompletedWrites {
			for _, f := range w.Files {
				if !seen[f] {
					seen[f] = true
					files = append(files, f)
				}
			}
		}
		line := fmt.Sprintf("已完成写入 %d 笔，恢复时跳过不重复", len(st.CompletedWrites))
		if len(files) > 0 {
			line += "（" + app.Clip(strings.Join(files, "、"), 120) + "）"
		}
		lines = append(lines, line)
	}
	if len(st.UnknownWrites) > 0 {
		lines = append(lines, "有写入工具中断未等到结果，是否落盘未知，恢复时先核对现状")
	}
	for _, d := range st.Decisions {
		lines = append(lines, "决定："+d)
	}
	for _, art := range st.Artifacts {
		lines = append(lines, "产物："+art)
	}
	if st.Status == app.RunInterrupted && m.Recovery != nil && m.Recovery.State == "unrecoverable" {
		lines = append(lines, "不可恢复："+m.Recovery.Reason)
	}
	reportSection(c, tk, "运行记录", lines)
}
