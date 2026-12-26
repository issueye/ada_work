package ui

// 对话区右侧的「能力」抽屉:列出当前机器人装配的工具、插件,以及它看得见的技能,
// 点任意条目可以看该项的说明、参数/元数据与技能正文。
//
// 默认收起。打开后在足够宽的窗口里停靠为真实布局列，与对话并排、互不遮挡；
// 普通/较窄窗口空间不足以同时舒适容纳两者时，退化为带遮罩的右侧侧页，明确
// 暂时盖住对话而不是裁切正文。两种形态共享同一面板内容与 panel.right 插件槽。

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
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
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
	if u.settingsPageOpen || u.providerPageOpen || u.pluginListPage || u.memoryPage || u.collabPage {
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
			u.capsDrawerHeader(c, tk, chatHeaderHeight)
			mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			if u.capsDetail != "" {
				u.capsDetailView(c, tk, u.capsDetail)
				return
			}
			u.capsDrawerBody(c, tk)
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
				u.capsDrawerHeader(c, tk, 38)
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

// capsDrawerHeader 是抽屉顶部:标题与能力动作,最后是关闭按钮。
// 桌面不提供手动新建技能:技能只由机器人/AGENT 经 skill_scaffold 等工具创建。
func (u *UI) capsDrawerHeader(c *mui.Context, tk *theme.Tokens, height float32) {
	mui.Row(c).Height(height).Shrink(0).Padding(spaceMD, spaceLG, spaceMD, space10).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(tk.TextSecondary)
		mui.Text(c, "能力").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
		mui.Spacer(c)
		// 与关闭键统一为 32×32 透明命中区；停靠列与覆盖侧页共用。
		if kit.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{Size: theme.Small, Title: "重新扫描技能"}).Clicked() {
			u.App.InvalidateSkills()
		}
		if kit.ActionIcon(c, lucide.ShieldCheck(), action.ActionIconProps{Size: theme.Small, Title: "技能自检"}).Clicked() {
			u.openSkillAuditDialog()
		}
		if kit.ActionIcon(c, lucide.X(), small("收起能力栏")).Clicked() {
			u.capsOpen = false
			u.capsDetail = ""
			u.capsQuery = ""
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

// capsTabSpec 是「工具 / 技能 / 插件」的一个标签页数据。
type capsTabSpec struct {
	label string
	icon  *mui.SVG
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

// capsSections 用标签页展示工具、技能与插件:工具与插件来自 agent 的 RPC hello
// 报告，技能来自工作区的扫描(见 app.SkillsForBot)。一次只画选中的那一类。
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
	skills := u.App.SkillsForBot(bot)
	tabs := []capsTabSpec{
		{
			label: "工具", icon: lucide.Wrench(), count: tools, unit: "个工具", items: toolCapItems(bot),
			hint:  "agent 在 RPC hello 里报告的工具;机器人没启动时显示「—」",
			empty: "这个机器人还没有工具。",
		},
		{
			label: "技能", icon: lucide.Sparkles(), count: len(skills), unit: "个技能", items: skillItems(skills),
			hint:  "扫描工作区的 skills/、.ada/skills,以及组家目录与机器人家目录的 skills/;每个含 SKILL.md 的目录算一个",
			empty: "没有技能:工作区没有 skills/ 目录,或下面没有 SKILL.md。",
		},
		{
			label: "插件", icon: lucide.Puzzle(), count: plugins, unit: "个运行插件", items: pluginCapItems(bot),
			hint:  "agent 进程装配的插件(fiber);机器人没启动时显示「—」",
			empty: "这个机器人没有装配插件。",
		},
	}
	if u.capsTab < 0 || u.capsTab >= len(tabs) {
		u.capsTab = 0
	}
	labels := make([]string, 0, len(tabs))
	icons := make([]*mui.SVG, 0, len(tabs))
	for _, tab := range tabs {
		labels = append(labels, tab.label)
		icons = append(icons, tab.icon)
	}
	if line := runtimeCommitLine(bot.Caps, app.Commit); line != "" {
		mui.Text(c, line)
	}
	onevraPageTabs(c, &u.capsTab, "能力分类", icons, labels)
	// 85 个工具 / 53 个组件时只靠滚动查找成本太高；搜索常显在页签下方，
	// 按名称、说明、标识符即时过滤当前类目，不改变机器人真实能力。
	kit.Input(c, &u.capsQuery, field.InputProps{
		Placeholder: "搜索名称、用途或标识符", Prefix: lucide.Search(),
	}).Label("搜索能力").FillWidth()
	u.capsTabContent(c, tk, tabs[u.capsTab])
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

// capsTabContent 画当前标签页：数量与说明、空态提示，或这一类的条目列表。
func (u *UI) capsTabContent(c *mui.Context, tk *theme.Tokens, tab capsTabSpec) {
	items := filterCapItems(tab.items, u.capsQuery)
	searching := strings.TrimSpace(u.capsQuery) != ""
	mui.Row(c).AlignItems(mui.Center).Gap(spaceSM).Children(func() {
		count := capsCountText(tab.count)
		if searching && tab.count >= 0 {
			count = strconv.Itoa(len(items)) + " / " + strconv.Itoa(tab.count)
		}
		if tab.count >= 0 {
			unit := tab.unit
			if unit == "" {
				unit = "个"
			}
			count += " " + unit
		}
		mui.Text(c, count).FontSize(fontCaption).TextColor(tk.TextTertiary)
		if tab.hint != "" {
			hintTip(c, tk, tab.hint)
		}
	})
	switch {
	case tab.count < 0:
		// 没报告就是未知:说明为什么未知,而不是假装 0。
		u.capsNote(c, tk, "机器人没报告能力:它没启动,或者对端不是 ada。")
	case searching && len(items) == 0:
		u.capsNote(c, tk, "没有匹配的能力。试试更短的名称、用途关键词，或清空搜索查看全部。")
	case len(items) == 0:
		u.capsNote(c, tk, tab.empty)
	default:
		mui.Column(c).Gap(spaceLG).Padding(0, spaceXS, spaceMD, 0).Children(func() {
			for _, it := range items {
				u.capsItem(c, tk, it)
			}
		})
	}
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

// capsItem 画一条能力:名字、说明与查看明细/锁定动作。
func (u *UI) capsItem(c *mui.Context, tk *theme.Tokens, it capItem) {
	mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
			mui.Text(c, it.Name).FontSize(fontLabel).FontWeight(500).TextColor(tk.Text).SingleLine()
			if it.Desc != "" {
				kit.Text(c, it.Desc, display.TextProps{Type: display.TextSecondary, FontSize: fontLabel, Rows: 2}).LineHeight(1.45)
			}
		})
		if it.SkillID != "" && it.HasMeta {
			icon, label := lucide.LockOpen(), "锁定后自检不会自动合并或归档"
			if it.Locked {
				icon, label = lucide.Lock(), "已锁定,点按解锁"
			}
			if kit.ActionIcon(c, icon, small(label)).Clicked() {
				bot := u.botForSession(u.App.Current())
				if err := u.App.SetSkillLocked(bot, it.SkillScope, it.SkillID, !it.Locked); err != nil {
					feedback.ShowToast(c, feedback.ToastProps{Title: "锁定技能失败", Description: err.Error(), Type: feedback.ToastError})
				} else {
					c.Invalidate()
				}
			}
		}
		if it.DetailKey != "" {
			if kit.ActionIcon(c, lucide.ChevronRight(), small("查看 "+it.Name+" 明细")).Clicked() {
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

// capsDetailView 在抽屉里显示一个工具/技能/插件的明细。返回按钮保留在
// 明细上方，不靠关闭整个抽屉才能回到能力列表。
func (u *UI) capsDetailView(c *mui.Context, tk *theme.Tokens, key string) {
	bot := u.botForSession(u.App.Current())
	mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		mui.Row(c).Height(38).Shrink(0).Padding(0, space10, 0, spaceXL).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			if kit.BackButton(c, "返回能力列表").Clicked() {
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

// capsMarkdownDoc 画 README.md / SKILL.md 的标题、查看方式切换与正文。
// 默认用 Markdown 视图，切到「源码查看」则原样显示；选择按文档 key 记住。
func (u *UI) capsMarkdownDoc(c *mui.Context, tk *theme.Tokens, key, heading, body string) {
	idx := 0
	if u.capsDocSource != nil && u.capsDocSource[key] {
		idx = 1
	}
	before := idx
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Row(c).FillWidth().Gap(spaceSM).AlignItems(mui.Center).Children(func() {
			mui.Text(c, heading).FontSize(fontCaption).TextColor(tk.TextTertiary)
			mui.Spacer(c)
			tabs := components.Tabs(c, &idx, components.TabsSegmented, "视图查看", "源码查看")
			tabs.List.Label("文档查看方式")
		})
		if idx != before {
			if u.capsDocSource == nil {
				u.capsDocSource = map[string]bool{}
			}
			u.capsDocSource[key] = idx == 1
			c.Invalidate()
		}
		if strings.TrimSpace(body) == "" {
			u.capsNote(c, tk, "(没有正文)")
			return
		}
		if idx == 1 {
			mui.Text(c, body).FontSize(12).TextColor(tk.Text).LineHeight(1.55)
			return
		}
		markdownView(c, body, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: 12})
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
		mui.Column(c).Gap(spaceXS).Padding(spaceLG, space10).Radius(tk.BorderRadiusSM).Background(tk.PrimaryFillQuaternary).Children(func() {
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
	if len(detail.Tools) > 0 {
		capDetailRow(c, tk, fmt.Sprintf("工具（%d）", len(detail.Tools)), strings.Join(detail.Tools, " · "))
	}
	if len(detail.Skills) > 0 {
		mui.Column(c).Gap(spaceXS).Children(func() {
			mui.Text(c, fmt.Sprintf("技能（%d）", len(detail.Skills))).FontSize(fontCaption).TextColor(tk.TextTertiary)
			for _, s := range detail.Skills {
				mui.Column(c).Gap(spaceXS).Children(func() {
					mui.Text(c, s.Name).FontSize(12).FontWeight(500).TextColor(tk.Text)
					if s.Description != "" {
						mui.Text(c, s.Description).FontSize(fontCaption).TextColor(tk.TextSecondary).LineHeight(1.45)
					}
				})
			}
		})
	}
	if strings.TrimSpace(detail.Readme) != "" {
		u.capsMarkdownDoc(c, tk, "plugin:"+id+"/readme", "README.md", detail.Readme)
	}
	if !found || (detail.Name == "" && detail.Version == "" && detail.Description == "" &&
		detail.Kind == "" && detail.Publisher == "" && detail.Trust == "" &&
		len(detail.Caps) == 0 && len(detail.Provide) == 0 && len(detail.Requires) == 0 && len(detail.Optional) == 0 &&
		len(detail.Tools) == 0 && len(detail.Skills) == 0 && detail.Readme == "") {
		u.capsNote(c, tk, "当前 agent 只报告了插件 id，没有返回版本、描述等明细；升级 agent 后可查看。")
	}
}

// capSkillDetail 从 SKILL.md 读取技能正文与元数据。技能详情需要 scope+id:
// 同名技能可以同时存在于工作区、编排与机器人私有目录。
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
	u.capsMarkdownDoc(c, tk, "skill:"+scope+"/"+id, "SKILL.md 正文", detail.Body)
	if detail.Truncated {
		u.capsNote(c, tk, "正文过长，界面只展示前 128 KiB；完整内容请用 skill_show 读取。")
	}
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
