package ui

// 对话区右侧的「能力」抽屉:列出当前机器人装配的工具、插件,以及它看得见的技能,
// 点任意条目可以看该项的说明、参数/元数据与技能正文。
//
// 默认收起。打开后在足够宽的窗口里停靠为真实布局列，与对话并排、互不遮挡；
// 普通/较窄窗口空间不足以同时舒适容纳两者时，退化为带遮罩的右侧侧页，明确
// 暂时盖住对话而不是裁切正文。两种形态共享同一面板内容与 panel.right 插件槽。

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"strconv"
	"strings"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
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

// capsDocked 报告当前帧是否用并排停靠列承载能力栏。设置/供应商/记忆/协作/
// 插件整页等主区已被其它页面接管时仍走覆盖侧页，避免在二级页面里挤压布局。
func (u *UI) capsDocked(c *hostui.Context) bool {
	if !u.capsOpen || !u.capsAvailable() || u.inspectorOpen {
		// 检查器打开时能力栏在页签内,不再另起停靠列。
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

// capsPush 帧内折算能力栏快照(停靠/抽屉共用内容,页头高随形态)。
func (u *UI) capsPush(c *hostui.Context, tk *theme.Tokens) {
	headerH := float32(38)
	if u.capsDocked(c) {
		headerH = chatHeaderHeight
	}
	u.capsContentView(c, tk, headerH)
}

// capsDockMount 挂宽屏停靠列:主 Row 第三列,左缘发丝线。
func (u *UI) capsDockMount() {
	br := u.capsBridge()
	ui.Column().Style(
		s.Width(capsDockWidth), s.NoShrink(true), s.Height(s.Fill),
		s.MinWidth(0), s.MinHeight(0),
		s.Dynamic(func() s.Attr {
			t := br.Tk.Get()
			return s.Of(s.Background(t.BgContainer),
				s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() { br.Builds++; br.view(u) })
}

// capsDrawerMount 挂覆盖侧页:遮罩点击/Esc 收起,面板吃点击。
func (u *UI) capsDrawerMount() {
	br := u.capsBridge()
	ui.Show(func() bool { return u.capsDrawerSig().Get() }, func() {
		ui.Overlay(func() {
			closeCaps := func() {
				u.capsOpen = false
				u.capsDetail = ""
				u.capsQuery = ""
				u.invalidateHost()
			}
			ui.Box().OnClick(closeCaps).Style(
				s.Position(s.Absolute), s.Top(TitleBarHeight), s.Left(0), s.Right(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					return s.Background(br.Tk.Get().BgMask.Alpha(0.60))
				}))
			ui.Box().OnClick(func() {}).
				OverlayShortcut(0, ui.KeyEscape, closeCaps).
				Style(
					s.Position(s.Absolute), s.Top(TitleBarHeight), s.Right(0), s.Bottom(0),
					s.Width(s.Percent(50)), s.MinWidth(420), s.MaxWidth(capsDrawerWidth),
					s.Dynamic(func() s.Attr {
						t := br.Tk.Get()
						return s.Of(s.Background(t.BgElevated), s.TextColor(t.Text),
							s.FontSize(t.FontSize),
							s.BorderWidth(s.Pad(1)), s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}),
				).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					br.Builds++
					br.view(u)
				})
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
