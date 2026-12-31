package ui

// 通知 toast:agent 通过 RPC 扩展 `_ada/notify` 发起,展示后从队列丢掉。
// 提问弹窗已交给 ada_tsx 插件(ask-helper),这里只留单向通知。

import (
	"strconv"
	"time"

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
	u.flushSlowPluginNotices(c)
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

// flushSlowPluginNotices 明示慢插件(批5 流畅预算):界面一轮
// 同步 JS 超 50ms 软预算即记录,toast 每插件至多每分钟一条、
// 只报新增计数;不打断插件、不停轮,硬上限到期才降级该组件。
func (u *UI) flushSlowPluginNotices(c *hostui.Context) {
	if u.Plugins == nil {
		return
	}
	now := c.Now()
	for _, sp := range u.Plugins.SlowPlugins() {
		if u.slowToastAt == nil {
			u.slowToastAt = map[string]time.Time{}
			u.slowToastCount = map[string]int{}
		}
		if sp.Count <= u.slowToastCount[sp.ID] {
			continue
		}
		if last, ok := u.slowToastAt[sp.ID]; ok && now.Sub(last) < time.Minute {
			continue
		}
		u.slowToastAt[sp.ID] = now
		u.slowToastCount[sp.ID] = sp.Count
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "插件界面较慢:" + sp.ID,
			Description: "一轮同步执行已超 50ms 流畅预算(最近约 " +
				strconv.FormatInt(sp.Elapsed.Milliseconds(), 10) +
				"ms,累计 " + strconv.Itoa(sp.Count) +
				" 次)。已明示不打断;持续卡顿可在插件列表停用它。",
			Type: hostui.ToastWarning,
		})
	}
}
