package ui

// 子代理会话的只读抽屉:从右侧滑出,占满标题栏以下的高度。
// 它不铺遮罩、不抢主对话的输入,运行中也能继续看/操作父对话;
// 记录部分仍用列表承载并自动跟随末尾,没有输入框与发送入口。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// subagentDrawerState 记录抽屉的进出动画;和 DialogBase 一样,关闭时要
// 再构建几帧让面板滑出去,不能一关就停止构建。
type subagentDrawerState struct {
	shown, closing, entered bool
}

func (u *UI) subagentDrawer(c *mui.Context) {
	st := mui.Local(mui.Box(c).Absolute().Size(0, 0), "subagent-drawer",
		func() subagentDrawerState { return subagentDrawerState{} })
	if u.subagentUp {
		st.shown, st.closing = true, false
	} else if st.shown {
		st.closing = true
	}
	if !st.shown {
		return
	}

	tk := theme.TokensOf(c)
	d := u.subagentNow()
	gone := false
	mui.Overlay(c, func() {
		panel := mui.Box(c).Absolute().Top(TitleBarHeight).Right(0).Bottom(0).
			WidthPercent(50).MinWidth(440).MaxWidth(600).
			Background(tk.BgElevated).TextColor(tk.Text).FontSize(tk.FontSize)
		panel.OnClick(func() {}) // 吃掉面板空白处的点击,不让它落到主对话
		panel.Border(1, tk.BorderSecondary)
		panel.Shadow(-6, 0, 16, 0, mui.RGBA(0, 0, 0, 0.08))
		panel.Shadow(-3, 0, 6, -4, mui.RGBA(0, 0, 0, 0.12))

		if !st.entered {
			st.entered = true
			panel.Jump("shown", 0)
		}
		tr := motion.Drawer(motion.Right)
		target, anim := float32(1), mui.Animation{Duration: tr.Duration, Ease: tr.Ease}
		if st.closing {
			target, anim = 0, mui.Animation{Duration: tr.ExitDuration, Ease: tr.ExitEase}
		}
		shown := panel.AnimateTo("shown", target, anim)
		panel.TranslatePercent(100*(1-shown), 0)
		if panel.OverlayShortcut(0, mui.KeyEscape) {
			u.subagentUp = false
			c.Invalidate()
		}

		panel.Children(func() {
			mui.Column(c).Fill().Children(func() {
				u.subagentDrawerHeader(c, tk, d)
				mui.Box(c).Height(1).Background(tk.BorderSecondary)
				u.subagentDrawerBody(c, tk, d)
			})
		})
		if st.closing && shown <= 0 {
			gone = true
		}
	})

	switch {
	case gone:
		*st = subagentDrawerState{}
		c.Invalidate()
	}
}

func (u *UI) subagentDrawerHeader(c *mui.Context, tk *theme.Tokens, d subagentDetails) {
	title := "子会话"
	if d.Subagent.Agent != "" {
		title = "子会话 · " + d.Subagent.Agent
	}
	mui.Row(c).Padding(14, 16, 12, 16).Gap(12).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			mui.Text(c, title).FontSize(16).FontWeight(600).TextColor(tk.Text)
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				if subagentRunning(d) {
					feedback.Spin(c, feedback.SpinProps{CustomSize: 11}, nil).AlignSelf(mui.Center)
				}
				mui.Text(c, subagentStatusText(d)).FontSize(12).TextColor(tk.TextSecondary)
				if elapsed := subagentElapsed(d); elapsed != "" {
					mui.Text(c, elapsed).FontSize(11).TextColor(tk.TextTertiary)
				}
			})
		})
		close := mui.ButtonBase(c).Label("关闭子会话抽屉").Size(28, 28).Radius(6).Center().Cursor(mui.CursorPointer)
		if close.Hovered() {
			close.Background(tk.FillTertiary)
		}
		close.Children(func() {
			mui.Icon(c, lucide.X()).FontSize(15).TextColor(tk.TextSecondary)
		})
		if close.Clicked() {
			u.subagentUp = false
			c.Invalidate()
		}
	})
}

func (u *UI) subagentDrawerBody(c *mui.Context, tk *theme.Tokens, d subagentDetails) {
	mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		if meta := metaLine(d); meta != "" || d.Subagent.Description != "" {
			mui.Column(c).Padding(10, 16, 8, 16).Gap(4).Children(func() {
				if meta != "" {
					mui.Text(c, meta).FontSize(12).TextColor(tk.TextTertiary)
				}
				if d.Subagent.Description != "" {
					mui.Text(c, d.Subagent.Description).FontSize(12).TextColor(tk.TextTertiary)
				}
			})
		}

		if len(d.Subagent.Transcript) == 0 {
			mui.Row(c).Grow(1).Basis(0).Padding(16, 16).Gap(8).AlignItems(mui.Center).Children(func() {
				if subagentRunning(d) {
					feedback.Spin(c, feedback.SpinProps{CustomSize: 12}, nil).AlignSelf(mui.Center)
				}
				text := "没有可回放的内容。"
				if subagentRunning(d) {
					text = "子代理已启动,正在等待第一条记录…"
				}
				mui.Text(c, text).FontSize(12).TextColor(tk.TextTertiary)
			})
		} else {
			// 抽屉给列表完整高度:运行中跟随末尾,用户往上滚后不再抢滚动。
			u.subagentList.FollowEnd = true
			u.subagentList.FollowAnimation = &mui.Smooth
			mui.List(c, &u.subagentList, len(d.Subagent.Transcript), func(i int) {
				u.transcriptEntry(c, tk, d.Subagent.Transcript[i])
			}).Grow(1).Basis(0).MinHeight(0).Padding(10, 16, 12, 16).Gap(12)
		}

		mui.Box(c).Height(1).Background(tk.BorderSecondary)
		mui.Row(c).Padding(10, 16, 12, 16).Children(func() {
			mui.Text(c, "只读视图 · 不能在子会话里发消息;需要追加信息请在主对话重新委派。").
				FontSize(11).TextColor(tk.TextTertiary)
		})
	})
}
