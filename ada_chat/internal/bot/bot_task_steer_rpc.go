package bot

import (
	"encoding/json"
	"errors"
	"strings"

	"ada_chat/internal/app"
)

// rpcBotTaskSteer 让 leader 向运行中的任务注入一条提示/警告（走 session/inject）。
func (s *Supervisor) rpcBotTaskSteer(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
		Level     string `json:"level,omitempty"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID <= 0 {
		return nil, errors.New("bot.task.steer 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	level := strings.ToLower(strings.TrimSpace(p.Level))
	if level == "" {
		level = app.SteerHint
	}
	var op error
	if !s.app.OnUI(func() {
		op = s.app.BotTaskSteer(botID, p.TaskID, level, p.Message)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"taskId": p.TaskID, "level": level, "injected": true}, nil
}

// rpcBotTaskProgress 返回任务的生命周期快照与最新执行片段。
func (s *Supervisor) rpcBotTaskProgress(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID <= 0 {
		return nil, errors.New("bot.task.progress 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.BotTaskProgress
		op  error
	)
	if !s.app.OnUI(func() {
		out, op = s.app.BotTaskProgress(botID, p.TaskID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}
