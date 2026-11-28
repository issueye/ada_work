package plugins

// 内置任务面板插件:把 ada_chat 右上角的「任务」浮窗交给 ada_t 的 UI 插件运行时。
//
// 组件源码随二进制嵌入(TodoCard.aui),启动时编译并通过 LoadBuiltinPlugin 装载:
// 它是宿主的一部分,不需要磁盘目录/签名,但清单、槽位与能力白名单照常校验。
// 面板数据由 host.todo.get 提供,计划变化时宿主用 plugin.<id>.todo 事件推送。

import (
	_ "embed"
	"fmt"

	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
)

// SlotTodoPanel 是右侧信息栏里任务面板的槽位(宿主自定义槽位)。
const SlotTodoPanel = "panel.todo"

// TodoStepInfo 是暴露给插件的一步任务。
type TodoStepInfo struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

// TodoInfo 是当前会话的任务快照(插件只读)。
type TodoInfo struct {
	SessionID int            `json:"sessionId"`
	Title     string         `json:"title"`
	Done      int            `json:"done"`
	Total     int            `json:"total"`
	Steps     []TodoStepInfo `json:"steps"`
}

//go:embed TodoCard.aui
var todoAUI string

const todoPluginID = "chat-todo"

// loadBuiltinTodo 编译并装载内置任务面板;失败时宿主创建失败(源码在仓库里,属构建期错误)。
func (h *Host) loadBuiltinTodo() error {
	pkg, err := adat.CompileSource("TodoCard.aui", todoAUI)
	if err != nil {
		return fmt.Errorf("编译任务面板组件: %w", err)
	}
	m := &plugin.Manifest{
		ID: todoPluginID, Name: "任务面板", Version: "0.1.0", Kind: "ui",
		Caps: []string{"ui"},
		UI: &ada_plugin.Spec{
			APIVersion: ada_plugin.APIVersion, Dir: ".", Entry: "TodoCard",
			Components:   []string{"TodoCard"},
			Slots:        []ada_plugin.Slot{{Slot: SlotTodoPanel, Component: "TodoCard", Order: 10}},
			Capabilities: []string{"host.todo.get"},
		},
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载任务面板插件: %w", err)
	}
	return nil
}

// todoInfoOf 把会话里的任务计划转成插件可见的快照。
func todoInfoOf(s *app.Session) TodoInfo {
	if s == nil || s.Todo == nil {
		return TodoInfo{}
	}
	t := s.Todo
	done, total := t.Counts()
	info := TodoInfo{SessionID: s.ID, Title: t.Title, Done: done, Total: total,
		Steps: make([]TodoStepInfo, 0, len(t.Steps))}
	for _, step := range t.Steps {
		info.Steps = append(info.Steps, TodoStepInfo{
			Content: step.Content, Status: step.Status, Priority: step.Priority,
		})
	}
	return info
}

// todoKey 是变化检测的键:updated/title/步数变化都算一次新计划。
// 插件只读展示,不需要逐字节比较;时间戳由 BotTodo 每次更新时写入。
func todoKeyOf(s *app.Session) string {
	if s == nil || s.Todo == nil {
		return ""
	}
	return fmt.Sprintf("%d|%d|%s|%d", s.ID, s.Todo.Updated.UnixNano(), s.Todo.Title, len(s.Todo.Steps))
}
