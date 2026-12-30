package ui

// 插件等级的界面判定与筛选(等级模型见 docs/plugin-levels.md)。
//
// 判定方式(诚实口径,不编造):桌面侧按当前机器人上下文扫描四层外部
// 目录(全局/编排/项目/机器人)的 plugin.json id,同 id 冲突按后端
// 裁决规则定胜者(低信任项目层不能影子高信任层,同信任层
// 机器人>编排>全局);扫描命中即该等级。未命中的:
//   - 机器人 caps 报告了的,按内置标(agent 进程装配的外部插件必在
//     四层目录之一,未命中只剩随程序发布的内置;经 plugin_activate
//     激活后桌面重扫+重新 hello 刷新,未激活的手改要刷新/重启才一致);
//   - 宿主登记的固定等级(registeredPluginLevels)优先于内置标注:
//     index-panel 虽随宿主发布,归全局级;
//   - 其余桌面内置 UI 插件(plugins.IsBuiltinUI)按内置标;
//   - 其余(磁盘安装的桌面插件、停用未装载且不在四层目录的 id)
//     标未知,不猜。
//
// 扫描结果按「机器人 + 四层目录」缓存,打开插件列表页时失效重扫:
// pluginRows 每帧重建,目录扫描不能每帧读盘。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

// pluginLevel 是插件列表页的等级标注。
type pluginLevel int

const (
	levelUnknown pluginLevel = iota
	levelBuiltin
	levelGlobal
	levelShared
	levelWorkspace
	levelPrivate
)

// Label 是等级列文案:内置/全局/编排/项目/机器人/未知。
func (l pluginLevel) Label() string {
	switch l {
	case levelBuiltin:
		return "内置"
	case levelGlobal:
		return "全局"
	case levelShared:
		return "编排"
	case levelWorkspace:
		return "项目"
	case levelPrivate:
		return "机器人"
	default:
		return "未知"
	}
}

// external 报告等级是否来自四层外部目录之一。
func (l pluginLevel) external() bool {
	switch l {
	case levelGlobal, levelShared, levelWorkspace, levelPrivate:
		return true
	}
	return false
}

// trust/priority 与后端 ada_go/platform/plugin 的裁决表一致:项目层
// 信任最低(跟随仓库),用户自建三层同信任、同层内越具体越优先。
func (l pluginLevel) trust() int {
	if l == levelWorkspace {
		return 1
	}
	return 2
}

func (l pluginLevel) priority() int {
	switch l {
	case levelPrivate:
		return 4
	case levelWorkspace:
		return 3
	case levelShared:
		return 2
	case levelGlobal:
		return 1
	}
	return 0
}

// challengerLevelWins 与后端 challengerWins 同口径(不含内置:内置不
// 在扫描范围内,由 resolvePluginLevel 单独处理)。
func challengerLevelWins(challenger, current pluginLevel) bool {
	if challenger.trust() != current.trust() {
		return challenger.trust() > current.trust()
	}
	return challenger.priority() > current.priority()
}

// pluginLevelFilter 是等级筛选:全部或某一级。
type pluginLevelFilter int

const (
	levelFilterAll pluginLevelFilter = iota
	levelFilterBuiltin
	levelFilterGlobal
	levelFilterShared
	levelFilterWorkspace
	levelFilterPrivate
	levelFilterUnknown
)

// pluginLevelFilters 是筛选胶囊的展示顺序与文案。
var pluginLevelFilters = []struct {
	Filter pluginLevelFilter
	Label  string
}{
	{levelFilterAll, "全部等级"},
	{levelFilterBuiltin, "内置"},
	{levelFilterGlobal, "全局"},
	{levelFilterShared, "编排"},
	{levelFilterWorkspace, "项目"},
	{levelFilterPrivate, "机器人"},
	{levelFilterUnknown, "未知"},
}

// matches 报告一行等级是否通过筛选。
func (f pluginLevelFilter) matches(l pluginLevel) bool {
	switch f {
	case levelFilterAll:
		return true
	case levelFilterBuiltin:
		return l == levelBuiltin
	case levelFilterGlobal:
		return l == levelGlobal
	case levelFilterShared:
		return l == levelShared
	case levelFilterWorkspace:
		return l == levelWorkspace
	case levelFilterPrivate:
		return l == levelPrivate
	case levelFilterUnknown:
		return l == levelUnknown
	}
	return true
}

// filterPluginRows 按等级筛选行(不改输入)。
func filterPluginRows(rows []pluginRow, f pluginLevelFilter) []pluginRow {
	if f == levelFilterAll {
		return rows
	}
	out := make([]pluginRow, 0, len(rows))
	for _, r := range rows {
		if f.matches(r.Level) {
			out = append(out, r)
		}
	}
	return out
}

// filterPluginRowsQuery 在等级筛选之上按名称/id/说明搜索
// (大小写不敏感,不改输入)。
func filterPluginRowsQuery(rows []pluginRow, f pluginLevelFilter, query string) []pluginRow {
	shown := filterPluginRows(rows, f)
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return shown
	}
	out := make([]pluginRow, 0, len(shown))
	for _, r := range shown {
		hay := strings.ToLower(r.ID + " " + r.Name + " " + pluginDisplayName(r.ID, r.Name) + " " + r.Description)
		if strings.Contains(hay, q) {
			out = append(out, r)
		}
	}
	return out
}

// pluginLevelDirs 是当前机器人上下文的四层外部插件目录;空串表示该层
// 不注入(无机器人、无工作区、编排未共享插件等)。
type pluginLevelDirs struct {
	Global    string
	Shared    string
	Workspace string
	Private   string
}

// key 是缓存键:机器人与四层目录任一变化都重扫。
func (d pluginLevelDirs) key(botID int) string {
	return strings.Join([]string{
		strconv.Itoa(botID), d.Global, d.Shared, d.Workspace, d.Private,
	}, "\x00")
}

// levelDirsForBot 按 supervisor 注入 ADA_RPC_PLUGIN_DIRS 的同一口径
// 推导四层目录:编排上下文取 LeaderID(任务克隆)或自己的编排,
// SharePlugins 关着就不注入编排层;普通成员常驻不带编排层。
func levelDirsForBot(a *app.App, b *app.Bot) pluginLevelDirs {
	dirs := pluginLevelDirs{Global: app.GlobalPluginsDir()}
	if a == nil || b == nil {
		return dirs
	}
	leaderID := b.LeaderID
	if leaderID == 0 && b.Orchestration != nil {
		leaderID = b.ID
	}
	if o := a.OrchestrationOf(leaderID); o != nil && o.SharePlugins {
		dirs.Shared = a.OrchPluginsDir(leaderID)
	}
	if ws := a.EffectiveWorkspace(b); ws != "" {
		dirs.Workspace = filepath.Join(ws, ".ada", "plugins")
	}
	dirs.Private = a.BotPluginsDir(b.ID)
	return dirs
}

// scanPluginLevels 扫描四层目录,返回 id -> 胜出等级。注入顺序与
// supervisor 一致(全局、编排、项目、机器人),冲突按裁决表定胜者。
func scanPluginLevels(dirs pluginLevelDirs) map[string]pluginLevel {
	out := map[string]pluginLevel{}
	layers := []struct {
		level pluginLevel
		dir   string
	}{
		{levelGlobal, dirs.Global},
		{levelShared, dirs.Shared},
		{levelWorkspace, dirs.Workspace},
		{levelPrivate, dirs.Private},
	}
	for _, layer := range layers {
		if layer.dir == "" {
			continue
		}
		for _, id := range scanPluginManifestIDs(layer.dir) {
			if cur, ok := out[id]; !ok || challengerLevelWins(layer.level, cur) {
				out[id] = layer.level
			}
		}
	}
	return out
}

// scanPluginManifestIDs 读一个插件目录集合里的清单 id,形态与后端
// LoadDir 一致:目录自身有 plugin.json 是单插件;直接子目录各有
// plugin.json 是集合;子目录都没有清单时再下探一层(分类目录)。
// kind:"ui" 的清单不进 agent 装配,跳过(与后端一致)。坏清单整目录
// 跳过(后端也是整目录跳过并报告;界面扫描只做标注,不重复报错)。
func scanPluginManifestIDs(root string) []string {
	if _, err := os.Stat(filepath.Join(root, "plugin.json")); err == nil {
		id, ok := readPluginManifestID(root)
		if !ok {
			return nil
		}
		return []string{id}
	}
	ids, found, bad := scanPluginChildren(root)
	if bad {
		return nil
	}
	if found {
		return ids
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, _, subBad := scanPluginChildren(filepath.Join(root, e.Name()))
		if subBad {
			return nil
		}
		ids = append(ids, sub...)
	}
	return ids
}

// scanPluginChildren 读 root 直接子目录里的清单 id;found 表示至少有
// 一个子目录带 plugin.json,bad 表示有坏清单(整目录跳过)。
func scanPluginChildren(root string) (ids []string, found, bad bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, false, false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
			continue
		}
		found = true
		id, ok := readPluginManifestID(dir)
		if !ok {
			return nil, true, true
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, found, false
}

// readPluginManifestID 读 dir/plugin.json 的 id;kind:"ui" 返回空 id
// 且 ok(跳过但不算坏),读/解析失败或 id 为空返回 !ok(坏清单)。
func readPluginManifestID(dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return "", false
	}
	var m struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return "", false
	}
	if m.Kind == "ui" {
		return "", true
	}
	id := strings.TrimSpace(m.ID)
	if id == "" {
		return "", false
	}
	return id, true
}

// registeredPluginLevels 是宿主登记的固定等级:随宿主分发、归全局级
// 的插件。扫描命中时以扫描为准(用户在机器人层放了同 id 是
// 高信任覆盖,标注应跟实际装配走);未命中时按登记标,不落到
// 「caps 报告过=内置」的兜底——index-helper 是全局级侧车工具,
// 不是内置,三态覆盖对它生效(见 docs/plugin-levels.md)。
// index-panel 是它的纯桌面 UI 面板:同样归全局级,且登记优先于
// 「内置 UI 按内置标」;但它不进 agent 装配,每机器人覆盖对它
// 不适用(overrideApplicable 对它恒假)。
var registeredPluginLevels = map[string]pluginLevel{
	app.IndexHelperPluginID: levelGlobal,
	"index-panel":           levelGlobal,
}

// resolvePluginLevel 定一行的等级标注,口径见文件头。scanned 是四层
// 目录扫描结果;source 是合并表的来源列。
func resolvePluginLevel(id string, source PluginSource, scanned map[string]pluginLevel) pluginLevel {
	// 内置 UI 永不被外部同 id 影子:扫描命中内置 UI 的 id 是被拒的那份,
	// 不采信;非内置的扫描命中优先于登记(index-helper 被机器人层覆盖时
	// 标注跟实际装配走)。
	if level, ok := scanned[id]; ok && !plugins.IsBuiltinUI(id) {
		return level
	}
	// 登记等级优先于内置标注:index-panel 随宿主发布但归全局级。
	if level, ok := registeredPluginLevels[id]; ok {
		return level
	}
	if plugins.IsBuiltinUI(id) {
		return levelBuiltin
	}
	if source.Has(SourceBot) {
		return levelBuiltin
	}
	return levelUnknown
}

// pluginOverrideState 是覆盖三态的界面状态:全局默认、机器人覆盖、
// 折算后的有效启停。纯逻辑,供行内三态胶囊与徽标共用。
type pluginOverrideState struct {
	GlobalEnabled    bool
	Override         app.PluginOverride
	EffectiveEnabled bool
}

func overrideState(globalEnabled bool, o app.PluginOverride) pluginOverrideState {
	effective := globalEnabled
	switch o {
	case app.OverrideOn:
		effective = true
	case app.OverrideOff:
		effective = false
	}
	return pluginOverrideState{GlobalEnabled: globalEnabled, Override: o, EffectiveEnabled: effective}
}

// label 是三态胶囊的选中项文案。
func (s pluginOverrideState) label() string {
	switch s.Override {
	case app.OverrideOn:
		return "仅此机器人开"
	case app.OverrideOff:
		return "仅此机器人关"
	default:
		return "跟随全局"
	}
}

// pluginRowBadges 是行头徽标:全局停用与机器人覆盖分开标,不把两层
// 意图压成一个「已停用」。hasBot 为假时只有全局层。
func pluginRowBadges(r pluginRow, hasBot bool) []string {
	var out []string
	if r.RobotPolicyMissing {
		out = append(out, "机器人模式降级")
	}
	if !r.Enabled {
		out = append(out, "全局已停用")
	}
	if hasBot {
		switch r.Override {
		case app.OverrideOn:
			out = append(out, "此机器人已开")
		case app.OverrideOff:
			out = append(out, "此机器人已关")
		}
	}
	return out
}

// overrideApplicable 报告这一行能不能设机器人覆盖:机器人 caps 报告
// 过的、或在四层外部目录里扫到的(agent 侧插件)。纯桌面插件设覆盖
// 没有意义,且把未装载 id 写进机器人停用集会让 agent 拒绝启动;
// index-panel 虽标全局级仍是纯桌面面板,不能因为等级 external
// 就给它开每机器人覆盖;混合型内置 UI(mcp-client)
// 有 agent 后端,caps 报告过时覆盖照常适用。
func overrideApplicable(r pluginRow) bool {
	if r.ID == "index-panel" {
		return false
	}
	// 三插件确认缺失、当前无覆盖且全局是开的时不给设覆盖:缺失
	// 原因在 preset/清单,把不存在的 id 写进停用集会让 agent 启动
	// 报「引用了不存在的插件」。全局已停用时缺失原因就是停用
	// 意图,id 真实存在,保留入口供单机器人重开;已有覆盖同理。
	if r.RobotPolicyMissing && r.Override == app.OverrideFollow && r.Enabled {
		return false
	}
	return r.Source.Has(SourceBot) || r.Level.external() || r.Override != app.OverrideFollow
}
