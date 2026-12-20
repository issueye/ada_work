package ui

// 角色与项目组的快速创建入口。
//
// 角色卡片只负责把内置模板填进机器人草稿；真正创建时由 App 按 Bot.Template
// 安装配套技能。项目组模板则交给 App.CreateTeamFromTemplate 统一创建或复用组员，
// 界面不自己拼一串容易半失败的 AddBot/CreateTeam 调用。

import (
	"strings"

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

// teamTemplateCards 是新建项目组时的一键组队入口。
func teamTemplateCards(c *mui.Context, tk *theme.Tokens, picked string, choose func(app.TeamTemplate)) {
	list := app.BuiltinTeamTemplates()
	if len(list) == 0 {
		return
	}
	mui.Column(c).Gap(spaceSM).Padding(0, 0, spaceXL, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		mui.Text(c, "从模板开始").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
		mui.Text(c, "点一下选好角色编组；创建时会复用同角色空闲机器人，缺少的自动创建并安装技能。").
			FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
		mui.Row(c).Wrap().Gap(spaceLG).Children(func() {
			for _, t := range list {
				t := t
				selected := picked == t.Key
				edge := tk.BorderSecondary
				if selected {
					edge = tk.PrimaryText
				}
				tile := mui.ButtonBase(c).Label("使用项目组模板 "+t.Name).Column().
					Gap(spaceXS).AlignItems(mui.Start).Width(252).Padding(spaceLG, spaceLG).
					Radius(tk.BorderRadius).Cursor(mui.CursorPointer).Border(1, edge)
				if selected {
					tile.Background(tk.PrimaryBg)
				} else if tile.Hovered() {
					tile.Background(tk.PrimaryFillQuaternary)
				}
				tile.Children(func() {
					mui.Text(c, t.Name).FontSize(13).FontWeight(600).TextColor(tk.Text)
					mui.Text(c, t.Summary).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine().MaxWidth(236)
				})
				if tile.Clicked() {
					choose(t)
					c.Invalidate()
				}
			}
		})
	})
}

// applyTeamTemplate 把项目组模板的默认名称和描述填进草稿，并进入「由模板建组」状态。
// 它不改工作区/家目录：这两个仍由用户在对话框里选。
func (u *UI) applyTeamTemplate(t app.TeamTemplate) {
	prev := app.TeamTemplateByKey(u.teamTemplateKey)
	if strings.TrimSpace(u.teamDraftName) == "" || (prev != nil && u.teamDraftName == prev.Name) {
		u.teamDraftName = t.Name
	}
	u.teamDraftDesc = t.Description
	u.teamDraftLeader = 0
	u.teamDraftMembers = map[int]bool{}
	u.teamTemplateKey = t.Key
}

// teamTemplatePreview 说明模板包含哪些角色；成员的真实创建/复用由 App 完成。
func teamTemplatePreview(c *mui.Context, tk *theme.Tokens, key string) {
	t := app.TeamTemplateByKey(key)
	if t == nil {
		return
	}
	names := make(map[string]string)
	for _, bt := range app.BuiltinBotTemplates() {
		names[bt.Key] = bt.Name
	}
	roles := make([]string, 0, len(t.Roles))
	for _, r := range t.Roles {
		name := names[r.Template]
		if name == "" {
			name = r.Template
		}
		if r.Leader {
			name += "（leader）"
		}
		roles = append(roles, name)
	}
	mui.Column(c).Gap(spaceXS).Padding(spaceSM, 0, spaceXL, 0).Children(func() {
		mui.Text(c, "模板组员："+strings.Join(roles, "、")).FontSize(fontCaption).
			LineHeight(1.44).TextColor(tk.TextSecondary)
		mui.Text(c, "已有同模板且未入组的机器人会直接复用；缺少的角色会新建并安装配套技能。").
			FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextTertiary)
	})
}
