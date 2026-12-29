package ui

// 后台任务收件箱（批 C）：侧栏底部入口（未读计数）+ 单层弹窗。
// 弹窗里看里程碑条目、定位到任务/子会话/来源会话，并就地调
// 主动通知的频率/静默限制（可关闭、合并窗口、静默时段）。
// 去 AI 味口径：中性灰阶、发丝线、圆角 ≤6、零阴影、SVG 图标；
// 定位跳转先关本弹窗再开任务弹窗/整页，弹窗深度始终 ≤1。

import (
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"ada_chat/internal/app"
)

func (u *UI) inboxDialog(c *hostui.Context) {
	if u.inboxUp {
		u.inboxContentPush(c, theme.TokensOf(c.Beta()))
	}
	// 大弹窗口径:高度固定窗体 80%,说明/控制/关闭固定,条目区滚动。
	// 壳与内容真保留式(见 task_inbox_retained.go)。
	u.modalPush(c, "inbox", &u.inboxUp, modalSpec{
		Title: "任务收件箱", Width: 560, Tall: true, NoFooter: true,
	}, func() {
		br := u.inboxBridge()
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.inboxUp = false
		c.Invalidate()
	})
}

func (u *UI) saveInboxPrefs(c *hostui.Context) {
	_ = u.App.SavePrefs()
	u.App.WakeMailboxConsumers() // 重新打开/结束静默后，攒着的立即开消费轮
	c.Invalidate()
}

// inboxSubagentView 按条目定位找回子任务工具卡并折算统一
// 投影(批2);来源会话/卡片已被删除时返回 false。
func (u *UI) inboxSubagentView(e *app.InboxEntry) (SubagentView, bool) {
	sess, msg, call := u.subagentCardAt(e.SessionID, e.Turn, e.ToolID)
	if call == nil {
		return SubagentView{}, false
	}
	v := subagentViewOf(e.SessionID, msg, call, time.Now())
	if sess != nil {
		v.ParentRunning = sess.Running()
	}
	return v, true
}
