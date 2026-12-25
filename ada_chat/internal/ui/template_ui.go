package ui

// 角色的快速创建入口。角色卡片只负责把内置模板填进机器人草稿；
// 真正创建时由 App 按 Bot.Template 安装配套技能。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// roleTemplateGallery 是新建机器人表单里的五个内置角色卡片。
func (u *UI) roleTemplateGallery(c *mui.Context, tk *theme.Tokens) {
	list := app.BuiltinBotTemplates()
	if len(list) == 0 {
		return
	}
	desc := "挑一个起点快速填入名称、提示词与权限；创建后会自动安装配套技能，名称与工作目录仍可修改。"
	if t := u.App.BotTemplateByKey(u.botTemplateKey); t != nil && t.Builtin {
		desc = "已选 " + t.Name + "：" + t.Description + " 创建后自动安装配套技能，名称与工作目录仍可修改。"
	}
	mui.Column(c).Gap(spaceSM).Padding(0, 0, spaceXL, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		mui.Text(c, "角色模板").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
		mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
		mui.Row(c).Wrap().Gap(spaceMD).Children(func() {
			for _, t := range list {
				t := t
				selected := u.botTemplateKey == t.Key
				edge := tk.BorderSecondary
				if selected {
					edge = tk.PrimaryText
				}
				tile := mui.ButtonBase(c).Label("使用角色模板 "+t.Name).Row().
					Gap(5).AlignItems(mui.Center).Width(118).Padding(spaceMD, spaceMD).
					Radius(tk.BorderRadius).Cursor(mui.CursorPointer).Border(1, edge)
				if selected {
					tile.Background(tk.PrimaryBg)
				} else if tile.Hovered() {
					tile.Background(tk.PrimaryFillQuaternary)
				}
				tile.Children(func() {
					botAvatar(c, t.Icon, t.Color, 20)
					mui.Text(c, t.Name).FontSize(12).FontWeight(600).TextColor(tk.Text).SingleLine()
				})
				if tile.Clicked() {
					u.botTemplateKey = t.Key
					u.applyBotTemplate(t)
					c.Invalidate()
				}
			}
		})
	})
}
