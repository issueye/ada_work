package plugins

// watch_panel.go 是监听面板插件的宿主数据通道:host.watchPanel.*
// 把每机器人开关、阈值口径、干预阶梯与跨机器人事件流暴露给面板 UI。
// 面板只声明 capabilities 里精确列出的 host.watchPanel.<方法> 才能
// 调用(默认拒绝,口径同 host.indexPanel.*)。开关走 app.SetBotWatch
// 同一事实源(Bot.WatchOff),与机器人对话框开关不另存状态。

import (
	"fmt"

	"ada_chat/internal/app"
)

// WatchPanelSetBotInput 是 host.watchPanel.setBot 的参数。
type WatchPanelSetBotInput struct {
	BotID int  `json:"botId"`
	On    bool `json:"on"`
}

// exposeWatchPanel 注册 host.watchPanel.* 服务;在 exposeServices 里
// 调用一次。每个方法一个对象参数(无参方法传 {})。
func (h *Host) exposeWatchPanel() {
	_ = h.adat.ExposeHost("host", "watchPanel.get", func(struct{}) (app.WatchPanelInfo, error) {
		return h.watchPanelGet()
	})
	_ = h.adat.ExposeHost("host", "watchPanel.setBot", h.watchPanelSetBot)
}

// watchPanelGet 组装面板快照;读 App 状态切回 UI 线程,口径同 bus.list。
func (h *Host) watchPanelGet() (app.WatchPanelInfo, error) {
	if h == nil || h.app == nil {
		return app.WatchPanelInfo{}, fmt.Errorf("插件宿主不可用")
	}
	var out app.WatchPanelInfo
	if !h.onUI(func() { out = h.app.WatchPanelInfo() }) {
		return app.WatchPanelInfo{}, fmt.Errorf("宿主忙,监听面板未刷新")
	}
	return out, nil
}

// watchPanelSetBot 切换单个机器人监听开关并回新快照。
func (h *Host) watchPanelSetBot(in WatchPanelSetBotInput) (app.WatchPanelInfo, error) {
	if h == nil || h.app == nil {
		return app.WatchPanelInfo{}, fmt.Errorf("插件宿主不可用")
	}
	var err error
	if !h.onUI(func() { err = h.app.SetBotWatch(in.BotID, in.On) }) {
		return app.WatchPanelInfo{}, fmt.Errorf("宿主忙,开关未执行")
	}
	if err != nil {
		return app.WatchPanelInfo{}, err
	}
	return h.watchPanelGet()
}
