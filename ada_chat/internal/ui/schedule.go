package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// openSchedules 是宿主侧打开「定时任务」整页的便捷入口:它让内置 schedule-helper
// 占用 page.main,列表与新建表单由插件的 ScheduleCard 绘制,页头/返回栏归宿主。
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
