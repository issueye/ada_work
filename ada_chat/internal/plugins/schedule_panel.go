package plugins

// 内置定时任务插件:管理面板由组件自己画(弹窗、列表、新建表单都在 ScheduleCard.aui),
// 宿主只提供用户区入口与 host.schedule.* 数据服务。
//
// 它与 chat-mcp 同型:清单与 .aui 在 builtin/chat-schedule/,随二进制嵌入。
// 到点触发仍归宿主的调度循环(App.StartScheduleLoop)——插件的生命周期跟着窗口,
// 而「到点开枪」必须活得比任何一次渲染更久。

import "fmt"

const schedulePluginID = "chat-schedule"

// loadBuiltinSchedule 装载定时任务面板。
func (h *Host) loadBuiltinSchedule() error {
	return h.loadBuiltin(schedulePluginID, "定时任务插件")
}

// OpenSchedule 通知内置定时任务插件打开它自己的面板。
//
// 与 OpenMCP 同一约定:弹窗内容与开合都归插件,宿主只剩「入口」这件事。
func (h *Host) OpenSchedule() error {
	if h == nil {
		return fmt.Errorf("插件宿主不可用")
	}
	return h.adat.EmitTo(schedulePluginID, "open", nil)
}
