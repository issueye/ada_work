package ui

// 通知 toast:agent 通过 RPC 扩展 `_ada/notify` 发起,展示后从队列丢掉。
// 提问弹窗已交给 ada_tsx 插件(ask-helper),这里只留单向通知。

import (
	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// flushNotices 把待展示的通知变成 toast;每条只弹一次。
// 家目录迁移提示也在这里消费:它同样只该打扰用户一次。
func (u *UI) flushNotices(c *hostui.Context) {
	// 后台任务收件箱（批 3）：每帧尝试 idle 唤醒消费轮。
	// 无唤醒类待消费时直接返回不通知；忙碌/静默/合并
	// 窗口/超频率上限只攒不弹。卡顿修复批 3：帧 wake
	// 走脏计数零扫描版，事件入口仍走 WakeMailboxConsumers。
	u.App.WakeMailboxConsumersFrame()
	if msg := u.App.TakeHomeNotice(); msg != "" {
		hostui.ShowToast(c, hostui.ToastProps{Title: "数据已搬进家目录", Description: msg, Type: hostui.ToastInfo})
	}
	if msg := u.App.TakeLegacyNotice(); msg != "" {
		hostui.ShowToast(c, hostui.ToastProps{Title: "旧项目组数据已丢弃", Description: msg, Type: hostui.ToastWarning})
	}
	if msg := u.App.TakeReconcileNotice(); msg != "" {
		// 启动跨存储对账修复明示（重构 2）:孤儿物化/汇报恢复/workbench
		// 重建都说清,不静默修复。详情同时在日志与会话恢复提示里。
		hostui.ShowToast(c, hostui.ToastProps{Title: "启动对账已修复状态", Description: msg, Type: hostui.ToastWarning})
	}
	if len(u.App.Notices) == 0 {
		return
	}
	notices := append([]app.Notice(nil), u.App.Notices...)
	for _, n := range notices {
		typ := hostui.ToastInfo
		switch n.Level {
		case "success":
			typ = hostui.ToastSuccess
		case "warning":
			typ = hostui.ToastWarning
		case "error":
			typ = hostui.ToastError
		}
		title := n.Title
		if title == "" {
			title = "通知"
		}
		hostui.ShowToast(c, hostui.ToastProps{Title: title, Description: n.Text, Type: typ})
		u.App.DropNotice(n.ID)
	}
}
