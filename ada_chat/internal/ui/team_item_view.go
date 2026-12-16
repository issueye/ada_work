package ui

// 项目组概览的「需求」「问题」两页：查看 leader 登记的条目，并可按状态推进。

import (
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

func teamItemKindLabel(kind string) string {
	if kind == app.TeamItemIssue {
		return "问题"
	}
	return "需求"
}

func teamItemStatusLabel(status string) string {
	switch status {
	case app.TeamItemInProgress:
		return "处理中"
	case app.TeamItemDone:
		return "已完成"
	case app.TeamItemClosed:
		return "已关闭"
	default:
		return "待处理"
	}
}

func teamItemStatusTag(status string) display.TagColor {
	switch status {
	case app.TeamItemInProgress:
		return display.TagProcessing
	case app.TeamItemDone:
		return display.TagSuccess
	case app.TeamItemClosed:
		return display.TagGray
	default:
		return display.TagInfo
	}
}

func teamItemPriorityLabel(priority string) string {
	switch priority {
	case app.TeamItemPriorityUrgent:
		return "紧急"
	case app.TeamItemPriorityHigh:
		return "高"
	case app.TeamItemPriorityLow:
		return "低"
	default:
		return "普通"
	}
}

func teamItemPriorityTag(priority string) display.TagColor {
	switch priority {
	case app.TeamItemPriorityUrgent:
		return display.TagError
	case app.TeamItemPriorityHigh:
		return display.TagWarning
	case app.TeamItemPriorityLow:
		return display.TagGray
	default:
		return display.TagInfo
	}
}

// teamItemPane 画「需求」或「问题」一页；列表按登记时间倒序。
// scrollHeight > 0 时列表自己滚动；主区汇总页传 0，由外层唯一的 Scroll 滚动。
func (u *UI) teamItemPane(c *mui.Context, tk *theme.Tokens, team *app.Team, kind string, scrollHeight float32) {
	items, err := u.App.TeamItemList(team.ID, kind, "", "", 200)
	if err != nil {
		mui.Text(c, err.Error()).FontSize(12).TextColor(tk.Error)
		return
	}
	label := teamItemKindLabel(kind)
	if len(items) == 0 {
		emptyState(c, emptyStateProps{
			Icon: map[string]*mui.SVG{
				app.TeamItemRequirement: lucide.ListTodo(),
				app.TeamItemIssue:       lucide.Bug(),
			}[kind],
			Title:       "还没有登记" + label,
			Description: "leader 在会话里分析目标后，用 team_item_add 登记" + label + "；再去任务页用带 itemId 的 team_assign 指派。",
		})
		return
	}
	open, doing := 0, 0
	for _, it := range items {
		if it.Status == app.TeamItemOpen {
			open++
		}
		if it.Status == app.TeamItemInProgress {
			doing++
		}
	}
	display.Text(c, "共 "+strconv.Itoa(len(items))+" 条：待处理 "+strconv.Itoa(open)+" · 处理中 "+strconv.Itoa(doing)+
		"；leader 先用 team_item_add 登记，再用 team_assign 的 itemId 关联任务。", display.TextProps{
		Type: display.TextSecondary, FontSize: fontCaption,
	})
	draw := func() {
		mui.Column(c).Gap(spaceLG).Padding(0, spaceXS, 0, 0).Children(func() {
			for _, it := range items {
				u.teamItemCard(c, tk, team, it)
			}
		})
	}
	if scrollHeight > 0 {
		mui.Scroll(c).Height(scrollHeight).Children(draw)
	} else {
		draw()
	}
}

func (u *UI) teamItemCard(c *mui.Context, tk *theme.Tokens, team *app.Team, it *app.TeamItem) {
	card := mui.Column(c).FillWidth().Gap(spaceMD).Padding(space10, spaceXL).Radius(tk.BorderRadius).
		Border(1, tk.BorderSecondary).Background(tk.FillQuaternary)
	card.Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, "#"+strconv.Itoa(it.ID)).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			display.Tag(c, teamItemKindLabel(it.Kind), display.TagProps{
				Variant: display.TagOutlined, Color: display.TagInfo, Size: theme.Small,
			})
			mui.Text(c, it.Title).FontSize(13).FontWeight(600).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0)
			display.Tag(c, "优先级 "+teamItemPriorityLabel(it.Priority), display.TagProps{
				Variant: display.TagOutlined, Color: teamItemPriorityTag(it.Priority), Size: theme.Small, Round: true,
			})
			display.Tag(c, teamItemStatusLabel(it.Status), display.TagProps{
				Variant: display.TagOutlined, Color: teamItemStatusTag(it.Status), Size: theme.Small, Round: true,
			})
		})
		if detail := teamItemDetailPreview(it.Detail); detail != "" {
			display.Text(c, detail, display.TextProps{Type: display.TextSecondary, FontSize: 12})
		}
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			meta := "登记人 " + strings.TrimSpace(it.CreatedByName)
			if it.CreatedByName == "" {
				meta = "登记人 用户"
			}
			if !it.UpdatedAt.IsZero() {
				meta += " · 更新于 " + it.UpdatedAt.Local().Format("01-02 15:04")
			}
			if len(it.TaskIDs) > 0 {
				ids := make([]string, 0, len(it.TaskIDs))
				for _, id := range it.TaskIDs {
					ids = append(ids, "#"+strconv.Itoa(id))
				}
				meta += " · 关联任务 " + strings.Join(ids, " ")
			}
			mui.Text(c, meta).FontSize(fontCaption).TextColor(tk.TextSecondary).Grow(1).Basis(0).MinWidth(0)
			u.teamItemActions(c, team, it)
		})
	})
}

// teamItemDetailPreview 压成最多两行以内的单行摘要，避免长登记项撑破卡片。
func teamItemDetailPreview(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if r := []rune(s); len(r) > 260 {
		return string(r[:259]) + "…"
	}
	return s
}

func (u *UI) teamItemActions(c *mui.Context, team *app.Team, it *app.TeamItem) {
	change := func(status, title string) {
		if _, err := u.App.TeamItemUpdate(team.ID, 0, it.ID, app.TeamItemPatch{Status: status}); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{Title: "更新登记项失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		feedback.ShowToast(c, feedback.ToastProps{
			Title: title + "已标记为" + teamItemStatusLabel(status), Description: "#" + strconv.Itoa(it.ID), Type: feedback.ToastSuccess,
		})
		c.Invalidate()
	}
	switch it.Status {
	case app.TeamItemOpen:
		if action.Button(c, "开始处理", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemInProgress, teamItemKindLabel(it.Kind))
		}
		if action.Button(c, "完成", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemDone, teamItemKindLabel(it.Kind))
		}
		if action.Button(c, "关闭", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemClosed, teamItemKindLabel(it.Kind))
		}
	case app.TeamItemInProgress:
		if action.Button(c, "完成", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemDone, teamItemKindLabel(it.Kind))
		}
		if action.Button(c, "关闭", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemClosed, teamItemKindLabel(it.Kind))
		}
	default:
		if action.Button(c, "重新打开", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			change(app.TeamItemOpen, teamItemKindLabel(it.Kind))
		}
	}
}
