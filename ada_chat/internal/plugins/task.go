package plugins

// 内置工作区任务插件:机器人右键菜单里的「查看 task 列表」。
//
// 它是 ada_t UI 插件:菜单项是 bot.menu 点位的一条贡献,弹窗放在 dialog.layer;
// 数据由宿主服务 host.task.get 从机器人工作区的 .ada/tasks.json 读取。
// 插件只读,不修改任务文件——写入仍由 agent 的 task-helper 负责。

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"
)

//go:embed TaskCard.aui
var taskAUI string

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

// loadBuiltinTask 编译并装载内置工作区任务插件。
func (h *Host) loadBuiltinTask() error {
	pkg, err := adat.CompileSource("TaskCard.aui", taskAUI)
	if err != nil {
		return fmt.Errorf("编译工作区任务组件: %w", err)
	}
	m := &plugin.Manifest{
		ID: taskPluginID, Name: "工作区任务", Version: "0.1.0", Kind: "ui",
		Caps: []string{"ui"},
		UI: &ada_plugin.Spec{
			APIVersion: ada_plugin.APIVersion, Dir: ".", Entry: "TaskCard",
			Components: []string{"TaskCard"},
			Slots: []ada_plugin.Slot{
				// 菜单项:宿主只读 title;选中后把 bot 通过 bot.menu 事件交给插件。
				{Slot: SlotBotMenu, Component: "TaskCard", Order: 10, Title: "查看 task 列表"},
				// 真正的弹窗在 overlay 层;组件自己用 Modal 开合。
				{Slot: SlotDialogLayer, Component: "TaskCard", Order: 10},
			},
			Capabilities: []string{"host.task.get"},
		},
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载工作区任务插件: %w", err)
	}
	return nil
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
