package bot

import (
	"encoding/json"
	"errors"
	"strings"

	"ada_chat/internal/app"
)

// rpcTeamSteer 让 leader 向运行中的任务注入一条提示/警告（走 session/inject）。
func (s *Supervisor) rpcTeamSteer(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
		Level     string `json:"level,omitempty"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID <= 0 {
		return nil, errors.New("team/steer 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	level := strings.ToLower(strings.TrimSpace(p.Level))
	if level == "" {
		level = app.TeamSteerHint
	}
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		op = s.app.TeamTaskSteer(team.ID, botID, p.TaskID, level, p.Message)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"taskId": p.TaskID, "level": level, "injected": true}, nil
}

// rpcTeamProgress 返回任务的生命周期快照与最新执行片段。
func (s *Supervisor) rpcTeamProgress(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID <= 0 {
		return nil, errors.New("team/progress 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out app.TeamTaskProgress
		op  error
	)
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		out, op = s.app.TeamTaskProgress(team.ID, p.TaskID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}
