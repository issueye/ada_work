package plugins

// 内置工作区任务插件:机器人右键菜单里的「查看 task 列表」。
//
// 它是 ada_t UI 插件:菜单项是 bot.menu 点位的一条贡献,弹窗放在 dialog.layer;
// 数据由宿主服务 host.task.get 从机器人工作区的 .ada/tasks.json 读取。
// 插件只读,不修改任务文件——写入仍由 agent 的 task-helper 负责。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

const taskPluginID = "chat-task"

// TaskItem 是 .ada/tasks.json 里的一条任务(只暴露给 UI)。
type TaskItem struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Priority int    `json:"priority"`
	Status   string `json:"status"`
}

// TaskInfo 是某个机器人工作区的任务快照。
type TaskInfo struct {
	BotID     int        `json:"botId"`
	Name      string     `json:"name"`
	Workspace string     `json:"workspace"`
	Path      string     `json:"path"`
	Available bool       `json:"available"`
	Items     []TaskItem `json:"items"`
	Error     string     `json:"error,omitempty"`
}

// loadBuiltinTask 装载内置工作区任务插件:清单与 TaskCard.aui 都在
// builtin/chat-task/ 下随二进制嵌入,解析/编译走与外部插件相同的入口。
func (h *Host) loadBuiltinTask() error {
	return h.loadBuiltin(taskPluginID, "工作区任务插件")
}

// taskInfo 读取某个机器人工作区的 .ada/tasks.json;读失败放进 Error 交给 UI 展示。
func (h *Host) taskInfo(botID int) (TaskInfo, error) {
	var found *BotInfo
	for i := range h.snapshot().Bots {
		if h.snapshot().Bots[i].ID == botID {
			bot := h.snapshot().Bots[i]
			found = &bot
			break
		}
	}
	if found == nil {
		return TaskInfo{}, fmt.Errorf("机器人 %d 不存在", botID)
	}
	info := TaskInfo{BotID: botID, Name: found.Name, Workspace: found.Workspace}
	if found.Workspace == "" {
		return info, fmt.Errorf("机器人没有工作区")
	}
	info.Path = filepath.Join(found.Workspace, ".ada", "tasks.json")
	raw, err := os.ReadFile(info.Path)
	if os.IsNotExist(err) {
		return info, nil
	}
	if err != nil {
		return info, fmt.Errorf("读取任务文件: %w", err)
	}
	info.Available = true
	if err := json.Unmarshal(raw, &info.Items); err != nil {
		info.Error = "任务文件不是合法 JSON: " + err.Error()
		return info, nil
	}
	sort.Slice(info.Items, func(i, j int) bool { return info.Items[i].ID < info.Items[j].ID })
	if info.Items == nil {
		info.Items = []TaskItem{}
	}
	return info, nil
}
