package ui

// 检查器能力页签内容(信息架构批2):当前机器人的技能、工具、
// 该机器人插件与记忆块入口,点任意条目看说明、参数/元数据与
// 技能正文;panel.right 插件槽同在能力页签。旧能力栏 440
// 停靠列/覆盖抽屉壳已整删,能力内容只在检查器内出现。

import (
	"strconv"
	"strings"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
)

// capsAvailable 报告能力页签是否有内容:有机器人就有能力清单,
// 插件卡也可能自带内容(没有机器人时也要能显示,见
// panel.right 的用例)。
func (u *UI) capsAvailable() bool {
	return u.botForSession(u.App.Current()) != nil || u.hasPluginSlot(plugin.SlotPanelRight)
}

// capsPush 帧内折算能力页签快照推送(检查器能力页签打开时)。
func (u *UI) capsPush(c *hostui.Context, tk *theme.Tokens) {
	u.capsContentView(c, tk)
}

// capsTabSpec 是「工具 / 技能 / 插件」的一个标签页数据。
type capsTabSpec struct {
	label string
	count int
	unit  string
	items []capItem
	hint  string
	empty string
}

// capsCountText 把能力数量翻成标签上的短文本；还没报告时保留「—」。
func capsCountText(count int) string {
	if count < 0 {
		return "—"
	}
	return strconv.Itoa(count)
}

// filterCapItems 返回与全部关键词（不区分大小写）匹配的能力项；空查询返回
// 原列表。匹配范围包含名称、说明与明细键，便于用工具 ID 或人话用途查找。
func filterCapItems(items []capItem, query string) []capItem {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(terms) == 0 {
		return items
	}
	out := make([]capItem, 0, len(items))
	for _, it := range items {
		haystack := strings.ToLower(strings.Join([]string{it.Name, it.Desc, it.DetailKey, it.SkillID, it.SkillScope}, " "))
		matched := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, it)
		}
	}
	return out
}

// capItem 是一条能力列表项:点击右侧箭头可查看明细。
type capItem struct {
	Name string
	Desc string
	// DetailKey 形如 tool:<name> / skill:<scope>/<id> / plugin:<id>。
	DetailKey string
	// 技能条目额外带上 id/作用域与锁定状态,明细行才能提供「锁定」动作。
	SkillID    string
	SkillScope string
	HasMeta    bool
	Locked     bool
}

func (u *UI) findToolCap(bot *app.Bot, name string) (app.CapTool, bool) {
	if bot == nil || bot.Caps == nil {
		return app.CapTool{}, false
	}
	for _, t := range bot.Caps.ToolDetails {
		if t.Name == name {
			return t, true
		}
	}
	return app.CapTool{}, false
}

func (u *UI) findPluginCap(bot *app.Bot, id string) (app.CapPlugin, bool) {
	if bot == nil || bot.Caps == nil {
		return app.CapPlugin{}, false
	}
	for _, p := range bot.Caps.PluginDetails {
		if p.ID == id {
			return p, true
		}
	}
	return app.CapPlugin{}, false
}

// nameItems 把名字包成条目。
func nameItems(names []string) []capItem {
	out := make([]capItem, 0, len(names))
	for _, n := range names {
		out = append(out, capItem{Name: n})
	}
	return out
}

// toolCapItems 把工具名字与 hello 里附带的说明拼成列表项。
func toolCapItems(bot *app.Bot) []capItem {
	if bot == nil || bot.Caps == nil {
		return nil
	}
	out := make([]capItem, 0, len(bot.Caps.Tools))
	for _, name := range bot.Caps.Tools {
		desc := ""
		for _, d := range bot.Caps.ToolDetails {
			if d.Name == name {
				desc = d.Summary
				break
			}
		}
		out = append(out, capItem{Name: name, Desc: desc, DetailKey: "tool:" + name})
	}
	return out
}

// pluginCapItems 把插件名字与 hello 里附带的说明拼成列表项。
func pluginCapItems(bot *app.Bot) []capItem {
	if bot == nil || bot.Caps == nil {
		return nil
	}
	out := make([]capItem, 0, len(bot.Caps.Plugins))
	for _, id := range bot.Caps.Plugins {
		name, desc := id, ""
		for _, d := range bot.Caps.PluginDetails {
			if d.ID == id {
				if d.Name != "" {
					name = d.Name
				}
				desc = d.Description
				break
			}
		}
		out = append(out, capItem{Name: name, Desc: desc, DetailKey: "plugin:" + id})
	}
	return out
}

// skillItems 把技能包成条目,并把作用域放在说明最前面:
// 私有技能只在这个机器人身上生效,组技能全组共享,这一点比描述更该先看到。
func skillItems(skills []app.SkillInfo) []capItem {
	out := make([]capItem, 0, len(skills))
	for _, s := range skills {
		parts := make([]string, 0, 4)
		switch s.Scope {
		case app.SkillScopeBot:
			parts = append(parts, "私有")
		case app.SkillScopeLeader:
			parts = append(parts, "编排共享")
		}
		if label := skillOriginLabel(s.Origin); label != "" {
			parts = append(parts, label)
		}
		if s.UsageCount > 0 {
			parts = append(parts, "用过 "+strconv.Itoa(s.UsageCount)+" 次")
		}
		if s.Description != "" {
			parts = append(parts, app.Clip(s.Description, 48))
		}
		out = append(out, capItem{
			Name: s.Name, Desc: strings.Join(parts, " · "),
			DetailKey: "skill:" + s.Scope + "/" + s.ID,
			SkillID:   s.ID, SkillScope: s.Scope, HasMeta: s.HasMeta, Locked: s.Locked,
		})
	}
	return out
}

// skillOriginLabel 是给用户看的来源短标签;unknown 不显示,免得每条旧技能都挂个「未知」。
func skillOriginLabel(origin string) string {
	switch origin {
	case app.SkillOriginRetrospect:
		return "回顾"
	case app.SkillOriginRole:
		return "角色"
	case app.SkillOriginUser:
		return "用户"
	case app.SkillOriginImport:
		return "导入"
	}
	return ""
}

func skillScopeLabel(scope string) string {
	switch scope {
	case app.SkillScopeBot:
		return "机器人私有"
	case app.SkillScopeLeader:
		return "编排共享"
	case app.SkillScopeWorkspace:
		return "项目工作区"
	}
	return scope
}

// capSchemaProperties 解析 JSON Schema 的 properties/required；兼容解码后的
// []any 与代码里直接写的 []string。
func capSchemaProperties(input map[string]any) (map[string]map[string]any, map[string]bool) {
	props := map[string]map[string]any{}
	required := map[string]bool{}
	if input == nil {
		return props, required
	}
	if raw, ok := input["properties"].(map[string]any); ok {
		for name, v := range raw {
			if m, ok := v.(map[string]any); ok {
				props[name] = m
			}
		}
	}
	switch raw := input["required"].(type) {
	case []any:
		for _, v := range raw {
			if s, ok := v.(string); ok {
				required[s] = true
			}
		}
	case []string:
		for _, s := range raw {
			required[s] = true
		}
	}
	return props, required
}

func capSchemaString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func capSchemaType(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " | ")
	case []string:
		return strings.Join(t, " | ")
	default:
		return capSchemaString(v)
	}
}

// runtimeCommitLine 核对 agent 运行时提交与桌面提交:一致只报运行时
// 提交;不一致或旧运行时不报时明示——Go 内置插件(agent-loop、
// ada:prompt shim 等)编译在 ada.exe 里,只换桌面与 plugins 不换
// 运行时,修复不会生效(2026-12-26 缓存骤降实证)。桌面无提交戳
// (本地构建)时不误报,只报运行时提交。
func runtimeCommitLine(caps *app.Capabilities, desktopCommit string) string {
	if caps == nil {
		return ""
	}
	if caps.RuntimeCommit == "" {
		return "Agent 运行时未报告提交(旧版 ada.exe):请与桌面同批换新,否则内置插件修复不生效"
	}
	ver := ""
	if caps.RuntimeVersion != "" {
		ver = "版本 " + caps.RuntimeVersion + " · "
	}
	if desktopCommit != "" && caps.RuntimeCommit != desktopCommit {
		return "Agent 运行时" + ver + "提交 " + caps.RuntimeCommit + " 与桌面 " + desktopCommit + " 不一致:请同批换新 ada.exe"
	}
	return "Agent 运行时" + ver + "提交 " + caps.RuntimeCommit
}
