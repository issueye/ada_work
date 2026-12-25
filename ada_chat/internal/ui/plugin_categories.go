package ui

// 插件的展示分类。
//
// 分类是宿主展示层的归类,不改变插件契约(plugin.json 仍只有 id/name/slots/caps)。
// 插件抽屉与插件列表页共用这一张表:同一个插件在两处落在同一组。
// 未登记的第三方/新插件归入「其他」,不会因为没填分类就消失。

import (
	"github.com/issueye/ada_t"
)

// pluginDisplayName 是面向用户的内置插件短名。少数早期内置插件只有英文
// slug（mcp-client / session-stats）；界面主标签用清楚的中文用途名，原始 ID
// 仍保留在列表次行与悬停详情里，便于排查和配置。第三方插件继续用自带名称。
func pluginDisplayName(id, name string) string {
	switch id {
	case "mcp-client":
		return "MCP 服务"
	case "session-stats":
		return "会话用量"
	case "watch-policy":
		return "监听陪跑"
	case "watch-panel":
		return "监听"
	}
	if name != "" {
		return name
	}
	return id
}

// pluginCategory 是一个展示分组。
type pluginCategory struct {
	Key   string
	Label string
	Order int
}

var (
	pluginCategoryAssist      = pluginCategory{"assist", "对话与任务", 10}
	pluginCategoryAutomation  = pluginCategory{"automation", "集成与自动化", 20}
	pluginCategoryDiagnostics = pluginCategory{"diagnostics", "运行与诊断", 30}
	pluginCategoryOther       = pluginCategory{"other", "其他", 90}

	// pluginCategoryOrder 是分组展示顺序。
	pluginCategoryOrder = []pluginCategory{
		pluginCategoryAssist, pluginCategoryAutomation, pluginCategoryDiagnostics, pluginCategoryOther,
	}
)

// pluginCategoryID 把内置插件分到各自的类别。
func pluginCategoryOf(id string) pluginCategory {
	switch id {
	case "todo-panel", // 任务面板(对话内浮窗)
		"ask-helper",   // 提问与通知
		"review-panel", // 回顾浮窗
		"review-row",   // 回顾行
		"pet-buddy":    // 宠物伙伴(对话入口)
		return pluginCategoryAssist
	case "schedule-helper", // 定时任务
		"mcp-client", // MCP 服务器管理
		"rpc-link":   // 移动端 RPC 连接
		return pluginCategoryAutomation
	case "session-stats", // 上下文/缓存用量
		"bus-panel",       // 消息总线诊断
		"bus-helper",      // 总线助手
		"pty-console",     // PTY 控制台
		"computer-use",    // computer_use 操作记录
		"process-manager", // 受管进程管理
		"index-panel",     // 项目索引进程/模型/工作区状态
		"watch-panel",     // 监听面板(开关/阈值/事件流)
		"watch-policy":    // 单机器人监听规则(快路)
		return pluginCategoryDiagnostics
	default:
		return pluginCategoryOther
	}
}

// pluginTrayGroup 是插件抽屉里的一个分组(标题 + 图标列表)。
type pluginTrayGroup struct {
	Category pluginCategory
	Plugins  []adat.PluginInfo
}

// groupTrayPlugins 按分类聚合已装载插件;保留输入在组内的相对顺序。
func groupTrayPlugins(list []adat.PluginInfo) []pluginTrayGroup {
	buckets := make(map[string][]adat.PluginInfo, len(pluginCategoryOrder))
	for _, p := range list {
		c := pluginCategoryOf(p.ID)
		buckets[c.Key] = append(buckets[c.Key], p)
	}
	out := make([]pluginTrayGroup, 0, len(pluginCategoryOrder))
	for _, c := range pluginCategoryOrder {
		if items := buckets[c.Key]; len(items) > 0 {
			out = append(out, pluginTrayGroup{Category: c, Plugins: items})
		}
	}
	return out
}

// pluginRowGroup 是插件列表页里的一个分组。
type pluginRowGroup struct {
	Category pluginCategory
	Rows     []pluginRow
}

// groupPluginRows 按同一张分类表聚合插件列表行。
func groupPluginRows(rows []pluginRow) []pluginRowGroup {
	buckets := make(map[string][]pluginRow, len(pluginCategoryOrder))
	for _, r := range rows {
		c := pluginCategoryOf(r.ID)
		buckets[c.Key] = append(buckets[c.Key], r)
	}
	out := make([]pluginRowGroup, 0, len(pluginCategoryOrder))
	for _, c := range pluginCategoryOrder {
		if items := buckets[c.Key]; len(items) > 0 {
			out = append(out, pluginRowGroup{Category: c, Rows: items})
		}
	}
	return out
}

// pluginDescription 是列表行的一句说明:优先机器人 caps 的
// PluginDetails 描述,缺失时用宿主登记的内置说明兜底
// (watch-policy 的生成清单没有 description,不登记就认不出来)。
func pluginDescription(id, detail string) string {
	if detail != "" {
		return detail
	}
	switch id {
	case "watch-policy":
		return "单机器人监听规则(快路):只探索不写入、plan 停滞、写后未验证时注入纠正,事件桥回宿主展示"
	case "watch-panel":
		return "监听面板:每机器人开关、信号阈值、干预阶梯与快慢两路事件流"
	}
	return ""
}
