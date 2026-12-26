package ui

// 通知 toast:agent 通过 RPC 扩展 `_ada/notify` 发起,展示后从队列丢掉。
// 提问弹窗已交给 ada_t 插件(chat-ask),这里只留单向通知。

import (
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// flushNotices 把待展示的通知变成 toast;每条只弹一次。
// 家目录迁移提示也在这里消费:它同样只该打扰用户一次。
func (u *UI) flushNotices(c *mui.Context) {
	// 后台任务收件箱（批 C）：每帧尝试合并汇报。无待汇报条目时
	// 直接返回不通知；忙碌/静默/合并窗口内只攒不弹。
	u.App.FlushInbox()
	if msg := u.App.TakeHomeNotice(); msg != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: "数据已搬进家目录", Description: msg, Type: feedback.ToastInfo})
	}
	if msg := u.App.TakeLegacyNotice(); msg != "" {
		feedback.ShowToast(c, feedback.ToastProps{Title: "旧项目组数据已丢弃", Description: msg, Type: feedback.ToastWarning})
	}
	if msg := u.App.TakeReconcileNotice(); msg != "" {
		// 启动跨存储对账修复明示（重构 2）:孤儿物化/汇报恢复/workbench
		// 重建都说清,不静默修复。详情同时在日志与会话恢复提示里。
		feedback.ShowToast(c, feedback.ToastProps{Title: "启动对账已修复状态", Description: msg, Type: feedback.ToastWarning})
	}
	if len(u.App.Notices) == 0 {
		return
	}
	notices := append([]app.Notice(nil), u.App.Notices...)
	for _, n := range notices {
		typ := feedback.ToastInfo
		switch n.Level {
		case "success":
			typ = feedback.ToastSuccess
		case "warning":
			typ = feedback.ToastWarning
		case "error":
			typ = feedback.ToastError
		}
		title := n.Title
		if title == "" {
			title = "通知"
		}
		feedback.ShowToast(c, feedback.ToastProps{Title: title, Description: n.Text, Type: typ})
		u.App.DropNotice(n.ID)
	}
}
