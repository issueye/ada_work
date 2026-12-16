package ui

// 对话区右侧的「能力」栏:列出当前机器人装配的工具、插件,以及它看得见的技能。
//
// 为什么从浮层改成栏:原来它是一张 Attach 在消息区右上角的卡,压着正文,
// 而且窄到每类只能放一行数字、名字要点开才看得见。它展示的是常驻信息
// (这个机器人有什么本事),应该占自己的一列,消息区按剩下的宽度排版。
//
// 栏里同时放 panel.right 的通用插件卡：插件仍旧自己画卡,宿主只提供列宽与滚动。
// 任务进度卡不在这里：它用对话消息区的 chat.overlay.top_right 浮层槽位。
//
// 收缩开关在对话标题栏右上角,图标就是「右侧栏」本身(PanelRight):展开时是
// 关闭态图标,收起后变成打开态,状态存在 UI.capsOpen。

import (
	"strconv"
	"strings"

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

// capsPanelWidth 是能力栏的宽度。插件卡按 238 自绘,左右各 12 的内边距正好
// 放得下,不用为了宿主这一列去改插件的卡片尺寸。
const capsPanelWidth float32 = 262

// capsListMaxHeight 是单个类目明细区的最大高度:工具动辄几十个,不封顶会把
// 下面两个类目整段推出视口。超出的部分在类目内部滚动,类目标题始终留在原位。
const capsListMaxHeight float32 = 196

// capsAvailable 报告这一栏该不该出现:有机器人就有能力清单,插件卡也可能
// 自带内容(没有机器人时也要能显示,见 panel.right 的用例)。
func (u *UI) capsAvailable() bool {
	return u.botForSession(u.App.Current()) != nil || u.hasPluginSlot(plugin.SlotPanelRight)
}

// capsToggle 是标题栏右上角的开关。它总是画在整张对话卡的最右侧,
// 所以展开时正好落在能力栏正上方,收起后也不会跟着消失。
func (u *UI) capsToggle(c *mui.Context, tk *theme.Tokens) {
	if !u.capsAvailable() {
		return
	}
	icon, label := lucide.PanelRightClose(), "收起能力栏"
	if !u.capsOpen {
		icon, label = lucide.PanelRightOpen(), "展开能力栏"
	}
	u.sidebarIconButton(c, tk, icon, label, u.capsOpen, func() { u.capsOpen = !u.capsOpen })
}

// capsSidebar 画右侧能力栏;收起、或者既没有机器人也没有插件卡时什么都不画。
func (u *UI) capsSidebar(c *mui.Context, tk *theme.Tokens) {
	if !u.capsOpen || !u.capsAvailable() {
		return
	}
	// 一条 1 DIP 的竖线就是栏的边界:对话卡本身已经有圆角和外框,
	// 这里再来一层卡片会显得套娃。
	mui.Box(c).Width(1).Shrink(0).Background(tk.BorderSecondary)
	mui.Column(c).Width(capsPanelWidth).Shrink(0).Background(tk.BgContainerSecondary).Children(func() {
		u.capsSidebarHeader(c, tk)
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Scroll(c).Grow(1).Basis(0).Children(func() {
			mui.Column(c).Padding(12, 10, 12, 14).Gap(16).Children(func() {
				if u.hasPluginSlot(plugin.SlotPanelRight) {
					u.pluginSlot(c, plugin.SlotPanelRight)
				}
				u.capsSections(c, tk)
			})
		})
	})
}

// capsSidebarHeader 是栏顶部:标题与两个动作。刷新与新建技能在这里,
// 因为它们本来就属于「能力」(扫描技能目录、往家目录写技能)。
func (u *UI) capsSidebarHeader(c *mui.Context, tk *theme.Tokens) {
	mui.Row(c).Height(38).Shrink(0).Padding(6, 8, 6, 12).Gap(6).AlignItems(mui.Center).Children(func() {
		mui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(tk.TextSecondary)
		mui.Text(c, "能力").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
		mui.Spacer(c)
		u.sidebarIconButton(c, tk, lucide.RefreshCw(), "重新扫描技能", false, u.App.InvalidateSkills)
		u.sidebarIconButton(c, tk, lucide.ShieldCheck(), "技能自检", false, u.openSkillAuditDialog)
		u.sidebarIconButton(c, tk, lucide.Plus(), "新建技能", false, u.openSkillDialog)
	})
}

// capsSections 是三个类目:工具与插件来自 agent 的 RPC initialize 报告,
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
		nameItems(toolNames(bot)),
		"agent 在 RPC initialize 里报告的工具;机器人没启动时显示「—」",
		"这个机器人还没有工具。")
	u.capsSection(c, tk, "skills", "技能", lucide.Sparkles(), len(u.App.SkillsForBot(bot)),
		skillItems(u.App.SkillsForBot(bot)),
		"扫描工作区的 skills/、.ada/skills,以及组家目录与机器人家目录的 skills/;每个含 SKILL.md 的目录算一个",
		"没有技能:工作区没有 skills/ 目录,或下面没有 SKILL.md。")
	u.capsSection(c, tk, "plugins", "插件", lucide.Puzzle(), plugins,
		nameItems(pluginNames(bot)),
		"agent 进程装配的插件(fiber);机器人没启动时显示「—」",
		"这个机器人没有装配插件。")
}

// capItem 是一条能力:名字 + 一句说明(工具与插件只有名字)。
type capItem struct {
	Name string
	Desc string
	// 技能条目额外带上 id/作用域与锁定状态,明细行才能提供「锁定」动作。
	SkillID    string
	SkillScope string
	HasMeta    bool
	Locked     bool
}

// capsSection 是一个类目:标题行(图标、名字、数量)加一列明细。
//
// 标题行本身是开关:点一下收起该类目的明细,再点展开。收起的意义是「三行就看完
// 有哪些东西」——工具几十个时,把工具折起来才能一眼看到技能与插件的数量。
func (u *UI) capsSection(c *mui.Context, tk *theme.Tokens, key, label string, icon *mui.SVG, count int, items []capItem, hint, empty string) {
	open := u.capsSectionOpen(key)
	mui.Column(c).Gap(6).Children(func() {
		head := mui.ButtonBase(c).Label(label).Row().FillWidth().Gap(6).AlignItems(mui.Center).
			Padding(2, 4, 2, 2).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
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
			display.Text(c, counter, display.TextProps{FontSize: 11, Strong: count > 0})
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
			mui.Scroll(c).MaxHeight(capsListMaxHeight).Children(func() {
				mui.Column(c).Gap(7).Padding(0, 2, 6, 0).Children(func() {
					for _, it := range items {
						u.capsItem(c, tk, it)
					}
				})
			})
		}
	})
}

// capsItem 画一条明细:名字一行,说明最多两行。
func (u *UI) capsItem(c *mui.Context, tk *theme.Tokens, it capItem) {
	mui.Row(c).Gap(4).AlignItems(mui.Center).Children(func() {
		mui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
			mui.Text(c, it.Name).FontSize(12).TextColor(tk.Text).SingleLine()
			if it.Desc != "" {
				display.Text(c, it.Desc, display.TextProps{Type: display.TextSecondary, FontSize: 11, Rows: 2})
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
	})
}

func (u *UI) capsNote(c *mui.Context, tk *theme.Tokens, text string) {
	mui.Text(c, text).FontSize(11).LineHeight(1.45).TextColor(tk.TextTertiary)
}

// capsSectionOpen 返回某个类目的展开状态;类目默认展开，整栏由标题按钮展开后才展示。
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

// nameItems 把工具/插件名包成条目。
func nameItems(names []string) []capItem {
	out := make([]capItem, 0, len(names))
	for _, n := range names {
		out = append(out, capItem{Name: n})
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
			SkillID: s.ID, SkillScope: s.Scope, HasMeta: s.HasMeta, Locked: s.Locked,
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

func toolNames(bot *app.Bot) []string {
	if bot.Caps == nil {
		return nil
	}
	return bot.Caps.Tools
}

func pluginNames(bot *app.Bot) []string {
	if bot.Caps == nil {
		return nil
	}
	return bot.Caps.Plugins
}
