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
		if len(task.MergeConflicts) > 0 {
			// worktree 合并冲突不在逐文件裁决范围，仍只报路径。
			kit.Text(c, "合并冲突："+app.Clip(strings.Join(task.MergeConflicts, ", "), 180), display.TextProps{
				Type: display.TextSecondary, FontSize: fontLabel, Rows: 2,
			}).LineHeight(1.55)
		}
		u.teamTaskResolveSection(c, tk, team, task)
	})
}

// teamTaskResolveSection 是冲突/写集外文件的逐文件裁决区：默认折叠成一行
// 计数，展开后每文件一行（路径+状态标+diff 摘要+取副本/取源/跳过）。
// 页面内展开，不新增弹窗；全部裁决完后整区消失。
func (u *UI) teamTaskResolveSection(c *mui.Context, tk *theme.Tokens, team *app.Team, task *app.TeamTask) {
	pending := len(task.Conflicts) + len(task.OutOfScope)
	if pending == 0 {
		return
	}
	expanded := u.teamResolveExpanded[task.ID]
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		label := "待裁决 " + strconv.Itoa(pending) + " 个文件"
		if len(task.Conflicts) > 0 {
			label += "（冲突 " + strconv.Itoa(len(task.Conflicts)) + "）"
		}
		if len(task.OutOfScope) > 0 {
			label += "（写集外 " + strconv.Itoa(len(task.OutOfScope)) + "）"
		}
		kit.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: fontLabel})
		toggle := "展开裁决"
		if expanded {
			toggle = "收起"
		}
		if kit.Button(c, toggle, action.ButtonProps{Size: theme.Small, Variant: action.Text}).Clicked() {
			if u.teamResolveExpanded == nil {
				u.teamResolveExpanded = map[int]bool{}
			}
			u.teamResolveExpanded[task.ID] = !expanded
		}
	})
	if !expanded {
		return
	}
	row := func(path, status string, color display.TagColor) {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
			kit.Tag(c, status, display.TagProps{
				Variant: display.TagOutlined, Color: color, Size: theme.Small,
			})
			text := path
			if stat := teamTaskDiffStatFor(task, path); stat != "" {
				text += " " + stat
			}
			mui.Text(c, app.Clip(text, 72)).FontSize(fontCaption).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0)
			for _, btn := range []struct{ label, action string }{
				{"取副本", app.TeamResolveCopy},
				{"取源", app.TeamResolveSource},
				{"跳过", app.TeamResolveSkip},
			} {
				if kit.Button(c, btn.label, action.ButtonProps{
					Size: theme.Small, Variant: action.Text,
				}).Clicked() {
					u.resolveTeamTaskFile(c, team, task, path, btn.action)
				}
			}
		})
	}
	for _, p := range task.Conflicts {
		row(p, "冲突", display.TagError)
	}
	for _, p := range task.OutOfScope {
		row(p, "写集外", display.TagWarning)
	}
	kit.Text(c, "取副本=用副本内容覆盖基准工作区（绕过写集）；取源=丢弃副本改动；跳过=暂不处理。明细见任务目录 diff.patch。",
		display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Rows: 2}).LineHeight(1.55)
}

// resolveTeamTaskFile 执行一次逐文件裁决，错误用 toast 明示不静默。
func (u *UI) resolveTeamTaskFile(c *mui.Context, team *app.Team, task *app.TeamTask, path, action string) {
	result, err := u.App.TeamTaskResolveFiles(team.ID, task.ID, map[string]string{path: action})
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "裁决失败", Description: app.Clip(err.Error(), 180), Type: feedback.ToastError,
		})
		return
	}
	if action == app.TeamResolveSkip {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "已跳过", Description: path + " 仍待裁决", Type: feedback.ToastInfo,
		})
		return
	}
	remaining := len(result.Conflicts) + len(result.OutOfScope)
	desc := path + " 已裁决"
	if remaining > 0 {
		desc += "，还剩 " + strconv.Itoa(remaining) + " 个"
	} else {
		desc += "，全部裁决完成"
	}
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "裁决完成", Description: desc, Type: feedback.ToastSuccess,
	})
}

// teamTaskDiffStatFor 从 DiffFileStats（"路径 (+a -b)"）里取某文件的摘要。
func teamTaskDiffStatFor(task *app.TeamTask, path string) string {
	for _, line := range task.DiffFileStats {
		if strings.HasPrefix(line, path+" (") {
			return strings.TrimPrefix(line, path+" ")
		}
	}
	return ""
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
