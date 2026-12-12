package ui

import (
	"strconv"

	mui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// sidePanelWidth 是右侧信息栏的固定宽度:任务与能力两块浮窗共用,保证两张卡同宽。
const sidePanelWidth float32 = 238

// sidePanels 是对话区右上角的悬浮信息栏:插件卡在上、能力面板在下。
//
// 整栏 Attach 在右上角(不进布局),滚动消息时一直可见,也不挤动消息与输入框;
// 各张卡同宽、同右边缘,收缩后都变成靠右的窄条。
//
// 「有内容才画」只由两件事决定:有没有能力面板,以及有没有插件卡。
// 任务面板不再是专用位——它作为 panel.right 的普通插件卡出现,
// 「有没有计划」由 TodoCard 自己判断(没有计划就整卡不渲染)。
func (u *UI) sidePanels(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	hasCaps := s != nil && u.botForSession(s) != nil
	hasPluginCard := u.hasPluginSlot(plugin.SlotPanelRight)
	if !hasCaps && !hasPluginCard {
		return
	}
	stack := mui.Column(c).Width(sidePanelWidth).Gap(8).AlignItems(mui.End).ZIndex(2)
	stack.Children(func() {
		// panel.right 是通用位:插件自己画卡,宿主只保证宽度与排列顺序。
		// order 小的在前(任务面板 order=10)。
		if hasPluginCard {
			u.pluginSlot(c, plugin.SlotPanelRight)
		}
		u.capsPanel(c, tk)
	})
	stack.Attach(mui.AnchorTopRight, mui.AnchorTopRight).Top(8).Right(12)
}

// capsPanel 是悬浮信息栏里的能力面板:统计当前机器人拥有多少工具、技能与插件。
//
// 它由 sidePanels 放进右侧栏,本身不 Attach;面板可以收缩成一条只显示数字的宽条,
// 展开后每个类别可以展开名字列表。数据来源:工具/插件来自 agent 在 RPC initialize
// 里的能力清单,技能是工作区数据(skills/ 与 .ada/skills),见 app.Skills。
func (u *UI) capsPanel(c *mui.Context, tk *theme.Tokens) {
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		return
	}
	skills := u.App.SkillsForBot(bot)
	// Caps 为 nil 表示 agent 还没报告(未启动或对端不是 ada):显示「—」而不是 0。
	tools, plugins := -1, -1
	if bot.Caps != nil {
		tools, plugins = len(bot.Caps.Tools), len(bot.Caps.Plugins)
	}
	if !u.capsOpen {
		u.capsChip(c, tk, bot, tools, plugins, len(skills))
		return
	}
	u.capsCard(c, tk, bot, tools, plugins, skills)
}

// capsChip 是收缩后的窄条:只显示一行数字,点开恢复完整面板。
func (u *UI) capsChip(c *mui.Context, tk *theme.Tokens, bot *app.Bot, tools, plugins, skills int) {
	b := mui.ButtonBase(c).Label("能力").Row().Padding(6, 10).Gap(6).AlignItems(mui.Center).
		Cursor(mui.CursorPointer)
	bg := tk.BgElevated
	if b.Hovered() {
		bg = tk.FillTertiary
	}
	b.Background(bg).Border(1, tk.BorderSecondary).Radius(tk.BorderRadiusLG)
	b.Children(func() {
		mui.Icon(c, lucide.Boxes()).FontSize(13).TextColor(tk.TextSecondary)
		for i, part := range capsSummary(tools, plugins, skills) {
			if i > 0 {
				display.Text(c, "·", display.TextProps{Type: display.TextSecondary, FontSize: 11})
			}
			display.Text(c, part, display.TextProps{Type: display.TextSecondary, FontSize: 11})
		}
	})
	overlay.Tooltip(c, b, "点开查看工具、技能与插件的明细", overlay.TooltipProps{})
	if b.Clicked() {
		u.capsOpen = true
	}
}

// capsCard 是展开的面板:标题行 + 三个可展开的类目。
func (u *UI) capsCard(c *mui.Context, tk *theme.Tokens, bot *app.Bot, tools, plugins int, skills []app.SkillInfo) {
	edge := tk.Border
	if tk.Dark {
		edge = tk.BorderSecondary
	}
	card := mui.Column(c).Width(sidePanelWidth).Radius(tk.BorderRadiusLG).Border(1, edge).
		Background(tk.BgElevated).ZIndex(2).Clip().
		Shadow(0, 1, 2, 0, mui.RGBA(0, 0, 0, 0.04)).
		Shadow(0, 12, 32, 0, mui.RGBA(0, 0, 0, 0.08))
	card.Children(func() {
		mui.Row(c).Padding(9, 10, 9, 10).Gap(6).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.Boxes()).FontSize(14).TextColor(tk.TextSecondary)
			mui.Text(c, "能力").FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
			mui.Spacer(c)
			if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
				Size: theme.Small, Title: "新建技能",
			}).Clicked() {
				u.openSkillDialog()
			}
			if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
				Size: theme.Small, Title: "重新扫描技能",
			}).Clicked() {
				// 用 EffectiveWorkspace 而不是 bot.Workspace:项目组成员的技能读的是
				// 组基准工作区,按 Bot.Workspace 失效会清错缓存键(刷新看起来没反应)。
				u.App.InvalidateSkills()
			}
			if action.ActionIcon(c, lucide.ChevronRight(), action.ActionIconProps{
				Size: theme.Small, Title: "收起面板",
			}).Clicked() {
				u.capsOpen = false
			}
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Column(c).Padding(4, 4, 6, 4).Children(func() {
			u.capsRow(c, tk, "tools", "工具", lucide.Wrench(),
				toolNames(bot), tools, "agent 在 RPC initialize 里报告的工具;「—」表示机器人没报告(未启动或不是 ada)")
			u.capsRow(c, tk, "skills", "技能", lucide.Sparkles(),
				skillNames(skills), len(skills), "扫描项目目录的 skills/、.ada/skills,组家目录与机器人家目录的 skills/,每个含 SKILL.md 的目录算一个")
			u.capsRow(c, tk, "plugins", "插件", lucide.Puzzle(),
				pluginNames(bot), plugins, "agent 进程装配的插件(fiber);「—」表示机器人没报告(未启动或不是 ada)")
		})
	})

}

// capsRow 是一个类目:图标 + 名称 + 数量;点开显示名字列表。没有清单时不可展开。
func (u *UI) capsRow(c *mui.Context, tk *theme.Tokens, key, label string, icon *mui.SVG, items []string, count int, hint string) {
	open := u.capsRowOpen(key)
	b := mui.ButtonBase(c).Label(label).Row().FillWidth().Padding(6, 6).Gap(8).AlignItems(mui.Center).
		Cursor(mui.CursorPointer)
	if b.Hovered() {
		b.Background(tk.FillTertiary).Radius(tk.BorderRadiusSM)
	}
	counter := strconv.Itoa(count)
	if count < 0 {
		counter = "—"
	}
	b.Children(func() {
		mui.Icon(c, icon).FontSize(13).TextColor(tk.TextTertiary)
		mui.Text(c, label).FontSize(12).TextColor(tk.TextSecondary)
		mui.Spacer(c)
		display.Text(c, counter, display.TextProps{FontSize: 12, Strong: count >= 0})
		if len(items) > 0 {
			chevron := mui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(tk.TextTertiary)
			if *open {
				chevron.Rotate(180)
			} else {
				chevron.Rotate(0)
			}
		}
	})
	if len(items) > 0 && b.Clicked() {
		*open = !*open
	}
	overlay.Tooltip(c, b, hint, overlay.TooltipProps{})
	if !*open || len(items) == 0 {
		return
	}
	mui.Scroll(c).MaxHeight(168).Children(func() {
		mui.Column(c).Padding(0, 8, 8, 8).Gap(3).Children(func() {
			for _, name := range items {
				display.Text(c, name, display.TextProps{Type: display.TextSecondary, FontSize: 11, Rows: 1})
			}
		})
	})
}

// capsSummary 生成收缩条上的三段数字文案。
func capsSummary(tools, plugins, skills int) []string {
	label := func(name string, n int) string {
		if n < 0 {
			return name + " —"
		}
		return name + " " + strconv.Itoa(n)
	}
	return []string{label("工具", tools), label("技能", skills), label("插件", plugins)}
}

func (u *UI) capsRowOpen(key string) *bool {
	if u.capsLists == nil {
		u.capsLists = map[string]*bool{}
	}
	if p, ok := u.capsLists[key]; ok {
		return p
	}
	open := false
	u.capsLists[key] = &open
	return &open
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

func skillNames(skills []app.SkillInfo) []string {
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		name := s.Name
		if s.Description != "" {
			name += " · " + app.Clip(s.Description, 24)
		}
		// 作用域要能一眼看出来:私有只在这一个机器人身上生效,组技能全组共享。
		switch s.Scope {
		case app.SkillScopeBot:
			name += "（私有）"
		case app.SkillScopeTeam:
			name += "（项目组）"
		}
		out = append(out, name)
	}
	return out
}
