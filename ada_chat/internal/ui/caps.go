package ui

// 对话区右侧的「能力」抽屉:列出当前机器人装配的工具、插件,以及它看得见的技能,
// 点任意条目可以看该项的说明、参数/元数据与技能正文。
//
// 以前它是常驻布局里的一列,会一直占掉对话宽度;现在改成从右侧滑出的抽屉:
// 默认收起,打开时覆盖主区右侧、不抢输入焦点,消息区宽度不受影响。抽屉里仍然保留
// panel.right 的插件卡槽位，插件继续自己画卡，宿主只提供壳和滚动。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// capsDrawerWidth 是能力抽屉的目标宽度。旧插件卡按 238 自绘,现在抽屉给它
// 更充裕的空间；仍限制上限,避免大窗口里吃掉半个对话。
const capsDrawerWidth float32 = 520

// capsAvailable 报告能力抽屉是否可用:有机器人就有能力清单,插件卡也可能
// 自带内容(没有机器人时也要能显示,见 panel.right 的用例)。
func (u *UI) capsAvailable() bool {
	return u.botForSession(u.App.Current()) != nil || u.hasPluginSlot(plugin.SlotPanelRight)
}

// capsToggle 是标题栏右上角的抽屉开关。它总是画在整张对话卡的最右侧,
// 打开时正好位于抽屉上方,关闭后也仍留在这里。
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
		if u.capsOpen {
			u.capsDetail = ""
		}
	})
}

// capsDrawer 画右侧能力抽屉。它不占布局宽度，不铺遮罩，不抢主对话输入。
func (u *UI) capsDrawer(c *mui.Context) {
	if !u.capsOpen || !u.capsAvailable() {
		return
	}
	tk := theme.TokensOf(c)
	mui.Overlay(c, func() {
		// 抽屉从对话标题栏下方展开:标题栏右上角的开关仍可点击(不需要先找到
		// 抽屉自己的关闭按钮),也符合“侧栏从内容区滑出”的层级。
		panel := mui.Box(c).Absolute().Top(TitleBarHeight + chatHeaderHeight).Right(0).Bottom(0).
			WidthPercent(50).MinWidth(420).MaxWidth(capsDrawerWidth).
			Background(tk.BgElevated).TextColor(tk.Text).FontSize(tk.FontSize)
		panel.OnClick(func() {}) // 吃掉面板空白处的点击,不让它落到主对话
		panel.Border(1, tk.BorderSecondary)
		panel.Shadow(-6, 0, 16, 0, mui.RGBA(0, 0, 0, 0.08))
		panel.Shadow(-3, 0, 6, -4, mui.RGBA(0, 0, 0, 0.12))
		if panel.OverlayShortcut(0, mui.KeyEscape) {
			u.capsOpen = false
			u.capsDetail = ""
			c.Invalidate()
			return
		}
		panel.Children(func() {
			mui.Column(c).Fill().Children(func() {
				u.capsDrawerHeader(c, tk)
				mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
				if u.capsDetail != "" {
					u.capsDetailView(c, tk, u.capsDetail)
					return
				}
				u.capsDrawerBody(c, tk)
			})
		})
	})
}

// capsDrawerHeader 是抽屉顶部:标题与三个能力动作,最后是关闭按钮。
func (u *UI) capsDrawerHeader(c *mui.Context, tk *theme.Tokens) {
	mui.Row(c).Height(38).Shrink(0).Padding(spaceMD, spaceLG, spaceMD, space10).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(tk.TextSecondary)
		mui.Text(c, "能力").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
		mui.Text(c, "工具 · 技能 · 插件").FontSize(fontCaption).TextColor(tk.TextTertiary)
		mui.Spacer(c)
		u.sidebarIconButton(c, tk, lucide.RefreshCw(), "重新扫描技能", false, u.App.InvalidateSkills)
		u.sidebarIconButton(c, tk, lucide.ShieldCheck(), "技能自检", false, u.openSkillAuditDialog)
		u.sidebarIconButton(c, tk, lucide.Plus(), "新建技能", false, u.openSkillDialog)
		if action.ActionIcon(c, lucide.X(), small("关闭能力抽屉")).Clicked() {
			u.capsOpen = false
			u.capsDetail = ""
			c.Invalidate()
		}
	})
}

// capsDrawerBody 是能力列表本体;整条抽屉共用一个滚动区域，长列表也不会
// 把下面两个类目顶到看不见的位置。
func (u *UI) capsDrawerBody(c *mui.Context, tk *theme.Tokens) {
	mui.Scroll(c).Grow(1).Basis(0).Children(func() {
		mui.Column(c).Padding(spaceXL, space2XL, space2XL, space2XL).Gap(space2XL).Children(func() {
			if u.hasPluginSlot(plugin.SlotPanelRight) {
				u.pluginSlot(c, plugin.SlotPanelRight)
			}
			u.capsSections(c, tk)
		})
	})
}

// capsSections 是三个类目:工具与插件来自 agent 的 RPC hello 报告,
// 技能来自工作区的扫描(见 app.SkillsForBot)。
func (u *UI) capsSections(c *mui.Context, tk *theme.Tokens) {
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		return
	}
	// Caps 为 nil 表示 agent 还没报告(未启动,或对端不是 ada):显示「—」
	// 而不是 0,不然看起来像是「装配了 0 个工具」。
	tools, plugins := -1, -1
	if bot.Caps != nil {
		tools, plugins = len(bot.Caps.Tools), len(bot.Caps.Plugins)
	}
	u.capsSection(c, tk, "tools", "工具", lucide.Wrench(), tools,
		toolCapItems(bot),
		"agent 在 RPC hello 里报告的工具;机器人没启动时显示「—」",
		"这个机器人还没有工具。")
	u.capsSection(c, tk, "skills", "技能", lucide.Sparkles(), len(u.App.SkillsForBot(bot)),
		skillItems(u.App.SkillsForBot(bot)),
		"扫描工作区的 skills/、.ada/skills,以及组家目录与机器人家目录的 skills/;每个含 SKILL.md 的目录算一个",
		"没有技能:工作区没有 skills/ 目录,或下面没有 SKILL.md。")
	u.capsSection(c, tk, "plugins", "插件", lucide.Puzzle(), plugins,
		pluginCapItems(bot),
		"agent 进程装配的插件(fiber);机器人没启动时显示「—」",
		"这个机器人没有装配插件。")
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

// capsSection 是一个类目:标题行(图标、名字、数量)加一列明细。
// 标题行本身是开关:点一下收起该类目的明细,再点展开。
func (u *UI) capsSection(c *mui.Context, tk *theme.Tokens, key, label string, icon *mui.SVG, count int, items []capItem, hint, empty string) {
	open := u.capsSectionOpen(key)
	mui.Column(c).Gap(spaceMD).Children(func() {
		head := mui.ButtonBase(c).Label(label).Row().FillWidth().Gap(spaceMD).AlignItems(mui.Center).
			Padding(spaceXS, spaceSM, spaceXS, spaceXS).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
		if head.Hovered() {
			head.Background(tk.FillTertiary)
		}
		head.Children(func() {
			mui.Icon(c, icon).FontSize(13).TextColor(tk.TextTertiary)
			mui.Text(c, label).FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
			mui.Spacer(c)
			counter := "—"
			if count >= 0 {
				counter = strconv.Itoa(count)
			}
			display.Text(c, counter, display.TextProps{FontSize: fontCaption, Strong: count > 0})
			// 没有明细可折时不给箭头:点了也不会有变化。
			if len(items) > 0 {
				chevron := mui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(tk.TextTertiary)
				if *open {
					chevron.Rotate(180)
				} else {
					chevron.Rotate(0)
				}
			}
		})
		overlay.Tooltip(c, head, hint, overlay.TooltipProps{})
		if len(items) > 0 && head.Clicked() {
			*open = !*open
		}
		switch {
		case count < 0:
			// 没报告就是未知:说明为什么未知,而不是假装 0。
			u.capsNote(c, tk, "机器人没报告能力:它没启动,或者对端不是 ada。")
		case len(items) == 0:
			u.capsNote(c, tk, empty)
		case !*open:
			// 收起:只留标题行与数量,不发灰也不占位。
		default:
			mui.Column(c).Gap(spaceLG).Padding(0, spaceXS, spaceMD, 0).Children(func() {
				for _, it := range items {
					u.capsItem(c, tk, it)
				}
			})
		}
	})
}

// capsItem 画一条能力:名字、说明与查看明细/锁定动作。
func (u *UI) capsItem(c *mui.Context, tk *theme.Tokens, it capItem) {
	mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
			mui.Text(c, it.Name).FontSize(12).TextColor(tk.Text).SingleLine()
			if it.Desc != "" {
				display.Text(c, it.Desc, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Rows: 2})
			}
		})
		if it.SkillID != "" && it.HasMeta {
			icon, label := lucide.LockOpen(), "锁定后自检不会自动合并或归档"
			if it.Locked {
				icon, label = lucide.Lock(), "已锁定,点按解锁"
			}
			if action.ActionIcon(c, icon, small(label)).Clicked() {
				bot := u.botForSession(u.App.Current())
				if err := u.App.SetSkillLocked(bot, it.SkillScope, it.SkillID, !it.Locked); err != nil {
					feedback.ShowToast(c, feedback.ToastProps{Title: "锁定技能失败", Description: err.Error(), Type: feedback.ToastError})
				} else {
					c.Invalidate()
				}
			}
		}
		if it.DetailKey != "" {
			if action.ActionIcon(c, lucide.ChevronRight(), small("查看 "+it.Name+" 明细")).Clicked() {
				u.capsDetail = it.DetailKey
				c.Invalidate()
			}
		}
	})
}

// capsNote 是抽屉里的辅助说明。
func (u *UI) capsNote(c *mui.Context, tk *theme.Tokens, text string) {
	mui.Text(c, text).FontSize(fontCaption).LineHeight(1.45).TextColor(tk.TextTertiary)
}

// capsSectionOpen 返回某个类目的展开状态;类目默认展开，整抽屉由标题按钮打开后才展示。
func (u *UI) capsSectionOpen(key string) *bool {
	if u.capsLists == nil {
		u.capsLists = map[string]*bool{}
	}
	if p, ok := u.capsLists[key]; ok {
		return p
	}
	open := true
	u.capsLists[key] = &open
	return &open
}

// capsDetailView 在抽屉里显示一个工具/技能/插件的明细。返回按钮保留在
// 明细上方，不靠关闭整个抽屉才能回到能力列表。
func (u *UI) capsDetailView(c *mui.Context, tk *theme.Tokens, key string) {
	bot := u.botForSession(u.App.Current())
	mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		mui.Row(c).Height(38).Shrink(0).Padding(0, space10, 0, spaceXL).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			if action.Button(c, "← 返回能力列表", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.capsDetail = ""
				c.Invalidate()
				return
			}
			mui.Text(c, "能力明细").FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Scroll(c).Grow(1).Basis(0).Children(func() {
			mui.Column(c).Padding(spaceXL, space2XL, space2XL, space2XL).Gap(spaceXL).Children(func() {
				switch {
				case strings.HasPrefix(key, "tool:"):
					u.capToolDetail(c, tk, bot, strings.TrimPrefix(key, "tool:"))
				case strings.HasPrefix(key, "plugin:"):
					u.capPluginDetail(c, tk, bot, strings.TrimPrefix(key, "plugin:"))
				case strings.HasPrefix(key, "skill:"):
					rest := strings.TrimPrefix(key, "skill:")
					scope, id, ok := strings.Cut(rest, "/")
					if !ok {
						u.capsNote(c, tk, "技能明细参数不完整。")
						return
					}
					u.capSkillDetail(c, tk, bot, scope, id)
				default:
					u.capsNote(c, tk, "找不到这项能力的明细。")
				}
			})
		})
	})
}

// capDetailHeading 是明细页的标题区：名字 + 类型/说明副标题。
func capDetailHeading(c *mui.Context, tk *theme.Tokens, name, subtitle string) {
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Text(c, name).FontSize(17).FontWeight(600).TextColor(tk.Text)
		if subtitle != "" {
			mui.Text(c, subtitle).FontSize(fontCaption).TextColor(tk.TextTertiary)
		}
	})
}

// capDetailRow 是明细里的一行标签 + 值；空值不画，免得满屏“—”。
func capDetailRow(c *mui.Context, tk *theme.Tokens, label, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Text(c, label).FontSize(fontCaption).TextColor(tk.TextTertiary)
		mui.Text(c, value).FontSize(12).TextColor(tk.Text).LineHeight(1.5)
	})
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

// capToolDetail 显示工具说明、读写属性、超时、来源、标签与参数 schema。
func (u *UI) capToolDetail(c *mui.Context, tk *theme.Tokens, bot *app.Bot, name string) {
	detail, found := u.findToolCap(bot, name)
	if !found {
		detail = app.CapTool{Name: name}
	}
	capDetailHeading(c, tk, detail.Name, "工具")
	if detail.Summary != "" {
		capDetailRow(c, tk, "说明", detail.Summary)
	}
	readOnly := "否"
	if detail.ReadOnly {
		readOnly = "是"
	}
	capDetailRow(c, tk, "只读", readOnly)
	if detail.TimeoutMs > 0 {
		capDetailRow(c, tk, "超时", fmt.Sprintf("%s（%d ms）", time.Duration(detail.TimeoutMs)*time.Millisecond, detail.TimeoutMs))
	}
	capDetailRow(c, tk, "来源", detail.Source)
	if len(detail.Tags) > 0 {
		capDetailRow(c, tk, "标签", strings.Join(detail.Tags, " · "))
	}
	props, required := capSchemaProperties(detail.Input)
	if len(props) == 0 {
		if found && detail.Input == nil {
			u.capsNote(c, tk, "这个工具没有声明参数结构。")
		} else if !found {
			u.capsNote(c, tk, "旧版 agent 只报告了工具名，没有返回说明与参数 schema。")
		}
		return
	}
	mui.Text(c, "参数").FontSize(fontCaption).TextColor(tk.TextTertiary)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		meta := props[name]
		title := name
		if required[name] {
			title += "（必填）"
		}
		if typ := capSchemaType(meta["type"]); typ != "" {
			title += " · " + typ
		}
		desc := capSchemaString(meta["description"])
		mui.Column(c).Gap(spaceXS).Padding(spaceLG, space10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Children(func() {
			mui.Text(c, title).FontSize(12).FontWeight(500).TextColor(tk.Text)
			if desc != "" {
				mui.Text(c, desc).FontSize(fontCaption).TextColor(tk.TextSecondary).LineHeight(1.45)
			}
		})
	}
}

// capPluginDetail 显示 agent 已装配插件的清单元数据。
func (u *UI) capPluginDetail(c *mui.Context, tk *theme.Tokens, bot *app.Bot, id string) {
	detail, found := u.findPluginCap(bot, id)
	if !found {
		detail = app.CapPlugin{ID: id}
	}
	name := detail.Name
	if name == "" {
		name = id
	}
	capDetailHeading(c, tk, name, "机器人插件 · "+id)
	if detail.Description != "" {
		capDetailRow(c, tk, "说明", detail.Description)
	}
	capDetailRow(c, tk, "插件 ID", detail.ID)
	capDetailRow(c, tk, "版本", detail.Version)
	capDetailRow(c, tk, "类型", detail.Kind)
	capDetailRow(c, tk, "发布者", detail.Publisher)
	capDetailRow(c, tk, "信任等级", detail.Trust)
	if len(detail.Caps) > 0 {
		capDetailRow(c, tk, "能力", strings.Join(detail.Caps, " · "))
	}
	if len(detail.Provide) > 0 {
		capDetailRow(c, tk, "提供服务", strings.Join(detail.Provide, " · "))
	}
	if len(detail.Requires) > 0 {
		capDetailRow(c, tk, "必需依赖", strings.Join(detail.Requires, " · "))
	}
	if len(detail.Optional) > 0 {
		capDetailRow(c, tk, "可选依赖", strings.Join(detail.Optional, " · "))
	}
	if !found || (detail.Name == "" && detail.Version == "" && detail.Description == "" &&
		detail.Kind == "" && detail.Publisher == "" && detail.Trust == "" &&
		len(detail.Caps) == 0 && len(detail.Provide) == 0 && len(detail.Requires) == 0 && len(detail.Optional) == 0) {
		u.capsNote(c, tk, "当前 agent 只报告了插件 id，没有返回版本、描述等明细；升级 agent 后可查看。")
	}
}

// capSkillDetail 从 SKILL.md 读取技能正文与元数据。技能详情需要 scope+id:
// 同名技能可以同时存在于工作区、项目组与机器人私有目录。
func (u *UI) capSkillDetail(c *mui.Context, tk *theme.Tokens, bot *app.Bot, scope, id string) {
	detail, err := u.App.SkillDetail(bot, scope, id)
	if err != nil {
		capDetailHeading(c, tk, id, "技能")
		u.capsNote(c, tk, err.Error())
		return
	}
	capDetailHeading(c, tk, detail.Name, "技能 · "+detail.ID)
	if detail.Description != "" {
		capDetailRow(c, tk, "说明", detail.Description)
	}
	version := detail.Version
	if version == "" {
		version = "未标注"
	}
	capDetailRow(c, tk, "版本", version)
	capDetailRow(c, tk, "作用域", skillScopeLabel(detail.Scope))
	capDetailRow(c, tk, "来源", skillOriginLabel(detail.Origin))
	if detail.UsageCount > 0 {
		capDetailRow(c, tk, "使用", fmt.Sprintf("%d 次", detail.UsageCount))
	}
	if !detail.LastUsedAt.IsZero() {
		capDetailRow(c, tk, "最近使用", detail.LastUsedAt.Format("2006-01-02 15:04"))
	}
	if detail.HasMeta {
		if detail.Locked {
			capDetailRow(c, tk, "锁定", "已锁定（自检不会自动合并或归档）")
		} else {
			capDetailRow(c, tk, "锁定", "未锁定")
		}
	}
	capDetailRow(c, tk, "目录", detail.Dir)
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Text(c, "SKILL.md 正文").FontSize(fontCaption).TextColor(tk.TextTertiary)
		if strings.TrimSpace(detail.Body) == "" {
			u.capsNote(c, tk, "(没有正文)")
		} else {
			mui.Text(c, detail.Body).FontSize(12).TextColor(tk.Text).LineHeight(1.55)
		}
		if detail.Truncated {
			u.capsNote(c, tk, "正文过长，界面只展示前 128 KiB；完整内容请用 skill_show 读取。")
		}
	})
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
		case app.SkillScopeTeam:
			parts = append(parts, "项目组")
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
	case app.SkillScopeTeam:
		return "项目组"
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
