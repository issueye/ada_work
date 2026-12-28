package ui

// 后台任务收件箱（批 C）：侧栏底部入口（未读计数）+ 单层弹窗。
// 弹窗里看里程碑条目、定位到任务/子会话/来源会话，并就地调
// 主动通知的频率/静默限制（可关闭、合并窗口、静默时段）。
// 去 AI 味口径：中性灰阶、发丝线、圆角 ≤6、零阴影、SVG 图标；
// 定位跳转先关本弹窗再开抽屉/整页，弹窗深度始终 ≤1。

import (
	"strconv"

	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// inboxBadge 是收件箱未读数徽标:靛蓝胶囊+白字(单一强调色只绑
// 未读这类小信号),宽侧栏与窄窗图标轨共用。
func inboxBadge(c *mui.Context, tk *theme.Tokens, unread int) {
	mui.Row(c).MinWidth(18).Height(18).PaddingX(5).Radius(9).Shrink(0).
		AlignItems(mui.Center).Justify(mui.Center).Background(tk.Primary).Children(func() {
		mui.Text(c, strconv.Itoa(unread)).FontSize(11).FontWeight(600).
			TextColor(mui.Hex("#FFFFFF")).SingleLine()
	})
}

// inboxSidebarButton 是侧栏底部的收件箱入口：图标+文字+未读徽标。
// 无新结果时只显示入口，不弹任何通知。
func (u *UI) inboxSidebarButton(c *mui.Context, tk *theme.Tokens) {
	unread := u.App.InboxUnread()
	b := mui.ButtonBase(c).Label("任务收件箱").Row().Gap(spaceLG).AlignItems(mui.Center).
		Grow(1).Basis(0).MinWidth(0).MinHeight(28).Padding(spaceSM, spaceSM, spaceSM, spaceMD).
		Radius(6).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if u.inboxUp {
		b.Background(design.SelectedSurface(tk))
	} else if b.Hovered() {
		b.Background(design.HoverSurface(tk))
	}
	b.Children(func() {
		mui.Icon(c, lucide.Inbox()).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
		mui.Text(c, "任务收件箱").FontSize(13).TextColor(tk.Text).SingleLine().
			Grow(1).Basis(0).MinWidth(0)
		if unread > 0 {
			inboxBadge(c, tk, unread)
		}
	})
	if b.Clicked() {
		u.inboxUp = true
		u.App.MarkInboxRead()
		c.Invalidate()
	}
}

func (u *UI) inboxDialog(c *mui.Context) {
	if u.inboxUp {
		u.inboxContentPush(c, theme.TokensOf(c))
	}
	// 大弹窗口径:高度固定窗体 80%,说明/控制/关闭固定,条目区滚动。
	// 壳与内容真保留式(见 task_inbox_retained.go)。
	u.modalRetained(c, "inbox", &u.inboxUp, modalSpec{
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

func (u *UI) saveInboxPrefs(c *mui.Context) {
	_ = u.App.SavePrefs()
	u.App.FlushInbox() // 重新打开/结束静默后，攒着的立即收敛
	c.Invalidate()
}

// inboxSubagentDetails 按条目定位找回子任务工具卡片的 details；
// 来源会话/卡片已被删除时返回 false，按钮不展示。
func (u *UI) inboxSubagentDetails(e *app.InboxEntry) (subagentDetails, bool) {
	s := u.App.SessionByID(e.SessionID)
	if s == nil {
		return subagentDetails{}, false
	}
	for _, m := range s.Messages {
		if m == nil || m.ID != e.Turn {
			continue
		}
		for _, call := range m.Tools {
			if call != nil && call.ID == e.ToolID {
				return parseSubagentDetails(call.Details)
			}
		}
	}
	return subagentDetails{}, false
}
