package plugins

// 内置任务面板插件:把 ada_chat 右上角的「任务」浮窗交给 ada_t 的 UI 插件运行时。
//
// 清单与组件源码在 builtin/chat-todo/(plugin.json + TodoCard.aui),随二进制嵌入,
// 启动时用与外部插件相同的 plugin.Parse/编译入口装载:它是宿主的一部分,
// 不需要安装根/签名,但清单、槽位与能力白名单照常校验。
// 面板数据由 host.todo.get 提供,计划变化时宿主用 plugin.<id>.todo 事件推送。

import (
	"fmt"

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

const todoPluginID = "chat-todo"

// loadBuiltinTodo 装载内置任务面板:清单在 builtin/chat-todo/plugin.json,
// 组件源码在同目录的 TodoCard.aui,二者都随二进制嵌入;解析/编译走与外部插件相同的入口。
func (h *Host) loadBuiltinTodo() error {
	return h.loadBuiltin(todoPluginID, "任务面板插件")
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
