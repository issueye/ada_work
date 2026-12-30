package ui

// 插件的展示分类。
//
// 分类是宿主展示层的归类,不改变插件契约(plugin.json 仍只有 id/name/slots/caps)。
// 插件抽屉与插件列表页共用这一张表:同一个插件在两处落在同一组。
// 未登记的第三方/新插件归入「其他」,不会因为没填分类就消失。

import (
	"ada_chat/internal/plugins"
)

// pluginDisplayName 是面向用户的内置插件短名。少数早期内置插件只有英文
// slug（mcp-client / session-stats）；界面主标签用清楚的中文用途名，原始 ID
// 仍保留在列表次行与悬停详情里，便于排查和配置。第三方插件继续用自带名称。
func pluginDisplayName(id, name string) string {
	switch id {
	case "mcp-client":
		return "MCP 服务器"
	case "session-stats":
		return "会话统计"
	case "reasoning-budget":
		return "思考预算"
	case "robot-dispatch":
		return "机器人派发"
	case "robot-tool-face":
		return "机器人工具面"
	case "completion-audit":
		return "回合核对"
	case "tool-discipline":
		return "工具纪律"
	case "turn-budget":
		return "单轮预算"
	case "validation-guide":
		return "验证闭环"
	case "tool-exposure":
		return "工具暴露"
	}
	if name != "" {
		return name
	}
	return id
}

// slotHumanName 把槽位名翻成用户能认的落点(列表槽位开关/
// 托盘 tooltip 用);原始槽位名仍留在技术详情里供排查。
func slotHumanName(slot string) string {
	switch slot {
	case "page.main":
		return "整页"
	case "drawer.right":
		return "右侧抽屉"
	case "window.main":
		return "独立窗口"
	case "window.pet":
		return "桌面宠物窗"
	case "dialog.layer":
		return "弹窗"
	case "chat.overlay.top_right":
		return "对话区浮卡"
	case "message.renderer":
		return "消息下方批注"
	case "sidebar.item":
		return "侧栏入口"
	case "composer.action":
		return "输入框旁动作"
	case "chat.header_action":
		return "会话头部动作"
	case "settings.tab":
		return "设置页签"
	case "command":
		return "输入区指令"
	case "bot.menu":
		return "机器人菜单项"
	case "panel.right":
		return "右侧信息栏"
	default:
		if len(slot) > 15 && slot[:15] == "composer.above." {
			return "输入框上方浮动区"
		}
		return slot
	}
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
		"a2ui-helper",  // A2UI 界面
		"review-panel", // 回顾浮窗
		"review-row",   // 回顾行
		"pet-buddy":    // 宠物伙伴(对话入口)
		return pluginCategoryAssist
	case "schedule-helper", // 定时任务
		"mcp-client", // MCP 服务器管理
		"rpc-link":   // 移动端 RPC 连接
		return pluginCategoryAutomation
	case "session-stats", // 会话统计投影
		"bus-panel",        // 消息总线诊断
		"bus-helper",       // 总线助手
		"pty-console",      // PTY 控制台
		"computer-use",     // computer_use 操作记录
		"process-manager",  // 受管进程管理
		"index-panel",      // 项目索引进程/模型/工作区状态
		"reasoning-budget": // 思考软预算降档
		return pluginCategoryDiagnostics
	case "robot-dispatch": // 机器人主轮派发纪律与转后台软闸
		return pluginCategoryDiagnostics
	case "robot-tool-face": // 机器人主轮工具面收窄与展开
		return pluginCategoryDiagnostics
	case "completion-audit": // 回合完成核对小结(经 turn-finalize 附加)
		return pluginCategoryDiagnostics
	case "tool-discipline": // 工具纪律按模式分流注入
		return pluginCategoryDiagnostics
	case "turn-budget": // 单轮预算分档软反馈
		return pluginCategoryDiagnostics
	case "validation-guide": // 验证命令发现与闭环说明注入
		return pluginCategoryDiagnostics
	case "tool-exposure": // 工具暴露裁剪与逃生口补齐
		return pluginCategoryDiagnostics
	default:
		return pluginCategoryOther
	}
}

// pluginTrayGroup 是插件抽屉里的一个分组(标题 + 图标列表)。
type pluginTrayGroup struct {
	Category pluginCategory
	Plugins  []plugins.PluginInfo
}

// groupTrayPlugins 按分类聚合已装载插件;保留输入在组内的相对顺序。
func groupTrayPlugins(list []plugins.PluginInfo) []pluginTrayGroup {
	buckets := make(map[string][]plugins.PluginInfo, len(pluginCategoryOrder))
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
// (reasoning-budget 的生成清单没有 description,不登记就认不出来)。
func pluginDescription(id, detail string) string {
	if detail != "" {
		return detail
	}
	switch id {
	case "mcp-client":
		return "管理 MCP 服务器配置（命令/URL、请求头、启停与连通测试），保存后重启机器人进程生效"
	case "schedule-helper":
		return "按 cron 定时在本机触发机器人任务（关窗后不再触发），可立即运行、启停与删除"
	case "reasoning-budget":
		return "思考软预算:本轮思考超预算后后续步逐级降档并明示,不停轮、不拒绝工具"
	case "robot-dispatch":
		return "机器人主轮快速派发纪律与转后台软提醒:超步数/时长阈值提醒异步派发,不停轮、不拒绝工具"
	case "robot-tool-face":
		return "机器人主轮默认工具面收窄为派发/计划/问答/只读速查,短任务经 declare_short_task 展开本轮工具面"
	case "completion-audit":
		return "回合收尾追加完成核对小结:核对改动/已知验证/plan 证据与契约引用,只明示不打回续跑"
	case "tool-discipline":
		return "工具纪律按机器人/AGENT/子代理模式分流注入 system 头部,存量旧纪律段自动以现行版为准不双份"
	case "turn-budget":
		return "单轮 token 预算软反馈:用量达 80%/100%/200% 分档注入收敛提示,不停轮、不拒绝工具"
	case "validation-guide":
		return "按工作区标记文件发现验证命令,机器人主轮注入【验证闭环】说明;只发现与说明,验证判定仍在宿主"
	case "tool-exposure":
		return "工具暴露裁剪:常用工具直接进 schema、其余走工具索引,tool_find/tool_exec 逃生口恒补齐;缺失时全暴露并明示降级"
	}
	return ""
}
