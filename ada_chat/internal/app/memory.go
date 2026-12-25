package app

// 统一记忆的宿主接入层:App 只持有 memory.Store 接口,内置实现是本地快照。
//
// 以后要换 SQLite / 向量库 / 远程服务:实现 memory.Store,在启动时 SetMemoryStore,
// 宿主扩展(host.memory.*)与 agent 侧 memory-helper 都不用改。

import (
	"path/filepath"
	"strings"

	"ada_chat/internal/memory"
)

// Memory 返回统一记忆服务;未注入实现时用 <HomeRoot>/memory.json 的内置实现。
func (a *App) Memory() memory.Store {
	a.memoryOnce.Do(func() {
		if a.memory == nil {
			path := filepath.Join(a.HomeRoot(), "memory.json")
			a.memory = memory.NewLocal(path, func() []*memory.Record { return a.readLegacyMemory() })
		}
		// 旧 team:<id> 作用域已废弃:首次用记忆时清掉并明示条数(不兼容版)。
		if n := purgeLegacyTeamMemory(a.memory); n > 0 {
			a.noteLegacyTeamMemoryPurged(n)
		}
	})
	return a.memory
}

// purgeLegacyTeamMemory 删除全部 team: 前缀作用域的记录,返回条数。
func purgeLegacyTeamMemory(store memory.Store) int {
	records, _, err := store.List("", 0, 0)
	if err != nil {
		return 0
	}
	n := 0
	for _, rec := range records {
		if strings.HasPrefix(string(rec.Scope), "team:") {
			if ok, err := store.Forget(rec.ID); err == nil && ok {
				n++
			}
		}
	}
	return n
}

// SetMemoryStore 注入另一个记忆实现(必须在第一次使用记忆之前调用)。
func (a *App) SetMemoryStore(store memory.Store) {
	a.memoryOnce.Do(func() {})
	a.memory = store
}

// ScopesForBot 返回一个机器人可读的作用域集合:
// global + 自己 + 它所在名单的每个 leader 作用域(含自己的编排)。
func (a *App) ScopesForBot(botID int) []string {
	out := []string{string(memory.Global)}
	if botID > 0 {
		out = append(out, string(memory.BotScope(botID)))
	}
	for _, leaderID := range a.LeadersOf(botID) {
		out = append(out, string(memory.LeaderScope(leaderID)))
	}
	return out
}

