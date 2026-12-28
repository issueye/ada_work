package ui

// 插件落点诊断区(列表页行内提示,不用弹窗)。
//
// 背景:机器人把插件建到工作区根 plugins/<id>(不在五级扫描层),
// 重启桌面看不到且没有任何提示。本区在打开列表页时扫描已知误放
// 位置(判定与文案在 ada_go/platform/plugin/placement.go,与
// ada check、plugin_list 共用同一规则),把「在哪、为何看不到、
// 应移到哪、移动后激活」逐条列在页内;没有误放时整区不出现。

import (
	"ada_chat/internal/app"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// scopedDirsOf 把四层目录折成后端等级目录表(与 supervisor 注入
// ADA_RPC_PLUGIN_DIRS 同口径);空层不注入。
func scopedDirsOf(dirs pluginLevelDirs) []plugin.ScopedDir {
	var out []plugin.ScopedDir
	for _, layer := range []struct {
		scope plugin.Scope
		dir   string
	}{
		{plugin.ScopeGlobal, dirs.Global},
		{plugin.ScopeShared, dirs.Shared},
		{plugin.ScopeWorkspace, dirs.Workspace},
		{plugin.ScopePrivate, dirs.Private},
	} {
		if layer.dir != "" {
			out = append(out, plugin.ScopedDir{Scope: layer.scope, Dir: layer.dir})
		}
	}
	return out
}

// cachedMisplacedPlugins 返回误放诊断;与等级扫描同缓存口径:
// 机器人或四层目录变化才重扫,打开列表页时缓存被清。
func (u *UI) cachedMisplacedPlugins(bot *app.Bot) []plugin.Misplaced {
	botID := 0
	workspace := ""
	if bot != nil {
		botID = bot.ID
		if u.App != nil {
			workspace = u.App.EffectiveWorkspace(bot)
		}
	}
	dirs := levelDirsForBot(u.App, bot)
	key := dirs.key(botID) + "\x00" + workspace
	if u.pluginMisplacedCacheKey == key && u.pluginMisplacedCache != nil {
		return u.pluginMisplacedCache
	}
	found := plugin.DiagnoseMisplaced(workspace, scopedDirsOf(dirs))
	if found == nil {
		found = []plugin.Misplaced{}
	}
	u.pluginMisplacedCache = found
	u.pluginMisplacedCacheKey = key
	return found
}
