package plugins

import "fmt"

// 内置定时任务插件:管理界面由组件的 page.main 整页绘制(列表、新建表单都在
// ScheduleCard.aui),宿主只提供页头/返回栏与 host.schedule.* 数据服务。
//
// 它与 MCP 客户端插件同型(MCP 客户端也是 page.main):清单与 .aui 在 ada_go/plugins/tool/schedule-helper/ui/。
// 到点触发仍归宿主的调度循环(App.StartScheduleLoop)——插件的生命周期跟着窗口,
// 而「到点开枪」必须活得比任何一次渲染更久。

const schedulePluginID = "schedule-helper"

// OpenSchedule 让内置定时任务插件占据主区整页(page.main)。
func (h *Host) OpenSchedule() error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	if !h.OpenPage(schedulePluginID) {
		return fmt.Errorf("定时任务页面已被其它插件占用")
	}
	return nil
}
