package ui

import (
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
)

// openPluginList 打开插件列表弹窗,并收起用户 Popover 与其它设置弹窗。
func (u *UI) openPluginList() {
	u.userMenu = false
	u.settingsUp, u.agentUp, u.providerUp = false, false, false
	u.pluginListUp = true
}

// pluginListDialog 是只读的插件列表:
// 上半部分是本机已装载的桌面 UI 插件(槽位/能力),下半部分是当前机器人进程
// 在 ACP initialize 里报告的 agent 插件(工具/策略/执行层)。
func (u *UI) pluginListDialog(c *mui.Context) {
	_ = feedback.Modal(c, &u.pluginListUp, feedback.ModalProps{
		Title: "插件列表", Width: 680, NoFooter: true,
	}, func() { u.pluginListBody(c) })
}

func (u *UI) pluginListBody(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Column(c).Gap(18).Children(func() {
		u.desktopPluginSection(c, tk)
		u.agentPluginSection(c, tk)
	})
}

// pluginSectionTitle 是一组插件的标题行与说明。
func pluginSectionTitle(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, title string, count int, desc string) {
	mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
		mui.Icon(c, icon).FontSize(14).TextColor(tk.TextSecondary)
		mui.Text(c, title).FontSize(13).FontWeight(600).TextColor(tk.Text)
		display.Tag(c, strconv.Itoa(count), display.TagProps{
			Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
		})
	})
	if desc != "" {
		mui.Text(c, desc).FontSize(11).TextColor(tk.TextTertiary)
	}
}

func (u *UI) desktopPluginSection(c *mui.Context, tk *theme.Tokens) {
	if u.Plugins == nil {
		pluginSectionTitle(c, tk, lucide.Monitor(), "桌面插件", 0, "插件宿主没有启动;本机 UI 插件不可用。")
		return
	}
	plugins := u.Plugins.Plugins()
	pluginSectionTitle(c, tk, lucide.Monitor(), "桌面插件", len(plugins),
		"本机装载的 UI 插件:决定侧栏、输入框、任务/能力等槽位能画出什么。")
	if len(plugins) == 0 {
		mui.Text(c, "没有已装载的桌面插件。").FontSize(12).TextColor(tk.TextTertiary)
		return
	}
	mui.Column(c).Gap(6).Children(func() {
		for _, p := range plugins {
			name := p.Name
			if strings.TrimSpace(name) == "" {
				name = p.ID
			}
			card := mui.Column(c).Gap(3).Padding(8, 10).Radius(tk.BorderRadiusSM).
				Background(tk.FillTertiary)
			card.Children(func() {
				mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
					mui.Icon(c, lucide.Puzzle()).FontSize(14).TextColor(tk.TextSecondary)
					mui.Text(c, name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine()
					mui.Text(c, "#"+p.ID).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
					mui.Spacer(c)
					if p.Version != "" {
						display.Tag(c, p.Version, display.TagProps{
							Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
						})
					}
				})
				if slots := slotText(p.Slots); slots != "" {
					display.Text(c, "槽位 "+slots, display.TextProps{
						Type: display.TextSecondary, FontSize: 11,
					})
				}
				if caps := strings.Join(p.Capabilities, " · "); caps != "" {
					display.Text(c, "能力 "+caps, display.TextProps{
						Type: display.TextSecondary, FontSize: 11,
					})
				}
			})
		}
	})
}

func (u *UI) agentPluginSection(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	bot := (*app.Bot)(nil)
	if s != nil {
		bot = u.botForSession(s)
	}
	if bot == nil {
		pluginSectionTitle(c, tk, lucide.Bot(), "机器人插件", 0,
			"当前对话还没有绑定机器人;选择一条机器人对话后再看。")
		return
	}
	if bot.Caps == nil {
		pluginSectionTitle(c, tk, lucide.Bot(), "机器人插件", 0,
			"机器人进程未启动,或对端不是 ada/没有报告能力;启动进程后这里会列出 ACP 报告的插件。")
		return
	}
	pluginSectionTitle(c, tk, lucide.Bot(), "机器人插件", len(bot.Caps.Plugins),
		"机器人「"+bot.Name+"」进程装配的插件(fiber),决定工具、策略与执行层;来自 ACP initialize。")
	mui.Text(c, "工具 "+strconv.Itoa(len(bot.Caps.Tools))+" 个 · 插件 "+strconv.Itoa(len(bot.Caps.Plugins))+" 个").
		FontSize(11).TextColor(tk.TextTertiary)
	mui.Row(c).Gap(4).Wrap().Children(func() {
		for _, id := range bot.Caps.Plugins {
			display.Tag(c, id, display.TagProps{
				Variant: display.TagOutlined, Color: display.TagGray, Size: theme.Small,
			})
		}
	})
}

// slotText 把槽位贡献压成「slot/component」一行;没有槽位返回空串。
func slotText(slots []plugin.Contribution) string {
	parts := make([]string, 0, len(slots))
	for _, s := range slots {
		v := s.Slot
		if s.Component != "" {
			v += "/" + s.Component
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}
