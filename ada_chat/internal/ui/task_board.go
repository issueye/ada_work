package ui

// 协作页任务板内容：按状态分组的任务卡片。
// 按状态分组，卡片里是任务标题、执行者、结果与操作，不再把整张卡做成一枚
// 撑满一行的按钮。点了「查看」才进任务会话。

import (
	"strconv"
	"strings"

	"ada_chat/internal/lobe/feedback"
	mui "ada_chat/internal/mui"

	"ada_chat/internal/app"
)

var botTaskStatusOrder = []string{
	app.BotTaskRunning, app.BotTaskQueued, app.BotTaskDone,
	app.BotTaskFailed, app.BotTaskTimeout, app.BotTaskCanceled,
}

// resolveBotTaskFile 执行一次逐文件裁决，错误用 toast 明示不静默。
func (u *UI) resolveBotTaskFile(c *mui.Context, view *orchView, task *app.BotTask, path, action string) {
	result, err := u.App.BotTaskResolveFiles(view.ID, task.ID, map[string]string{path: action})
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "裁决失败", Description: app.Clip(err.Error(), 180), Type: feedback.ToastError,
		})
		return
	}
	if action == app.ResolveSkip {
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

// botTaskDiffStatFor 从 DiffFileStats（"路径 (+a -b)"）里取某文件的摘要。
func botTaskDiffStatFor(task *app.BotTask, path string) string {
	for _, line := range task.DiffFileStats {
		if strings.HasPrefix(line, path+" (") {
			return strings.TrimPrefix(line, path+" ")
		}
	}
	return ""
}

func botTaskHasConflict(task *app.BotTask) bool {
	return task != nil && (task.MergeStatus == app.BotTaskMergeConflict ||
		len(task.Conflicts) > 0 || len(task.MergeConflicts) > 0)
}

// botTaskTextPreview 把结果/原因压成最多两行的单行摘要；换行和连续空白折叠掉。
func botTaskTextPreview(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > 180 {
		return string(r[:179]) + "…"
	}
	return s
}
