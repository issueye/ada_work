package ui

// 提问弹窗与通知 toast:agent 通过 ACP 扩展 _ada/ask / _ada/notify 发起。
//
// 与审批弹窗的区别:审批只有允许/拒绝;提问可以带选项、可以自由输入。
// 点击选项立即作答;自由输入在输入框里写,点「提交回答」发送;取消按空回答
// 回给 agent(seam 侧映射成 cancelled)。

import (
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
		u.questionDraft = ""
	}
	tk := theme.TokensOf(c)
	u.questionUp = true
	ok := feedback.Modal(c, &u.questionUp, feedback.ModalProps{
		Title: "提问", Width: 480, OkText: "提交回答", CancelText: "取消",
	}, func() {
		mui.Column(c).Gap(8).Children(func() {
			mui.Text(c, q.Question).FontSize(14).TextColor(tk.Text)
			if q.AllowFreeText {
				mui.TextInput(c, &u.questionDraft).Placeholder("输入回答…")
			}
			if len(q.Options) > 0 {
				mui.Row(c).Gap(8).Wrap().Children(func() {
					for _, opt := range q.Options {
						o := opt
						if action.Button(c, o.Label, action.ButtonProps{Size: theme.Small}).Clicked() {
							u.answerQuestion(q.ID, o.ID, "")
						}
					}
				})
				for _, opt := range q.Options {
					if opt.Description != "" {
						mui.Text(c, opt.Label+" — "+opt.Description).FontSize(11).TextColor(tk.TextTertiary)
					}
				}
			}
			if q.Timeout > 0 {
				mui.Text(c, "超时未回答会按取消处理（"+q.Timeout.Round(time.Second).String()+"）。").
					FontSize(11).TextColor(tk.TextTertiary)
			}
		})
	})
	if ok {
		text := strings.TrimSpace(u.questionDraft)
		if text == "" && len(q.Options) > 0 {
			// 没输入也没点选项:按取消处理,不把空串当答案。
			u.answerQuestion(q.ID, "", "")
			return
		}
		u.answerQuestion(q.ID, "", text)
		return
	}
	if !u.questionUp {
		u.answerQuestion(q.ID, "", "")
	}
}

// answerQuestion 把回答交给 App;空回答表示取消。
func (u *UI) answerQuestion(id, optionID, text string) {
	u.questionDraft = ""
	_ = u.App.AnswerQuestion(id, optionID, text)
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
