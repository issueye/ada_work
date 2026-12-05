package ui

import (
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// openSchedules 打开「定时任务」对话框:列出当前机器人工作区的任务,
// 并允许新增/启停/立即运行/删除。
func (u *UI) openSchedules() {
	// 和其它设置入口一致:先收起左下角菜单。Popover 开着时它的「点外面关闭」
	// 会吃掉第一下点击,弹窗里的按钮要点两次才生效。
	u.userMenu = false
	u.schedUp = true
	u.schedTitle, u.schedCron, u.schedPrompt, u.schedErr = "", "", "", ""
}

// scheduleDialog 是定时任务的管理面板。
//
// 任务是跨宿主共享的:agent 的 schedule_create 写到同一个 .ada/schedules.json,
// 这里的列表与操作直接读写那份文件;到点触发由 App 的调度循环负责(关窗口即停)。
func (u *UI) scheduleDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	if !u.schedUp {
		return
	}
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		u.schedUp = false
		return
	}
	tasks := u.App.Schedules(bot.ID)
	if feedback.Modal(c, &u.schedUp, feedback.ModalProps{
		Title: "定时任务", Width: 620, OkText: "完成", CancelText: "关闭",
	}, func() {
		mui.Column(c).Gap(10).Children(func() {
			mui.Text(c, "到点由这台电脑打开机器人,在这个工作区的「定时·标题」会话里跑一轮;关掉窗口后不再触发。").
				FontSize(12).TextColor(tk.TextTertiary)
			u.scheduleList(c, tk, bot, tasks)
			mui.Box(c).Height(1).Background(tk.BorderSecondary)
			u.scheduleForm(c, tk, bot)
		})
	}) {
		u.schedUp = false
	}
}

// scheduleList 是任务列表;每行带「立即运行 / 启停 / 删除」。
func (u *UI) scheduleList(c *mui.Context, tk *theme.Tokens, bot *app.Bot, tasks []app.ScheduleTask) {
	if len(tasks) == 0 {
		mui.Text(c, "还没有定时任务。下面新建一条,或让机器人用 schedule_create 建。").
			FontSize(12).TextColor(tk.TextTertiary)
		return
	}
	mui.Column(c).Gap(4).Children(func() {
		for i := range tasks {
			t := tasks[i]
			mui.Row(c).Gap(8).AlignItems(mui.Center).Padding(6, 8).Children(func() {
				mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
						title := t.Title
						if title == "" {
							title = app.Clip(t.Prompt, 40)
						}
						// 标题占满剩余宽度并省略;否则长标题会把状态标签挤出可视区,
						// 行里只剩一个「…」看不出任务是否启用。
						mui.Text(c, title).Grow(1).Basis(0).MinWidth(0).
							FontSize(13).FontWeight(500).TextColor(tk.Text).SingleLine()
						color := display.TagGray
						if t.Enabled {
							color = display.TagSuccess
						}
						state := "停用"
						if t.Enabled {
							state = "启用"
						}
						display.Tag(c, state, display.TagProps{
							Variant: display.TagBorderless, Color: color, Size: theme.Small,
						}).Shrink(0)
						if _, err := app.ParseCron(t.Cron); err != nil {
							display.Tag(c, "cron 非法", display.TagProps{
								Variant: display.TagBorderless, Color: display.TagError, Size: theme.Small,
							}).Shrink(0)
						}
						if t.LastStatus == "error" {
							display.Tag(c, "上次失败", display.TagProps{
								Variant: display.TagBorderless, Color: display.TagError, Size: theme.Small,
							}).Shrink(0)
						}
					})
					mui.Text(c, scheduleMeta(t)).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
				})
				// 启停按钮跟着当前状态走:启用中的任务显示「停用」,停用的显示「启用」。
				toggleIcon, toggleLabel := lucide.CirclePause(), "停用"
				if !t.Enabled {
					toggleIcon, toggleLabel = lucide.CirclePlay(), "启用"
				}
				chosen := action.ActionIconGroup(c, action.ActionIconGroupProps{
					Variant: action.GroupBorderless, Size: theme.Small,
					Items: []action.ActionGroupItem{
						{Key: "run:" + t.ID, Icon: lucide.Play(), Label: "立即运行"},
						{Key: "toggle:" + t.ID, Icon: toggleIcon, Label: toggleLabel},
						{Key: "delete:" + t.ID, Icon: lucide.Trash2(), Label: "删除"},
					},
				})
				switch chosen {
				case "run:" + t.ID:
					err := u.App.RunScheduleNow(bot.ID, t.ID)
					if err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "没有跑起来", Description: err.Error(), Type: feedback.ToastError})
					} else {
						feedback.ShowToast(c, feedback.ToastProps{Title: "已触发一轮", Type: feedback.ToastSuccess})
					}
					c.Invalidate()
				case "toggle:" + t.ID:
					if _, err := u.App.ToggleSchedule(bot.ID, t.ID); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "启停失败", Description: err.Error(), Type: feedback.ToastError})
					}
					c.Invalidate()
				case "delete:" + t.ID:
					if err := u.App.DeleteSchedule(bot.ID, t.ID); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						feedback.ShowToast(c, feedback.ToastProps{Title: "定时任务已删除", Type: feedback.ToastInfo})
					}
					c.Invalidate()
				}
			})
		}
	})
}

// scheduleForm 是底部的新建表单:标题(可空)、cron 与内容。
func (u *UI) scheduleForm(c *mui.Context, tk *theme.Tokens, bot *app.Bot) {
	mui.Column(c).Gap(6).Children(func() {
		mui.Text(c, "新建任务").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
		field.Input(c, &u.schedTitle, field.InputProps{
			Variant: field.InputOutlined, Placeholder: "任务名(可空,默认取内容前 40 字)",
		}).Label("任务名")
		field.Input(c, &u.schedCron, field.InputProps{
			Variant: field.InputOutlined, Placeholder: "0 9 * * *  (分 时 日 月 周;每天 9:00)",
		}).Label("调度")
		field.TextArea(c, &u.schedPrompt, field.TextAreaProps{
			Variant: field.InputOutlined, Placeholder: "到点要做什么,例如「总结今天的 GitHub 趋势」",
			MinRows: 3, MaxRows: 6,
		}).Label("内容")
		if u.schedErr != "" {
			mui.Text(c, u.schedErr).FontSize(12).TextColor(tk.Error)
		}
		mui.Row(c).Justify(mui.End).Children(func() {
			if action.Button(c, "添加", action.ButtonProps{Variant: action.Primary}).Clicked() {
				task, err := u.App.AddSchedule(bot.ID, u.schedTitle, u.schedCron, u.schedPrompt)
				if err != nil {
					u.schedErr = err.Error()
					return
				}
				u.schedTitle, u.schedCron, u.schedPrompt, u.schedErr = "", "", "", ""
				feedback.ShowToast(c, feedback.ToastProps{
					Title: "已添加定时任务", Description: task.Title + " · " + task.Cron, Type: feedback.ToastSuccess,
				})
				c.Invalidate()
			}
		})
	})
}

// scheduleMeta 是每行第二段的说明:cron、下次触发与上次运行。
// cron 非法时不再算「下次触发」,直接标出来,免得列表看起来一切正常。
func scheduleMeta(t app.ScheduleTask) string {
	meta := t.Cron
	if _, err := app.ParseCron(t.Cron); err != nil {
		meta += " · cron 非法"
	} else if t.Enabled {
		if next, ok, err := app.NextCron(t.Cron, time.Now()); err == nil && ok {
			meta += " · 下次 " + next.Format("01-02 15:04")
		}
	} else {
		meta += " · 已停用"
	}
	if !t.LastRunAt.IsZero() {
		meta += " · 上次 " + t.LastRunAt.Format("01-02 15:04")
		if t.LastError != "" {
			meta += "(" + t.LastError + ")"
		}
	}
	return meta
}
