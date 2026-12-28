package ui

// 断点恢复提示（批 B）：被中断的一轮在会话内原地展示恢复入口，
// 数据来自 Run 事件日志重放（Message.Recovery 快照 + RunStateFor），
// 与后台执行弹窗同一事件源。不可恢复明示原因，会话不丢。

import (
	"ada_chat/internal/app"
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
