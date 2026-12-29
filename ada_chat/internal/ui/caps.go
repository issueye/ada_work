package ui

// 能力弹窗内容:当前机器人可用能力汇总行、consent
// 待确认横幅、搜索、三分类(技能/工具/插件)计数页签与
// 计数行、带标签的行清单,点任意条目看说明、参数/元数据
// 与技能正文;panel.right 插件槽同在能力页签。插件行开关
// 只改当前机器人三态覆盖、consent 决定与插件管理页共用
// 同一真相源(pluginRows/setPluginOverride/
// decidePluginConsent),不另造一套。技能/工具无禁用机制,
// 不假造开关。旧能力栏 440 停靠列/覆盖抽屉壳已整删,
// 能力内容只在能力弹窗内出现(对话菜单进入)。

import (
	"strconv"
	"strings"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
)

// capsAvailable 报告能力弹窗是否有内容:有机器人就有能力清单,
// 插件卡也可能自带内容(没有机器人时也要能显示,见
// panel.right 的用例)。
func (u *UI) capsAvailable() bool {
	return u.botForSession(u.App.Current()) != nil || u.hasPluginSlot(plugin.SlotPanelRight)
}

// capsPush 帧内折算能力快照推送(能力弹窗打开时)。
func (u *UI) capsPush(c *hostui.Context, tk *theme.Tokens) {
	u.capsContentView(c, tk)
}

// capsTabSpec 是「工具 / 技能 / 插件」的一个标签页数据。
type capsTabSpec struct {
	label string
	count int
	unit  string
	items []capItem
	// hint 是计数行右文案;empty/emptySub 是空状态标题与
	// 下一步;footnote 是清单下说明行。
	hint     string
	empty    string
	emptySub string
	footnote string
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
		words := []string{it.Name, it.Desc, it.DetailKey, it.SkillID, it.SkillScope, it.PluginID}
		for _, tag := range it.Tags {
			words = append(words, tag.Label)
		}
		haystack := strings.ToLower(strings.Join(words, " "))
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

// capTag 是行内标签(作用域/等级/需确认等);Warn 走琥珀
// 语义色(需确认),其余中性。
type capTag struct {
	Label string
	Warn  bool
}

// capItem 是一条能力列表项:点击右侧箭头可查看明细。
type capItem struct {
	Name string
	Desc string
	Tags []capTag
	// DetailKey 形如 tool:<name> / skill:<scope>/<id> / plugin:<id>。
	DetailKey string
	// 技能条目额外带上 id/作用域与锁定状态,明细行才能提供「锁定」动作。
	SkillID    string
	SkillScope string
	HasMeta    bool
	Locked     bool
	// 插件条目:开关只改当前机器人三态覆盖,SwitchOn 是
	// 折算后的有效启停(overrideState 口径);ConsentPending
	// 时 Note 明示开启后仍需同意+去确认入口。技能/工具
	// HasSwitch 恒假,不假造禁用开关。
	PluginID       string
	HasSwitch      bool
	SwitchOn       bool
	ConsentPending bool
	Note           string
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

// toolCapTags 把工具声明标签折成行内标签:只认声明,不按
// 工具名猜——需确认(confirm/approval/需确认)琥珀标,
// 工作台(workbench/工作台)中性标;其余标签只在明细里列。
func toolCapTags(tags []string) []capTag {
	var out []capTag
	seen := map[string]bool{}
	for _, t := range tags {
		var tag capTag
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "confirm", "approval", "需确认":
			tag = capTag{Label: "需确认", Warn: true}
		case "workbench", "工作台":
			tag = capTag{Label: "工作台"}
		default:
			continue
		}
		if !seen[tag.Label] {
			seen[tag.Label] = true
			out = append(out, tag)
		}
	}
	return out
}

// toolCapDesc 是工具行说明:描述 · 只读/非只读 · 超时 ·
// 来源。旧 agent 只报名字时不编造任何一段(明细里明示)。
func toolCapDesc(d app.CapTool, found bool) string {
	if !found {
		return ""
	}
	parts := make([]string, 0, 4)
	if d.Summary != "" {
		parts = append(parts, d.Summary)
	}
	if d.ReadOnly {
		parts = append(parts, "只读")
	} else {
		parts = append(parts, "非只读")
	}
	if d.TimeoutMs > 0 {
		parts = append(parts, "超时 "+capTimeoutLabel(d.TimeoutMs))
	}
	if d.Source != "" {
		parts = append(parts, "来源 "+d.Source)
	}
	return strings.Join(parts, " · ")
}

// capTimeoutLabel 把毫秒超时翻成人话(120 秒/2 分钟口径:
// 整分钟报分钟,其余报秒,不足 1 秒报毫秒)。
func capTimeoutLabel(ms int64) string {
	switch {
	case ms >= 60000 && ms%60000 == 0:
		return strconv.FormatInt(ms/60000, 10) + " 分钟"
	case ms >= 1000:
		return strconv.FormatInt((ms+999)/1000, 10) + " 秒"
	default:
		return strconv.FormatInt(ms, 10) + " ms"
	}
}

// toolCapItems 把工具名字与 hello 里附带的明细拼成列表项。
func toolCapItems(bot *app.Bot) []capItem {
	if bot == nil || bot.Caps == nil {
		return nil
	}
	details := map[string]app.CapTool{}
	for _, d := range bot.Caps.ToolDetails {
		details[d.Name] = d
	}
	out := make([]capItem, 0, len(bot.Caps.Tools))
	for _, name := range bot.Caps.Tools {
		d, found := details[name]
		out = append(out, capItem{
			Name: name, Desc: toolCapDesc(d, found),
			Tags: toolCapTags(d.Tags), DetailKey: "tool:" + name,
		})
	}
	return out
}

// capsTrustLabel 把插件信任等级翻成人话;未知原样展示不吞。
func capsTrustLabel(trust string) string {
	switch trust {
	case "builtin":
		return "内置"
	case "official":
		return "官方"
	case "verified":
		return "已验证"
	case "third-party":
		return "第三方"
	}
	return trust
}

// pluginSwitchOverride 是能力页开关拨动后写回的三态覆盖:
// 开关只表达有效启停,写回时尽量回到跟随全局——全局已开
// 时拨开=跟随全局,全局已关时拨关=跟随全局,反之才写
// 仅此机器人开/关。三态本身与插件管理页同一真相源
// (setPluginOverride),管理页三胶囊可随时改回任意一态。
func pluginSwitchOverride(globalEnabled, wantOn bool) app.PluginOverride {
	if wantOn == globalEnabled {
		return app.OverrideFollow
	}
	if wantOn {
		return app.OverrideOn
	}
	return app.OverrideOff
}

// pluginCapItems 是能力页插件清单:与插件管理页同一份
// pluginRows 合并表,只留与当前机器人有关的(机器人侧
// 装配/设了覆盖/有待同意申请),桌面纯 UI 插件不进能力
// 页。覆盖关掉或待同意未挂载的插件不在 caps 里,也要
// 列出来才能拨回/去确认。开关有效态认 overrideState。
func (u *UI) pluginCapItems(bot *app.Bot) []capItem {
	if bot == nil {
		return nil
	}
	rows, rowBot, _ := u.pluginRows()
	if rowBot == nil || rowBot.ID != bot.ID {
		return nil
	}
	details := map[string]app.CapPlugin{}
	if bot.Caps != nil {
		for _, d := range bot.Caps.PluginDetails {
			details[d.ID] = d
		}
	}
	var out []capItem
	for _, r := range rows {
		if !r.Source.Has(SourceBot) && r.Override == app.OverrideFollow &&
			r.Consent == nil {
			continue
		}
		// 三插件补行:确认缺失的进能力页明示降级,未知/预计在场
		// 的不进可用能力清单与计数(插件列表页仍恒有行)。
		if r.RobotPolicySynthetic && !r.RobotPolicyMissing {
			continue
		}
		d := details[r.ID]
		it := capItem{
			Name: r.Name, DetailKey: "plugin:" + r.ID, PluginID: r.ID,
			HasSwitch:      overrideApplicable(r),
			SwitchOn:       overrideState(r.Enabled, r.Override).EffectiveEnabled,
			ConsentPending: r.Consent != nil,
		}
		if r.RobotPolicyMissing {
			it.Tags = append(it.Tags, capTag{Label: "机器人模式降级", Warn: true})
		}
		if r.Consent != nil {
			it.Tags = append(it.Tags, capTag{Label: "需确认", Warn: true})
		} else {
			it.Tags = append(it.Tags, capTag{Label: r.Level.Label()})
		}
		if d.Trust != "" {
			it.Tags = append(it.Tags,
				capTag{Label: "信任：" + capsTrustLabel(d.Trust)})
		}
		switch r.Override {
		case app.OverrideOn:
			it.Tags = append(it.Tags, capTag{Label: "本机器人覆盖：开"})
		case app.OverrideOff:
			it.Tags = append(it.Tags, capTag{Label: "本机器人覆盖：关"})
		}
		if !r.Enabled && r.Override == app.OverrideFollow {
			it.Tags = append(it.Tags, capTag{Label: "全局已停用"})
		}
		parts := make([]string, 0, 4)
		if r.Description != "" {
			parts = append(parts, r.Description)
		}
		if r.Version != "" {
			parts = append(parts, "v"+strings.TrimPrefix(r.Version, "v"))
		}
		if len(d.Tools) > 0 {
			parts = append(parts, "提供 "+strings.Join(d.Tools, "、")+" 工具")
		}
		if r.Consent != nil {
			parts = append(parts, "权限申请待确认，同意前不挂载")
			it.Note = "开启后仍需先同意权限申请。"
		}
		if r.RobotPolicyMissing && r.RobotPolicyNote != "" {
			parts = append(parts, r.RobotPolicyNote)
		}
		it.Desc = strings.Join(parts, " · ")
		out = append(out, it)
	}
	return out
}

// skillItems 把技能包成条目:作用域走标签(机器人私有/
// 项目工作区/编排共享),说明行是描述 · 来源 · 用过次数
// (锁定再加已锁定)。技能无启用开关,不带开关。
func skillItems(skills []app.SkillInfo) []capItem {
	out := make([]capItem, 0, len(skills))
	for _, s := range skills {
		parts := make([]string, 0, 4)
		if s.Description != "" {
			parts = append(parts, app.Clip(s.Description, 64))
		}
		if label := skillOriginLabel(s.Origin); label != "" {
			parts = append(parts, label)
		}
		if s.UsageCount > 0 {
			parts = append(parts, "用过 "+strconv.Itoa(s.UsageCount)+" 次")
		}
		if s.Locked {
			parts = append(parts, "已锁定")
		}
		out = append(out, capItem{
			Name: s.Name, Desc: strings.Join(parts, " · "),
			Tags:      []capTag{{Label: skillScopeLabel(s.Scope)}},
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
