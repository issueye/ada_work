package app

// 统一记忆的宿主接入层:App 只持有 memory.Store 接口,内置实现是本地快照。
//
// 以后要换 SQLite / 向量库 / 远程服务:实现 memory.Store,在启动时 SetMemoryStore,
// 宿主扩展(host.memory.*)与 agent 侧 memory-helper 都不用改。

import (
	"path/filepath"

	"ada_chat/internal/memory"
)

// Memory 返回统一记忆服务;未注入实现时用 <HomeRoot>/memory.json 的内置实现。
func (a *App) Memory() memory.Store {
	a.memoryOnce.Do(func() {
		if a.memory != nil {
			a.importLegacyTeamMemories(a.memory)
			return
		}
		path := filepath.Join(a.HomeRoot(), "memory.json")
		a.memory = memory.NewLocal(path, func() []*memory.Record { return a.readLegacyMemory() })
		a.importLegacyTeamMemories(a.memory)
	})
	return a.memory
}

// SetMemoryStore 注入另一个记忆实现(必须在第一次使用记忆之前调用)。
func (a *App) SetMemoryStore(store memory.Store) {
	a.memoryOnce.Do(func() {})
	a.memory = store
}

// ScopesForBot 返回一个机器人可读的作用域集合(global + 自己 + 所在项目组)。
func (a *App) ScopesForBot(botID int) []string {
	out := []string{string(memory.Global)}
	if botID > 0 {
		out = append(out, string(memory.BotScope(botID)))
	}
	if t := a.TeamOfBot(botID); t != nil {
		out = append(out, string(memory.TeamScope(t.ID)))
	}
	return out
}
