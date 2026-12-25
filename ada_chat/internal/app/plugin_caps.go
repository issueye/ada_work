package app

// 工具/插件明细的 hello 刷新(批 G3)。
//
// bot.Caps 是进程连接时 hello 的快照;agent 动态激活新插件后,
// 工具面已经变了但快照没变。机器人进程的 hello 每次现算清单
// (含动态激活的插件),桌面收到 topic/plugin/activated 后重新
// hello 一次刷新明细,不重启机器人进程。与 BotHealthEngine
// 同口径:可选引擎接口,不实现时明示不支持。

import "errors"

// BotCapsEngine 是 BotEngine 的可选扩展:对指定机器人的运行中
// 进程重新 hello 并更新能力快照。没有运行中进程时返回
// ErrNoRunningBotProcess。
type BotCapsEngine interface {
	RefreshBotCaps(botID int) error
}

// RefreshBotCaps 重新拉取该机器人的工具/插件明细。
func (a *App) RefreshBotCaps(botID int) error {
	if a == nil || a.Engine == nil {
		return errors.New("机器人引擎未就绪,无法刷新工具明细")
	}
	eng, ok := a.Engine.(BotCapsEngine)
	if !ok {
		return errors.New("当前机器人引擎不支持工具明细刷新")
	}
	return eng.RefreshBotCaps(botID)
}
