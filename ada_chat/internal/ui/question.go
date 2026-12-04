package ui

// 提问弹窗与通知 toast:agent 通过 ACP 扩展 _ada/ask / _ada/notify 发起。
//
// 一次可能问多题:弹窗用一张表单收齐所有回答——每题可以点选项(可反选),
// 也可以自由输入;「提交回答」一次回传全部题目,「取消」按取消处理。
// 通知用 toast 展示后立即丢弃。

import (
	"fmt"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// questionDialog 显示队首提问;回答或超时后队列自然缩短。
func (u *UI) questionDialog(c *mui.Context) {
	if len(u.App.Questions) == 0 {
		u.questionUp = false
		return
	}
	q := u.App.Questions[0]
	if u.questionID != q.ID {
		u.questionID = q.ID
		u.questionPicks = map[string]string{}
		u.questionDrafts = map[string]string{}
	}
	tk := theme.TokensOf(c)
	u.questionUp = true
	ok := feedback.Modal(c, &u.questionUp, feedback.ModalProps{
		Title: "提问", Width: 520, OkText: "提交回答", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(10).Children(func() {
			for i, item := range q.Items {
				title := fmt.Sprintf("%d. %s", i+1, item.Question)
				mui.Text(c, title).FontSize(13).TextColor(tk.Text)
				if len(item.Options) > 0 {
					mui.Row(c).Gap(8).Wrap().Children(func() {
						for _, opt := range item.Options {
							o := opt
							label := o.Label
							if u.questionPicks[item.ID] == o.ID {
								label = "✓ " + label
							}
							if action.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
								u.questionPicks[item.ID] = o.ID
							}
						}
					})
					for _, opt := range item.Options {
						if opt.Description != "" {
							mui.Text(c, opt.Label+" — "+opt.Description).FontSize(11).TextColor(tk.TextTertiary)
						}
					}
				}
				if item.AllowFreeText {
					draft := u.questionDrafts[item.ID]
					mui.TextInput(c, &draft).Placeholder("输入回答…")
					u.questionDrafts[item.ID] = draft
				}
			}
			if q.Timeout > 0 {
				mui.Text(c, "超时未回答会按取消处理（"+q.Timeout.Round(time.Second).String()+"）。").
					FontSize(11).TextColor(tk.TextTertiary)
			}
		})
	})
	if ok {
		answers, missing := u.collectAnswers(q)
		if missing > 0 {
			feedback.ShowToast(c, feedback.ToastProps{
				Title:       "还有题目没有回答",
				Description: fmt.Sprintf("还有 %d 题没选或没填", missing),
				Type:        feedback.ToastWarning,
			})
			// Modal 已经关掉;把开关拨回去,下一帧继续显示。
			u.questionUp = true
			c.Invalidate()
			return
		}
		_ = u.App.AnswerQuestion(q.ID, answers)
		u.questionID = ""
		return
	}
	if !u.questionUp {
		u.questionID = ""
		_ = u.App.AnswerQuestion(q.ID, nil)
	}
}

// collectAnswers 收集表单:选项优先,其次是自由输入;返回未答题数。
func (u *UI) collectAnswers(q app.Question) ([]app.ItemAnswer, int) {
	out := make([]app.ItemAnswer, 0, len(q.Items))
	missing := 0
	for _, item := range q.Items {
		a := app.ItemAnswer{
			ID:       item.ID,
			OptionID: u.questionPicks[item.ID],
			Text:     strings.TrimSpace(u.questionDrafts[item.ID]),
		}
		if a.OptionID == "" && a.Text == "" {
			missing++
		}
		out = append(out, a)
	}
	return out, missing
}

// flushNotices 把待展示的通知变成 toast;每条只弹一次。
func (u *UI) flushNotices(c *mui.Context) {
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
