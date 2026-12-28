package ui

// 对话区右侧的「能力」抽屉:列出当前机器人装配的工具、插件,以及它看得见的技能,
// 点任意条目可以看该项的说明、参数/元数据与技能正文。
//
// 默认收起。打开后在足够宽的窗口里停靠为真实布局列，与对话并排、互不遮挡；
// 普通/较窄窗口空间不足以同时舒适容纳两者时，退化为带遮罩的右侧侧页，明确
// 暂时盖住对话而不是裁切正文。两种形态共享同一面板内容与 panel.right 插件槽。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/plugins"
)

// capsDrawerWidth 是覆盖侧页形态的目标宽度。旧插件卡按 238 自绘,现在给它
// 更充裕的空间；仍限制上限,避免普通窗口里吃掉半个对话。
const capsDrawerWidth float32 = 520

const (
	// capsDockWidth 是宽屏停靠列宽度：440 DIP 足够放搜索框、能力名称/说明与
	// 32px 动作，同时给对话区保留主要视觉宽度。
	capsDockWidth float32 = 440
	// capsDockMinWindow 是切换为并排停靠的最小窗口宽度。1440 宽时扣除 240
	// 侧栏与 440 能力列仍余约 760 给对话；低于它继续用带遮罩的覆盖侧页，避免
	// 把对话压成难以阅读的窄条。也可理解为响应式断点，而不是用户设置。
	capsDockMinWindow float32 = 1440
)

// capsAvailable 报告能力抽屉是否可用:有机器人就有能力清单,插件卡也可能
// 自带内容(没有机器人时也要能显示,见 panel.right 的用例)。
func (u *UI) capsAvailable() bool {
	return u.botForSession(u.App.Current()) != nil || u.hasPluginSlot(plugin.SlotPanelRight)
}

// capsOnHostPage 报告当前主区是否已被设置/供应商/记忆/协作/插件整页接管。
// 能力栏属于当前对话工作区：这些页面显示时暂时不绘制它（状态仍保留，返回
// 对话后在宽屏自动恢复停靠列、普通窗口恢复覆盖侧页），避免在设置页或记忆页
// 上突兀叠一层遮罩，或让宽屏停靠列把二级页面挤成窄条。
func (u *UI) capsOnHostPage() bool {
	if u.settingsPageOpen || u.providerPageOpen || u.pluginListPage || u.memoryPage || u.collabPage || u.boardPage {
		return true
	}
	return u.Plugins != nil && u.Plugins.PageOwner() != "" && u.hasPluginSlot(plugins.SlotPageMain)
}

// capsToggle 是标题栏右上角的抽屉开关。它画在整张对话卡的最右侧;抽屉展开时
// 被抬高的抽屉盖住(用抽屉页头的「收起能力栏」关闭),收起后它仍留在这里。
func (u *UI) capsToggle(c *mui.Context, tk *theme.Tokens) {
	if !u.capsAvailable() {
		return
	}
	icon, label := lucide.PanelRightClose(), "收起能力栏"
	if !u.capsOpen {
		icon, label = lucide.PanelRightOpen(), "展开能力栏"
	}
	u.sidebarIconButton(c, tk, icon, label, u.capsOpen, func() {
		u.capsOpen = !u.capsOpen
		u.capsDetail = ""
		u.capsQuery = ""
	})
}

// capsDocked 报告当前帧是否用并排停靠列承载能力栏。设置/供应商/记忆/协作/
// 插件整页等主区已被其它页面接管时仍走覆盖侧页，避免在二级页面里挤压布局。
func (u *UI) capsDocked(c *mui.Context) bool {
	if !u.capsOpen || !u.capsAvailable() {
		return false
	}
	width, _ := c.Size()
	if width < capsDockMinWindow {
		return false
	}
	if u.capsOnHostPage() {
		return false
	}
	return true
}

// capsDock 是宽屏下的真实右侧列：作为主 Row 的第三列参与布局，对话卡自动
// 让出宽度。没有 Overlay、遮罩、阴影或假装悬浮；左缘 1px 分隔与顶部 54 DIP
// 页头同对话标题栏对齐，读起来是工作区的一部分而不是临时覆盖物。
func (u *UI) capsDock(c *mui.Context, tk *theme.Tokens) {
	mui.Column(c).Width(capsDockWidth).Shrink(0).FillHeight().MinWidth(0).MinHeight(0).
		Background(tk.BgContainer).BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary).
		Children(func() {
			u.capsContentView(c, tk, chatHeaderHeight)
		})
}

// capsDrawer 画较窄窗口的覆盖侧页形态。它不占布局宽度，用遮罩明确底层暂时
// 让位；能力栏内容与宽屏停靠列完全共用。
func (u *UI) capsDrawer(c *mui.Context) {
	if !u.capsOpen || !u.capsAvailable() {
		return
	}
	tk := theme.TokensOf(c)
	mui.Overlay(c, func() {
		// 右侧抽屉是盖在主内容上的临时侧页：用一层轻柔暖色遮罩明确「底层已
		// 暂时让位」，点击遮罩即可收起。没有遮罩时，被面板切掉半句的正文会
		// 与抽屉争抢注意，看起来像布局被裁坏。
		scrim := mui.Box(c).Absolute().Top(TitleBarHeight).Left(0).Right(0).Bottom(0).
			Background(tk.BgMask.Alpha(0.60))
		if scrim.Clicked() {
			u.capsOpen = false
			u.capsDetail = ""
			u.capsQuery = ""
			c.Invalidate()
		}
		// 抽屉从窗口标题栏下方就开始,和右侧主区页同高,不再等对话标题栏让出高度。
		// 打开时盖住对话标题栏右侧的能力开关;抽屉自己的「收起能力栏」按钮在页头右侧。
		panel := mui.Box(c).Absolute().Top(TitleBarHeight).Right(0).Bottom(0).
			WidthPercent(50).MinWidth(420).MaxWidth(capsDrawerWidth).
			Background(tk.BgElevated).TextColor(tk.Text).FontSize(tk.FontSize)
		panel.OnClick(func() {}) // 吃掉面板空白处的点击,不让它落到主对话
		panel.Border(1, tk.BorderSecondary)
		if panel.OverlayShortcut(0, mui.KeyEscape) {
			u.capsOpen = false
			u.capsDetail = ""
			u.capsQuery = ""
			c.Invalidate()
			return
		}
		panel.Children(func() {
			mui.Column(c).Fill().Children(func() {
				u.capsContentView(c, tk, 38)
			})
		})
	})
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
