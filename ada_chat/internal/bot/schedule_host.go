package bot

// agent 侧 schedule.* 的桌面实现:定时任务清单的宿主入口。
//
// 为什么不让插件直接读写 ADA_RPC_SCHEDULES_FILE:同工作区多个机器人共享
// 一个进程时,进程环境变量只保留了首个机器人的清单路径,插件读环境变量
// 会把 B 的任务写进 A 的文件。这里按会话绑定解析调用方机器人(botID),
// 由宿主读写它家目录里的 schedules.json;纯 CLI(无桌面反向扩展)由
// schedule-helper 自己回退到文件读写。
//
// 身份只认会话绑定(sessionId → botID),解析不到或机器人已删除一律拒绝;
// 所有 App 清单读写都切回 UI 线程执行。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/sched/cron"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

type schedListParams struct {
	SessionID string `json:"sessionId"`
	Limit     int    `json:"limit,omitempty"`
}

type schedCreateParams struct {
	SessionID string `json:"sessionId"`
	Cron      string `json:"cron"`
	Prompt    string `json:"prompt"`
	Title     string `json:"title,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

type schedIDParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
}

type schedToggleParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

// scheduleRPCTask 字段与 schedule-helper 文件模式返回给模型的 JSON 对齐。
type scheduleRPCTask struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Cron       string `json:"cron"`
	Prompt     string `json:"prompt"`
	Enabled    bool   `json:"enabled"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	Next       string `json:"next,omitempty"`
}

func toScheduleRPCTask(t app.ScheduleTask) scheduleRPCTask {
	title := t.Title
	if title == "" {
		title = app.Clip(t.Prompt, 40)
	}
	row := scheduleRPCTask{
		ID: t.ID, Title: title, Cron: t.Cron,
		Prompt: app.Clip(t.Prompt, 200), Enabled: t.Enabled,
		LastStatus: t.LastStatus, LastError: t.LastError,
	}
	if !t.LastRunAt.IsZero() {
		row.LastRunAt = t.LastRunAt.Format(time.RFC3339)
	}
	if t.Enabled {
		if next, ok, err := cron.NextAfter(t.Cron, time.Now()); err == nil && ok {
			row.Next = next.Format("2006-01-02 15:04")
		}
	}
	return row
}

func cronNextText(cronExpr string) string {
	next, ok, err := cron.NextAfter(cronExpr, time.Now())
	if err != nil || !ok {
		return ""
	}
	return next.Format("2006-01-02 15:04")
}

func (s *Supervisor) scheduleBotID(r *instance, sessionID string) (int, error) {
	if strings.TrimSpace(sessionID) == "" {
		return 0, errors.New("schedule 方法需要 sessionId")
	}
	botID, err := s.bindingBot(r, sessionID)
	if err != nil {
		return 0, err
	}
	if botID <= 0 {
		return 0, errors.New("会话未绑定有效机器人")
	}
	return botID, nil
}

func (s *Supervisor) rpcScheduleList(r *instance, params json.RawMessage) (any, error) {
	var in schedListParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, errors.New("schedule.list 参数非法")
	}
	botID, err := s.scheduleBotID(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var (
		out   []scheduleRPCTask
		total int
	)
	ok := s.app.OnUI(func() {
		if s.app.BotByID(botID) == nil {
			return
		}
		tasks := s.app.Schedules(botID)
		total = len(tasks)
		out = make([]scheduleRPCTask, 0, min(len(tasks), limit))
		for i, t := range tasks {
			if i >= limit {
				break
			}
			out = append(out, toScheduleRPCTask(t))
		}
	})
	if !ok {
		return nil, errors.New("界面线程未响应")
	}
	if out == nil && total == 0 {
		// 区分「清单为空」与「机器人不存在」:再确认一次机器人存在性。
		found := false
		_ = s.app.OnUI(func() { found = s.app.BotByID(botID) != nil })
		if !found {
			return nil, errors.New("机器人不存在或已被移除")
		}
		out = []scheduleRPCTask{}
	}
	return map[string]any{"count": total, "tasks": out}, nil
}

func (s *Supervisor) rpcScheduleCreate(r *instance, params json.RawMessage) (any, error) {
	var in schedCreateParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, errors.New("schedule.create 参数非法")
	}
	botID, err := s.scheduleBotID(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		task   *app.ScheduleTask
		addErr error
		count  int
	)
	ok := s.app.OnUI(func() {
		task, addErr = s.app.AddScheduleEnabled(botID, in.Title, in.Cron, in.Prompt, in.Enabled)
		if addErr == nil {
			count = len(s.app.Schedules(botID))
		}
	})
	if !ok {
		return nil, errors.New("界面线程未响应")
	}
	if addErr != nil {
		return nil, addErr
	}
	row := toScheduleRPCTask(*task)
	return map[string]any{
		"id": row.ID, "title": row.Title, "cron": row.Cron, "enabled": row.Enabled,
		"next": row.Next, "count": count,
		"rev": "到点由桌面宿主发回会话;没有宿主进程时任务不会触发",
	}, nil
}

func (s *Supervisor) rpcScheduleDelete(r *instance, params json.RawMessage) (any, error) {
	var in schedIDParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, errors.New("schedule.delete 参数非法")
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		return nil, errors.New("缺少任务 id")
	}
	botID, err := s.scheduleBotID(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		delErr error
		count  int
	)
	ok := s.app.OnUI(func() {
		delErr = s.app.DeleteSchedule(botID, in.ID)
		if delErr == nil {
			count = len(s.app.Schedules(botID))
		}
	})
	if !ok {
		return nil, errors.New("界面线程未响应")
	}
	if delErr != nil {
		return nil, delErr
	}
	return map[string]any{"deleted": in.ID, "count": count}, nil
}

func (s *Supervisor) rpcScheduleToggle(r *instance, params json.RawMessage) (any, error) {
	var in schedToggleParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, errors.New("schedule.toggle 参数非法")
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		return nil, errors.New("缺少任务 id")
	}
	botID, err := s.scheduleBotID(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		enabled bool
		togErr  error
		next    string
	)
	ok := s.app.OnUI(func() {
		enabled, togErr = s.app.SetScheduleEnabled(botID, in.ID, in.Enabled)
		if togErr == nil && enabled {
			for _, t := range s.app.Schedules(botID) {
				if t.ID == in.ID {
					next = cronNextText(t.Cron)
					break
				}
			}
		}
	})
	if !ok {
		return nil, errors.New("界面线程未响应")
	}
	if togErr != nil {
		return nil, togErr
	}
	out := map[string]any{"id": in.ID, "enabled": enabled}
	if enabled && next != "" {
		out["next"] = next
	}
	return out, nil
}

// handleSchedule 把 schedule.* 注册到桌面连接:身份按会话绑定解析。
func (s *Supervisor) handleSchedule(r *instance, reg helloRegistrar) {
	reg.Handle(control.MethodScheduleList, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcScheduleList(r, params)
	})
	reg.Handle(control.MethodScheduleCreate, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcScheduleCreate(r, params)
	})
	reg.Handle(control.MethodScheduleDelete, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcScheduleDelete(r, params)
	})
	reg.Handle(control.MethodScheduleToggle, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcScheduleToggle(r, params)
	})
}
