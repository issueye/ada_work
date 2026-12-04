package ui

// 提问弹窗与通知 toast:agent 通过 ACP 扩展 _ada/ask / _ada/notify 发起。
//
// 多题时用「上一题 / 下一题 / 提交回答」的分步向导:一屏只显示一题,
// 当前题答完才能前进,提交时再校验全部题目。取消与翻页按钮都在底部一行,
// 「上一题」紧挨在「下一题」左边。通知用 toast 展示后立即丢弃。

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
		u.questionStep = 0
		u.questionPicks = map[string]string{}
		u.questionDrafts = map[string]string{}
	}
	n := len(q.Items)
	if n == 0 {
		u.questionUp = false
		return
	}
	if u.questionStep >= n {
		u.questionStep = n - 1
	}
	if u.questionStep < 0 {
		u.questionStep = 0
	}
	item := q.Items[u.questionStep]
	last := u.questionStep == n-1
	title := "提问"
	if n > 1 {
		title = fmt.Sprintf("提问（第 %d/%d 题）", u.questionStep+1, n)
	}
	tk := theme.TokensOf(c)
	u.questionUp = true
	// 自带页脚:取消在左,上一题/下一题在右,「上一题」紧挨「下一题」。
	feedback.Modal(c, &u.questionUp, feedback.ModalProps{
		Title: title, Width: 520, NoFooter: true,
	}, func() {
		mui.Column(c).Gap(10).Children(func() {
			mui.Text(c, item.Question).FontSize(13).TextColor(tk.Text)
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
			if q.Timeout > 0 {
				mui.Text(c, "超时未回答会按取消处理（"+q.Timeout.Round(time.Second).String()+"）。").
					FontSize(11).TextColor(tk.TextTertiary)
			}
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.cancelQuestion(q.ID)
					return
				}
				mui.Spacer(c)
				if u.questionStep > 0 &&
					action.Button(c, "上一题", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.questionStep--
					return
				}
				label := "下一题"
				if last {
					label = "提交回答"
				}
				if !action.Button(c, label, action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					return
				}
				if u.itemMissing(item) {
					u.warnMissing(c, 1)
					return
				}
				if !last {
					u.questionStep++
					return
				}
				answers, missing := u.collectAnswers(q)
				if missing > 0 {
					u.questionStep = u.firstMissing(q)
					u.warnMissing(c, missing)
					return
				}
				_ = u.App.AnswerQuestion(q.ID, answers)
				u.questionID = ""
				u.questionUp = false
			})
		})
	})
	// 关闭按钮 / Esc / 点遮罩:按取消处理。
	if !u.questionUp {
		u.cancelQuestion(q.ID)
	}
}

// cancelQuestion 清空向导状态并按取消回传。
func (u *UI) cancelQuestion(id string) {
	u.questionID = ""
	u.questionUp = false
	_ = u.App.AnswerQuestion(id, nil)
}

// warnMissing 提示还有题没答,向导留在当前题。
func (u *UI) warnMissing(c *mui.Context, missing int) {
	feedback.ShowToast(c, feedback.ToastProps{
		Title:       "还有题目没有回答",
		Description: fmt.Sprintf("还有 %d 题没选或没填", missing),
		Type:        feedback.ToastWarning,
	})
}

// itemMissing 判断当前题是否还没答。
func (u *UI) itemMissing(item app.QuestionItem) bool {
	return u.questionPicks[item.ID] == "" && strings.TrimSpace(u.questionDrafts[item.ID]) == ""
}

// firstMissing 返回第一道未答题的下标(没有则 -1)。
func (u *UI) firstMissing(q app.Question) int {
	for i, item := range q.Items {
		if u.itemMissing(item) {
			return i
		}
	}
	return -1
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
