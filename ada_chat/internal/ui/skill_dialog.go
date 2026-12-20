package ui

// 新建技能对话框:选作用域(机器人 / 项目组 / 项目组里的成员)再填内容。
//
// 为什么要选作用域:技能**按目录**发现(项目 .ada/skills、组家目录 skills、机器人家目录 skills),
// 界面上必须明确「写到谁的工作区」,否则用户建完发现目标机器人看不到它。
// 这里在保存前就把解析结果(将写入哪些目录)预览出来。

import (
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// openSkillDialog 打开「新建技能」。
func (u *UI) openSkillDialog() {
	u.skillErr = ""
	u.skillDraft = app.SkillCreateInput{Scope: app.SkillScopeBot, Version: app.DefaultSkillVersion}
	// 默认选当前会话的机器人,省掉最常见的一次点击。
	if s := u.App.Current(); s != nil {
		if b := u.botForSession(s); b != nil {
			u.skillDraft.BotID = b.ID
			if t := u.App.TeamOfBot(b.ID); t != nil {
				u.skillDraft.TeamID = t.ID
			}
		}
	}
	if u.skillDraft.TeamID == 0 && len(u.App.Teams) > 0 {
		u.skillDraft.TeamID = u.App.Teams[0].ID
	}
	if u.skillDraft.BotID == 0 && len(u.App.Bots) > 0 {
		u.skillDraft.BotID = u.App.Bots[0].ID
	}
	u.skillDraft.BotIDs = nil
	u.skillUp = true
}

// skillDialog 是「新建技能」的模态框。
func (u *UI) skillDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	ok := kit.Modal(c, &u.skillUp, feedback.ModalProps{
		Title: "新建技能", Width: 560, OkText: "创建", CancelText: "取消",
	}, func() {
		u.skillFormBody(c, tk)
	})
	if !ok {
		return
	}
	u.submitSkill(c)
}

func (u *UI) skillFormBody(c *mui.Context, tk *theme.Tokens) {
	d := &u.skillDraft
	mui.Column(c).Gap(space2XL).Children(func() {
		botField(c, tk, "名称", true, "技能显示名;会写进 SKILL.md 的 name", func() {
			kit.Input(c, &d.Name, field.InputProps{Variant: field.InputOutlined, Placeholder: "如 PDF 处理"}).Label("名称").FillWidth()
		})
		botField(c, tk, "目录名", false, "可选,小写字母/数字/连字符;留空由名称生成", func() {
			kit.Input(c, &d.ID, field.InputProps{Variant: field.InputOutlined, Placeholder: "pdf-handle"}).Label("目录名").FillWidth()
		})
		botField(c, tk, "描述", false, "一句话说明什么时候用这个技能", func() {
			kit.Input(c, &d.Description, field.InputProps{Variant: field.InputOutlined, Placeholder: "处理 PDF 的拆分、合并与提取"}).Label("描述").FillWidth()
		})
		botField(c, tk, "版本", false, "写进 SKILL.md 的 version 元数据；留空使用 1.0.0", func() {
			kit.Input(c, &d.Version, field.InputProps{Variant: field.InputOutlined, Placeholder: "1.0.0"}).Label("版本").FillWidth()
		})

		botField(c, tk, "作用范围", true, "决定技能写到哪个目录（机器人家目录 / 组家目录）", func() {
			mui.Column(c).Gap(spaceSM).Children(func() {
				for _, opt := range []struct{ value, label, desc string }{
					{app.SkillScopeBot, "指定机器人", "只写到这个机器人的私有目录,别的机器人看不到"},
					{app.SkillScopeTeam, "指定项目组", "写到项目组基准工作区,组内成员共享"},
					{app.SkillScopeTeamBots, "项目组里的成员", "给选中的成员各写一份私有技能"},
				} {
					opt := opt
					scopeRow(c, tk, opt.value, opt.label, opt.desc, &d.Scope)
				}
			})
		})

		switch d.Scope {
		case app.SkillScopeTeam, app.SkillScopeTeamBots:
			u.skillTeamField(c, tk)
		default:
			u.skillBotField(c, tk)
		}
		if d.Scope == app.SkillScopeTeamBots {
			u.skillTeamMemberField(c, tk)
		}

		u.skillPreview(c, tk)
		if u.skillErr != "" {
			mui.Text(c, u.skillErr).FontSize(fontCaption).TextColor(tk.Error)
		}
	})
}

// scopeRow 是一行单选(用按钮而不是 RadioBase:这里要两行文案)。
func scopeRow(c *mui.Context, tk *theme.Tokens, value, label, desc string, cur *string) {
	chosen := *cur == value
	b := mui.ButtonBase(c.Key("skill-scope-"+value)).Label(label).Row().Gap(spaceLG).AlignItems(mui.Center).
		FillWidth().Padding(spaceLG, spaceLG).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).
		Border(1, tk.BorderSecondary)
	bg := mui.Transparent
	if chosen {
		bg = tk.PrimaryBg
	} else if b.Hovered() {
		bg = tk.PrimaryFillQuaternary
	}
	b.Background(bg)
	b.Children(func() {
		icon := lucide.Circle()
		color := tk.TextTertiary
		if chosen {
			icon = lucide.CheckCircle2()
			color = tk.PrimaryText
		}
		mui.Icon(c, icon).FontSize(14).TextColor(color).Shrink(0)
		mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
			mui.Text(c, label).FontSize(12).TextColor(tk.Text).SingleLine()
			mui.Text(c, desc).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		})
	})
	if b.Clicked() {
		*cur = value
	}
}

// skillBotField 是「指定机器人」的下拉。
func (u *UI) skillBotField(c *mui.Context, tk *theme.Tokens) {
	d := &u.skillDraft
	if len(u.App.Bots) == 0 {
		mui.Text(c, "还没有机器人;先在侧栏添加一个。").FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	options := make([]field.SelectOption, 0, len(u.App.Bots))
	for _, b := range u.App.Bots {
		label := b.Name
		if t := u.App.TeamOfBot(b.ID); t != nil {
			label += "(项目组 " + t.Name + ")"
		}
		options = append(options, field.SelectOption{Value: strconv.Itoa(b.ID), Label: label})
	}
	cur := strconv.Itoa(d.BotID)
	botField(c, tk, "机器人", true, "", func() {
		kit.Select(c, &cur, field.SelectProps{Variant: field.InputOutlined, Options: options}).FillWidth()
	})
	if id, err := strconv.Atoi(cur); err == nil {
		d.BotID = id
	}
}

// skillTeamField 是项目组下拉(两个组维度作用域共用)。
func (u *UI) skillTeamField(c *mui.Context, tk *theme.Tokens) {
	d := &u.skillDraft
	if len(u.App.Teams) == 0 {
		mui.Text(c, "还没有项目组;先在侧栏建一个。").FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	options := make([]field.SelectOption, 0, len(u.App.Teams))
	for _, t := range u.App.Teams {
		label := t.Name + "(" + strconv.Itoa(len(t.Members)) + " 人)"
		options = append(options, field.SelectOption{Value: strconv.Itoa(t.ID), Label: label})
	}
	cur := strconv.Itoa(d.TeamID)
	botField(c, tk, "项目组", true, "", func() {
		kit.Select(c, &cur, field.SelectProps{Variant: field.InputOutlined, Options: options}).FillWidth()
	})
	if id, err := strconv.Atoi(cur); err == nil {
		d.TeamID = id
	}
}

// skillTeamMemberField 是「项目组里的成员」多选。
func (u *UI) skillTeamMemberField(c *mui.Context, tk *theme.Tokens) {
	d := &u.skillDraft
	team := u.App.TeamByID(d.TeamID)
	if team == nil {
		return
	}
	chosen := map[int]bool{}
	for _, id := range d.BotIDs {
		chosen[id] = true
	}
	botField(c, tk, "成员", true, "选中谁就对谁生效", func() {
		mui.Column(c).Gap(spaceSM).Children(func() {
			for _, m := range team.Members {
				bot := u.App.BotByID(m.BotID)
				if bot == nil {
					continue
				}
				id := m.BotID
				on := chosen[id]
				label := bot.Name
				if m.Role == app.TeamRoleLeader {
					label += "(leader)"
				}
				if on {
					label = "✓ " + label
				}
				if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
					toggleInt(&u.skillDraft.BotIDs, id)
				}
			}
		})
	})
}

// skillPreview 把解析结果(将写入哪些目录)提前画出来。
//
// 这一步是必须的:不同作用域写到不同目录(机器人私有 vs 项目组共享),
// 不预览的话用户会把「给它建」当成「给大家建」。
//
// 容器**恒定渲染**(没有目标时显示提示行),不让整棵树在「填了名称」那一刻变形:
// 树形一变,输入框会被重建、焦点与光标位置当场丢失——实际表现是中文输入法
// 打完第一个字就跳走(测试里表现为「ASCII 能输入、中文不能")。
func (u *UI) skillPreview(c *mui.Context, tk *theme.Tokens) {
	d := &u.skillDraft
	mui.Column(c).Gap(spaceSM).Padding(spaceLG, space10).Radius(tk.BorderRadiusSM).
		Background(tk.PrimaryFillQuaternary).Children(func() {
		kit.Text(c, "将写入", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Strong: true})
		targets, err := u.App.PreviewSkillTargets(*d)
		if err != nil || len(targets) == 0 {
			mui.Text(c, "填好名称与目标后在这里预览目录").FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
			return
		}
		for _, t := range targets {
			mui.Text(c, t.Dir).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
			if len(t.Bots) > 0 {
				who := strings.Join(t.Bots, "、")
				if t.Shared {
					who += "（共享项目组工作区）"
				}
				mui.Text(c, "→ "+who).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
			}
		}
	})
}

// submitSkill 落盘并提示结果。
func (u *UI) submitSkill(c *mui.Context) {
	res, err := u.App.CreateSkill(u.skillDraft)
	if err != nil {
		// 失败保留表单,让用户改条件重试;错误显示在表单里而不是一闪而过的 toast。
		u.skillErr = err.Error()
		u.skillUp = true
		c.Invalidate()
		return
	}
	u.skillUp = false
	u.skillErr = ""
	desc := "已创建 " + strconv.Itoa(len(res.Written)) + " 份"
	if len(res.Existing) > 0 {
		desc += ",跳过 " + strconv.Itoa(len(res.Existing)) + " 份已存在"
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "技能已创建", Description: desc, Type: feedback.ToastSuccess,
	})
	c.Invalidate()
}

// toggleInt 在切片里加入/移除一个值。
func toggleInt(list *[]int, v int) {
	for i, x := range *list {
		if x == v {
			*list = append((*list)[:i], (*list)[i+1:]...)
			return
		}
	}
	*list = append(*list, v)
}
