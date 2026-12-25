package app

// Leader 的任务监控与纠偏：progress 让 leader 看见执行中的最新文本/工具，
// steer 通过现有的「上下文注入」通道把提示/警告送进正在执行的任务会话。

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SteerHint    = "hint"
	SteerWarning = "warning"

	MaxSteerRunes    = 2000
	MaxProgressRunes = 2000
)

// BotTaskProgressTool 是任务最新一条助手消息里调用过的工具摘要。
type BotTaskProgressTool struct {
	Name   string `json:"name"`
	State  string `json:"state,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// BotTaskProgress 是给 leader 的只读执行快照；不是任务结果，不代表完成。
type BotTaskProgress struct {
	TaskID      int                   `json:"taskId"`
	Title       string                `json:"title,omitempty"`
	BotID       int                   `json:"botId"`
	BotName     string                `json:"botName,omitempty"`
	Status      string                `json:"status"`
	Elapsed     time.Duration         `json:"elapsed,omitempty"`
	IdleSeconds int                   `json:"idleSeconds,omitempty"`
	Progress    string                `json:"progress,omitempty"`
	Tools       []BotTaskProgressTool `json:"tools,omitempty"`
	SteerCount  int                   `json:"steerCount,omitempty"`
	LastSteerAt time.Time             `json:"lastSteerAt,omitempty"`
	// WatchCount/LastWatchAt 是宿主后台监听的推送次数与最近一次时间。
	WatchCount  int       `json:"watchCount,omitempty"`
	LastWatchAt time.Time `json:"lastWatchAt,omitempty"`
}

// BotTaskProgress 返回任务当前执行情况：最新正文片段、最近工具和距最近活动时间。
// 只有派单的 leader 能看(actorID 即调用方)。
func (a *App) BotTaskProgress(actorID, taskID int) (BotTaskProgress, error) {
	task := a.BotTaskByID(taskID)
	if task == nil || task.LeaderID != actorID {
		return BotTaskProgress{}, fmt.Errorf("任务不存在")
	}
	out := BotTaskProgress{
		TaskID: task.ID, Title: task.Title, BotID: task.BotID, Status: task.Status,
		Elapsed: task.Elapsed, SteerCount: task.SteerCount, LastSteerAt: task.LastSteerAt,
		WatchCount: task.WatchCount, LastWatchAt: task.LastWatchAt,
	}
	if b := a.BotByID(task.BotID); b != nil {
		out.BotName = b.Name
	}
	now := a.now()
	if task.Status == BotTaskRunning && !task.StartedAt.IsZero() {
		if elapsed := now.Sub(task.StartedAt); elapsed > 0 {
			out.Elapsed = elapsed
		}
	}
	s := a.SessionByID(task.SessionID)
	if s == nil {
		return out, nil
	}
	if !s.Updated.IsZero() {
		if idle := int(now.Sub(s.Updated).Seconds()); idle > 0 {
			out.IdleSeconds = idle
		}
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil || m.Role != RoleAssistant {
			continue
		}
		if text := strings.TrimSpace(taskProgressText(m)); text != "" {
			out.Progress = taskProgressClip(text, MaxProgressRunes)
		}
		out.Tools = taskProgressTools(m)
		break
	}
	return out, nil
}

func taskProgressText(m *Message) string {
	if m == nil {
		return ""
	}
	if text := strings.TrimSpace(m.Text); text != "" {
		return text
	}
	var sb strings.Builder
	for _, p := range m.Parts {
		if p.Kind == PartText {
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

func taskProgressTools(m *Message) []BotTaskProgressTool {
	if m == nil || len(m.Tools) == 0 {
		return nil
	}
	start := len(m.Tools) - 5
	if start < 0 {
		start = 0
	}
	out := make([]BotTaskProgressTool, 0, len(m.Tools)-start)
	for _, c := range m.Tools[start:] {
		if c == nil {
			continue
		}
		state := "running"
		switch c.State {
		case ToolDone:
			state = "done"
		case ToolFailed:
			state = "failed"
		}
		detail := strings.TrimSpace(c.Args)
		if detail == "" {
			detail = strings.TrimSpace(c.Details)
		}
		out = append(out, BotTaskProgressTool{
			Name: c.Name, State: state, Detail: Clip(detail, 200),
		})
	}
	return out
}

func taskProgressClip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// BotTaskSteer 让 leader 向一个正在执行的任务注入提示或警告。
//
// 这是现有 session/inject 上下文通道的受限入口：只有派单的 leader 可以对
// running 任务调用，不新开一轮、不修改任务 brief；任务的下一次模型步骤会
// 看到这段上下文并据此纠正方向。成功后记录 SteerCount/LastSteerAt。
func (a *App) BotTaskSteer(actorID, taskID int, level, message string) error {
	task := a.BotTaskByID(taskID)
	if task == nil {
		return fmt.Errorf("任务不存在")
	}
	if task.LeaderID != actorID {
		return fmt.Errorf("只有派单的 leader 能提示或警告任务")
	}
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		level = SteerHint
	}
	if level != SteerHint && level != SteerWarning {
		return fmt.Errorf("level 只能是 hint（提示）或 warning（警告）")
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return fmt.Errorf("提示或警告内容不能为空")
	}
	if utf8.RuneCountInString(message) > MaxSteerRunes {
		return fmt.Errorf("提示或警告内容不能超过 %d 字", MaxSteerRunes)
	}
	switch task.Status {
	case BotTaskRunning:
	case BotTaskQueued:
		return fmt.Errorf("任务 #%d 还没有开始执行；等 bot_task_progress 看到 running 后再注入", task.ID)
	default:
		return fmt.Errorf("任务 #%d 已结束（%s），不能再注入；用 bot_task_result 查看结果并完成验收", task.ID, task.Status)
	}
	if task.SessionID == 0 {
		return fmt.Errorf("任务 #%d 没有可注入的会话", task.ID)
	}
	source := "leader 提示"
	heading := "【leader 提示】"
	tail := "请对照原任务说明与验收标准处理这条提示，并继续执行原任务；如有冲突或阻塞，在下一步说明。"
	if level == SteerWarning {
		source = "leader 警告"
		heading = "【leader 警告 · 必须纠正】"
		tail = "这是 leader 的正式警告：请立即停止并纠正以上偏离，再按原任务范围、验收标准继续；如果无法纠正，请停下并说明阻塞点，不要继续扩大范围。"
	}
	body := fmt.Sprintf("%s任务 #%d「%s」\n%s\n\n%s", heading, task.ID, task.Title, message, tail)
	if err := a.InsertContext(task.SessionID, body, source); err != nil {
		return fmt.Errorf("提示未送达任务 #%d（可能刚开始或刚结束，可稍后用 bot_task_progress 确认状态下再试）: %w", task.ID, err)
	}
	task.SteerCount++
	task.LastSteerAt = a.now()
	a.persist()
	return nil
}
