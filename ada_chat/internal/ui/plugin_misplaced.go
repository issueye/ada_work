package ui

// 插件落点诊断区(列表页行内提示,不用弹窗)。
//
// 背景:机器人把插件建到工作区根 plugins/<id>(不在五级扫描层),
// 重启桌面看不到且没有任何提示。本区在打开列表页时扫描已知误放
// 位置(判定与文案在 ada_go/platform/plugin/placement.go,与
// ada check、plugin_list 共用同一规则),把「在哪、为何看不到、
// 应移到哪、移动后重启」逐条列在页内;没有误放时整区不出现。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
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

// pluginMisplacedSection 画落点诊断区:无误放不画;有则逐条行内
// 呈现(图标 SVG、中文文案、窄窗靠文本换行不挤叠,弹窗深度 0)。
func (u *UI) pluginMisplacedSection(c *mui.Context, tk *theme.Tokens, bot *app.Bot) {
	misplaced := u.cachedMisplacedPlugins(bot)
	if len(misplaced) == 0 {
		return
	}
	mui.Column(c).Gap(spaceSM).Padding(spaceXL, space2XL).Radius(design.RadiusCard).
		Background(tk.BgContainer).Border(1, tk.Warning).Children(func() {
		mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.TriangleAlert()).FontSize(14).TextColor(tk.Warning)
			mui.Text(c, "落点诊断").FontSize(fontBody).FontWeight(600).TextColor(tk.Text).SingleLine()
			mui.Text(c, "以下插件不在五级扫描层内，重启桌面与机器人也看不到").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		for _, m := range misplaced {
			mui.Text(c, m.Text()).FontSize(fontCaption).TextColor(tk.TextSecondary).LineHeight(1.5)
		}
	})
}
