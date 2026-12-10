package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"ada_chat/internal/app"
)

// acpTeamCreate 让发起会话的机器人创建项目组并自任 leader。
//
// 身份同样由会话绑定确定:模型不能凭空代别人建组。返回的快照与 team/info 同形,
// agent 可以直接接着看成员与工作区。
func (s *Supervisor) acpTeamCreate(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		app.CreateTeamOps
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || strings.TrimSpace(p.Name) == "" {
		return nil, errors.New("team/create 参数非法:需要 sessionId 与 name")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.TeamOpsInfo
	var op error
	if !s.app.OnUI(func() { out, op = s.app.CreateTeamForBot(botID, p.CreateTeamOps) }) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// acpTeamInfo 返回当前会话所属机器人所在的项目组快照。
func (s *Supervisor) acpTeamInfo(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/info 需要 sessionId")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.TeamOpsInfo
	var op error
	if !s.app.OnUI(func() { out, op = s.app.TeamInfoForBot(botID) }) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

func (s *Supervisor) acpTeamMemoryAdd(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string   `json:"sessionId"`
		Text      string   `json:"text"`
		Tags      []string `json:"tags,omitempty"`
		Pinned    bool     `json:"pinned,omitempty"`
		Key       string   `json:"key,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/memory/add 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var rec *app.TeamMemoryRecord
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		rec, op = s.app.TeamMemoryAdd(team.ID, botID, p.Text, p.Tags, p.Pinned, p.Key)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return rec, nil
}

func (s *Supervisor) acpTeamMemoryList(r *instance, params json.RawMessage, search bool) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Query     string `json:"query,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/memory 参数非法")
	}
	if !search {
		p.Query = ""
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.TeamMemoryInfo
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		out, op = s.app.TeamMemoryList(team.ID, p.Query, p.Limit)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

func (s *Supervisor) acpTeamMemoryForget(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/memory/forget 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		op = s.app.TeamMemoryForget(team.ID, botID, p.ID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"removed": true, "id": p.ID}, nil
}

// acpTeamAssign 是 leader → 成员的任务指派。wait=true 时等成员完成再返回；
// 等待期间 ada:host.invoke 的桥会发 tools/progress 心跳，不会触发 2 分钟空闲超时。
func (s *Supervisor) acpTeamAssign(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID      string   `json:"sessionId"`
		To             string   `json:"to"`
		Title          string   `json:"title"`
		Brief          string   `json:"brief"`
		Wait           *bool    `json:"wait,omitempty"`
		TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
		Key            string   `json:"key,omitempty"`
		WriteSet       []string `json:"writeSet,omitempty"`
		ReadOnly       bool     `json:"readOnly,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/assign 参数非法")
	}
	bind, err := s.binding(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	botID := bind.BotID
	// 默认异步：阻塞等待会占住 TS 运行时，导致同一轮的 bot_send 等工具无法执行。
	wait := false
	if p.Wait != nil {
		wait = *p.Wait
	}
	timeout := time.Duration(p.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	if timeout > 1500*time.Second {
		timeout = 1500 * time.Second
	}
	var task *app.TeamTask
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		task, op = s.app.TeamTaskAssign(team.ID, botID, p.To, p.Title, p.Brief, p.Key, p.ReadOnly, p.WriteSet)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	if !wait && task != nil {
		taskID := task.ID
		if !s.app.OnUI(func() { s.app.SetTeamTaskOrigin(taskID, botID, bind.SessionID) }) {
			return nil, errors.New("界面线程未响应")
		}
		return taskSnapshot(task), nil
	}
	if task == nil {
		return nil, errors.New("任务创建失败")
	}
	ch := s.app.TeamTaskWaitChan(task.ID)
	select {
	case <-ch:
	case <-ctx.Done():
	case <-time.After(timeout):
	}
	var out app.TeamTask
	if !s.app.OnUI(func() {
		if t := s.app.TeamTaskByID(task.ID); t != nil {
			out = *t
		}
	}) {
		return nil, errors.New("界面线程未响应")
	}
	return out, nil
}

func taskSnapshot(t *app.TeamTask) app.TeamTask {
	if t == nil {
		return app.TeamTask{}
	}
	return *t
}

func (s *Supervisor) acpTeamTasks(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status,omitempty"`
		Bot       string `json:"bot,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/tasks 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out    []*app.TeamTask
		counts map[string]int
		op     error
	)
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		filterBot := 0
		if strings.TrimSpace(p.Bot) != "" {
			target, rerr := s.app.ResolveBot(p.Bot)
			if rerr != nil {
				op = rerr
				return
			}
			filterBot = target.ID
		}
		out = s.app.TeamTaskList(team.ID, strings.TrimSpace(p.Status), filterBot)
		counts = s.app.TeamTaskCounts(team.ID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	limit := p.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return map[string]any{"tasks": out, "counts": counts}, nil
}

func (s *Supervisor) acpTeamResult(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
		Offset    int    `json:"offset,omitempty"`
		MaxChars  int    `json:"maxChars,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 {
		return nil, errors.New("team/result 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		text   string
		next   int
		status string
		op     error
	)
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		text, next, status, op = s.app.TeamTaskResult(team.ID, p.TaskID, p.Offset, p.MaxChars)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"taskId": p.TaskID, "status": status, "text": text, "nextOffset": next, "done": next == 0}, nil
}

func (s *Supervisor) acpTeamCancel(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 {
		return nil, errors.New("team/cancel 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out *app.TeamTask
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		out, op = s.app.CancelTeamTask(team.ID, botID, p.TaskID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}
