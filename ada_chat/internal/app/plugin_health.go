package app

// 插件健康面(桌面侧):当前机器人 agent 进程里每个插件的运行状态。
//
// 数据经 bot RPC 通道的 plugin.health 方法取(见 seam/control 的
// PluginHealth);app 只留展示形状与可选引擎接口,UI 不直接认识
// Supervisor,Supervisor 负责把线形状折成本包类型。与 BotImageEngine
// 同口径:可选接口,不实现时明示不支持,不静默给空清单。

import "errors"

// PluginHealthInfo 是一个插件的运行健康(同名多实例已在 agent 侧聚合)。
// State 是内核 fiber 状态词表:pending/loading/active/failed/
// unloading/disposed。Error 是最近一次失败文本(成功后保留),空表示
// 从未失败。Reloads 是进程启动以来累计重载次数。
type PluginHealthInfo struct {
	ID       string
	State    string
	Error    string
	Reloads  int
	Fibers   int
	Services []string
	Effects  int
}

// ErrNoRunningBotProcess 表示目标机器人当前没有运行中的 agent 进程,
// 健康面无从拉取。UI 据此画空态,与「拉取失败」区分:前者是正常
// 状态(先启动机器人),后者要明示错误。
var ErrNoRunningBotProcess = errors.New("当前机器人没有运行中的进程")

// BotHealthEngine 是 BotEngine 的可选扩展:拉指定机器人 agent 进程的
// 插件健康快照。没有运行中进程时返回 ErrNoRunningBotProcess。
type BotHealthEngine interface {
	PluginHealth(botID int) ([]PluginHealthInfo, error)
}

// PluginHealth 取指定机器人的插件健康快照。引擎未接/不支持健康面时
// 明示错误;机器人没在跑时透传 ErrNoRunningBotProcess 给 UI 画空态。
func (a *App) PluginHealth(botID int) ([]PluginHealthInfo, error) {
	if a == nil || a.Engine == nil {
		return nil, errors.New("机器人引擎未就绪,无法拉取插件健康")
	}
	eng, ok := a.Engine.(BotHealthEngine)
	if !ok {
		return nil, errors.New("当前机器人引擎不支持插件健康查询")
	}
	return eng.PluginHealth(botID)
}
