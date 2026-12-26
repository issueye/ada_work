package ui

// 断点恢复提示（批 B）：被中断的一轮在会话内原地展示恢复入口，
// 数据来自 Run 事件日志重放（Message.Recovery 快照 + RunStateFor），
// 与后台执行弹窗同一事件源。不可恢复明示原因，会话不丢。

import (
	"fmt"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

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

// recoveryLine 拼恢复提示一行：断点位置 + 已完成量 + 写入跳过口径。
func recoveryLine(rec *app.RunRecovery) string {
	if rec == nil {
		return ""
	}
	if rec.State == "unrecoverable" {
		return "本轮无法一键恢复：" + rec.Reason
	}
	parts := []string{"本轮中断，已停在最近恢复点"}
	if rec.PlanTotal > 0 {
		parts = append(parts, fmt.Sprintf("计划 %d/%d", rec.PlanDone, rec.PlanTotal))
	}
	if rec.ToolsDone > 0 {
		parts = append(parts, fmt.Sprintf("已完成 %d 个工具", rec.ToolsDone))
	}
	if rec.WritesDone > 0 {
		parts = append(parts, fmt.Sprintf("%d 笔写入已完成，恢复时跳过不重复", rec.WritesDone))
	}
	if rec.UnknownWrite {
		parts = append(parts, "有写入结果未知，恢复时先核对现状")
	}
	// 最近完成步在弹窗运行记录里看，提示行保持一行可读。
	return strings.Join(parts, " · ")
}

// runRecoveryBanner 在被中断轮次下方画恢复提示行：一键恢复/不恢复，
// 不可恢复只展示原因与「知道了」。生成中不给恢复按钮（先停本轮）。
func (u *UI) runRecoveryBanner(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	if s == nil || m == nil || m.Recovery == nil || m.Streaming {
		return
	}
	rec := m.Recovery
	mui.Column(c).Gap(spaceSM).PaddingY(spaceSM).Children(func() {
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Start).Children(func() {
			dot := tk.Warning
			if rec.State == "unrecoverable" {
				dot = tk.Error
			}
			mui.Box(c).PaddingY(5).Shrink(0).Children(func() {
				mui.Box(c).Size(6, 6).Radius(3).Background(dot)
			})
			mui.Text(c, recoveryLine(rec)).FontSize(fontCaption).
				TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
			if rec.State == "recoverable" && !u.App.Busy() {
				btn := kit.Button(c, "一键恢复", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				bg := tk.BgSolid
				if btn.Hovered() {
					bg = tk.BgSolidHover
				}
				btn.Background(bg).TextColor(tk.BgContainer).Border(1, bg).Radius(6)
				if btn.Clicked() {
					if err := u.App.RecoverRun(s.ID, m.ID); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{
							Title: "恢复失败", Description: err.Error(), Type: feedback.ToastInfo,
						})
					}
					c.Invalidate()
				}
				dismiss := kit.Button(c, "不恢复", action.ButtonProps{Size: theme.Small})
				dismiss.Radius(6)
				if dismiss.Clicked() {
					u.App.DismissRunRecovery(s.ID, m.ID)
					c.Invalidate()
				}
			} else if rec.State == "unrecoverable" {
				dismiss := kit.Button(c, "知道了", action.ButtonProps{Size: theme.Small})
				dismiss.Radius(6)
				if dismiss.Clicked() {
					u.App.DismissRunRecovery(s.ID, m.ID)
					c.Invalidate()
				}
			}
		})
	})
}

// bgExecRunState 是后台执行弹窗里的运行记录段：直接读 Run 事件
// 日志重放状态，与会话内恢复提示同一事件源（批 B）。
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
	if st.Status == app.RunInterrupted && m.Recovery != nil &&
		m.Recovery.State == "recoverable" && !u.App.Busy() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			btn := kit.Button(c, "一键恢复", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
			bg := tk.BgSolid
			if btn.Hovered() {
				bg = tk.BgSolidHover
			}
			btn.Background(bg).TextColor(tk.BgContainer).Border(1, bg).Radius(6)
			if btn.Clicked() {
				u.bgUp = false
				if err := u.App.RecoverRun(s.ID, m.ID); err != nil {
					feedback.ShowToast(c, feedback.ToastProps{
						Title: "恢复失败", Description: err.Error(), Type: feedback.ToastInfo,
					})
				}
				c.Invalidate()
			}
			mui.Text(c, "从最近恢复点续跑，已完成写入跳过").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
	}
}
