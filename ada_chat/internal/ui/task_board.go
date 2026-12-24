package ui

// 项目组的任务板内容。任务板与团队概览的「任务」页共用同一套分组卡片：
// 按状态分组，卡片里是任务标题、执行者、结果与操作，不再把整张卡做成一枚
// 撑满一行的按钮。点了「查看」才进任务会话。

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
	"ada_chat/internal/ui/kit"
)

var teamTaskStatusOrder = []string{
	app.TeamTaskRunning, app.TeamTaskQueued, app.TeamTaskDone,
	app.TeamTaskFailed, app.TeamTaskTimeout, app.TeamTaskCanceled,
}

// teamTaskBoard 画一个项目组的任务板内容；scrollHeight 是任务列表自己的滚动高度。
func (u *UI) teamTaskBoard(c *mui.Context, team *app.Team, scrollHeight float32) {
	tk := theme.TokensOf(c)
	tasks := u.App.TeamTaskList(team.ID, "", 0)
	if len(tasks) == 0 {
		emptyState(c, emptyStateProps{
			Icon: lucide.ListChecks(), Title: "还没有任务",
			Description: "项目经理分析目标并把任务派发给成员后，任务的进度、结果与耗时都会出现在这里。",
		})
		return
	}
	byStatus := make(map[string][]*app.TeamTask, len(teamTaskStatusOrder))
	// 新的在前：同一状态里刚派发的或刚结束的更容易被看到。
	for i := len(tasks) - 1; i >= 0; i-- {
		task := tasks[i]
		byStatus[task.Status] = append(byStatus[task.Status], task)
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		hintTip(c, tk, "点击「查看」打开任务会话；任务由 leader 在 leader 会话里派发。")
	})
	draw := func() {
		mui.Column(c).Gap(spaceXL).Padding(0, spaceXS, 0, 0).Children(func() {
			for _, status := range teamTaskStatusOrder {
				group := byStatus[status]
				if len(group) == 0 {
					continue
				}
				u.teamTaskGroup(c, tk, team, status, group)
			}
		})
	}
	if scrollHeight > 0 {
		mui.Scroll(c).Height(scrollHeight).Children(draw)
	} else {
		draw()
	}
}

// teamTaskGroup 是一个状态分组：标题、数量与任务卡片。
func (u *UI) teamTaskGroup(c *mui.Context, tk *theme.Tokens, team *app.Team, status string, tasks []*app.TeamTask) {
	mui.Column(c).Gap(spaceMD).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			kit.Tag(c, teamTaskStatusLabel(status), display.TagProps{
				Variant: display.TagOutlined, Color: teamTaskStatusTag(status), Size: theme.Small, Round: true,
			})
			kit.Text(c, strconv.Itoa(len(tasks))+" 个任务", display.TextProps{
				Type: display.TextSecondary, FontSize: fontCaption,
			})
		})
		for _, task := range tasks {
			u.teamTaskCard(c, tk, team, task)
		}
	})
}

// teamTaskCard 是一张任务卡：标题与状态在上，执行者/耗时/操作在下。
func (u *UI) teamTaskCard(c *mui.Context, tk *theme.Tokens, team *app.Team, task *app.TeamTask) {
	bot := u.App.BotByID(task.BotID)
	botName := "未分配"
	if bot != nil {
		botName = bot.Name
	}
	card := mui.Column(c).FillWidth().Gap(spaceMD).Padding(space10, spaceXL).Radius(tk.BorderRadius).
		Border(1, tk.BorderSecondary).Background(tk.PrimaryFillQuaternary)
	card.Children(func() {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, "#"+strconv.Itoa(task.ID)).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			mui.Text(c, task.Title).FontSize(fontBody).FontWeight(600).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0)
			if teamTaskHasConflict(task) {
				kit.Tag(c, "冲突", display.TagProps{
					Variant: display.TagOutlined, Color: display.TagError, Size: theme.Small,
				})
			}
		})
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			if bot != nil {
				botAvatar(c, bot.Icon, bot.Color, 18)
			}
			mui.Text(c, botName).FontSize(fontCaption).TextColor(tk.TextSecondary).Shrink(0)
			if task.ItemID != 0 {
				if it := u.App.TeamItemByID(team.ID, task.ItemID); it != nil {
					kit.Text(c, teamItemKindLabel(it.Kind)+" #"+strconv.Itoa(it.ID), display.TextProps{
						Type: display.TextSecondary, FontSize: fontCaption,
					})
				}
			}
			if task.ReadOnly {
				kit.Text(c, "只读", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
			}
			if task.Isolation == app.TeamIsolationCopy {
				kit.Text(c, "项目副本", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
			}
			if task.Elapsed > 0 {
				kit.Text(c, "用时 "+formatElapsed(task.Elapsed), display.TextProps{
					Type: display.TextSecondary, FontSize: fontCaption,
				})
			}
			mui.Spacer(c)
			if strings.TrimSpace(task.Result) != "" {
				if kit.Button(c, "复制结果", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
					c.WriteClipboard(task.Result)
					feedback.ShowToast(c, feedback.ToastProps{Title: "任务结果已复制", Type: feedback.ToastSuccess})
				}
			}
			if task.Status == app.TeamTaskQueued || task.Status == app.TeamTaskRunning {
				if kit.Button(c, "取消任务", action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
					if _, err := u.App.CancelTeamTaskByUser(team.ID, task.ID); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "取消失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						feedback.ShowToast(c, feedback.ToastProps{Title: "任务已取消", Type: feedback.ToastInfo})
					}
				}
			}
			if task.SessionID != 0 {
				if kit.Button(c, "查看 #"+strconv.Itoa(task.ID), action.ButtonProps{
					Size: theme.Small, Variant: action.Text,
				}).Clicked() {
					u.App.SelectSession(task.SessionID)
					u.teamBoardUp = false
					u.teamOverviewPage = false
				}
			}
		})
		if preview := teamTaskTextPreview(task.Result); preview != "" {
			kit.Text(c, "结果："+preview, display.TextProps{
				Type: display.TextSecondary, FontSize: fontLabel, Rows: 2,
			}).LineHeight(1.55)
		}
		if task.Error != "" {
			kit.Text(c, "原因："+app.Clip(task.Error, 180), display.TextProps{
				Type: display.TextSecondary, FontSize: fontLabel, Rows: 2,
			}).LineHeight(1.55)
		}
		if task.MergeStatus == app.TeamMergeApplied {
			kit.Text(c, "改动已应用回基准工作区。", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
		}
		if len(task.ChangedFiles) > 0 {
			text := "改动 " + strconv.Itoa(len(task.ChangedFiles)) + " 文件"
			if task.DiffStat != "" {
				text += "（" + task.DiffStat + "）"
			}
			kit.Text(c, app.Clip(text, 180), display.TextProps{
				Type: display.TextSecondary, FontSize: fontCaption, Rows: 1,
			})
		}
		if task.MergeStatus == app.TeamMergeConflict || len(task.Conflicts) > 0 || len(task.MergeConflicts) > 0 {
			paths := append(append([]string(nil), task.Conflicts...), task.MergeConflicts...)
			kit.Text(c, "冲突："+app.Clip(strings.Join(paths, ", "), 180), display.TextProps{
				Type: display.TextSecondary, FontSize: fontLabel, Rows: 2,
			}).LineHeight(1.55)
		}
		if len(task.OutOfScope) > 0 {
			kit.Text(c, "写集外："+app.Clip(strings.Join(task.OutOfScope, ", "), 180), display.TextProps{
				Type: display.TextSecondary, FontSize: fontCaption, Rows: 2,
			})
		}
	})
}

func teamTaskHasConflict(task *app.TeamTask) bool {
	return task != nil && (task.MergeStatus == app.TeamMergeConflict ||
		len(task.Conflicts) > 0 || len(task.MergeConflicts) > 0)
}

// teamTaskTextPreview 把结果/原因压成最多两行的单行摘要；换行和连续空白折叠掉。
func teamTaskTextPreview(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > 180 {
		return string(r[:179]) + "…"
	}
	return s
}

func teamTaskStatusTag(status string) display.TagColor {
	switch status {
	case app.TeamTaskRunning:
		return display.TagProcessing
	case app.TeamTaskQueued:
		return display.TagInfo
	case app.TeamTaskDone:
		return display.TagSuccess
	case app.TeamTaskFailed:
		return display.TagError
	case app.TeamTaskTimeout:
		return display.TagWarning
	default:
		return display.TagGray
	}
}
