package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// openSchedules 打开「定时任务」面板。弹窗本身(标题、列表、新建表单、关闭)由
// 内置插件 chat-schedule 画在 dialog.layer 上;宿主只提供用户区这一行入口。
//
// 为什么要先收 userMenu:Popover 开着时它的「点外面关闭」会吃掉第一下点击,
// 弹窗里的按钮要点两次才生效(旧实现的同一个坑)。
func (u *UI) openSchedules(c *mui.Context) {
	u.userMenu = false
	if u.Plugins == nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "定时任务不可用", Description: "插件宿主没有启动。", Type: feedback.ToastError,
		})
		return
	}
	if err := u.Plugins.OpenSchedule(); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "定时任务未装载", Description: err.Error(), Type: feedback.ToastError,
		})
	}
}
