package bot

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"ada_chat/internal/app"
)

// rpcTeamCreate 让发起会话的机器人创建项目组并自任 leader。
//
// 身份同样由会话绑定确定:模型不能凭空代别人建组。返回的快照与 team/info 同形,
// agent 可以直接接着看成员与工作区。
func (s *Supervisor) rpcTeamCreate(r *instance, params json.RawMessage) (any, error) {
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

// rpcTeamInfo 返回当前会话所属机器人所在的项目组快照。
func (s *Supervisor) rpcTeamInfo(r *instance, params json.RawMessage) (any, error) {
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

func (s *Supervisor) rpcTeamMemoryAdd(r *instance, params json.RawMessage) (any, error) {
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

func (s *Supervisor) rpcTeamMemoryList(r *instance, params json.RawMessage, search bool) (any, error) {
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

func (s *Supervisor) rpcTeamMemoryForget(r *instance, params json.RawMessage) (any, error) {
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

// rpcTeamAssign 是 leader → 成员的任务指派。wait=true 时等成员完成再返回；
// 等待期间 ada:host.invoke 的桥会发 tools/progress 心跳，不会触发 2 分钟空闲超时。
func (s *Supervisor) rpcTeamAssign(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		// To 只接受数字成员 id(json number)。用 RawMessage 接收是为了在模型误传
		// 名字时给出明确错误，而不是让 encoding/json 只报一句参数类型不匹配。
		To             json.RawMessage `json:"to"`
		Title          string          `json:"title"`
		Brief          string          `json:"brief"`
		Wait           *bool           `json:"wait,omitempty"`
		TimeoutSeconds int             `json:"timeoutSeconds,omitempty"`
		Key            string          `json:"key,omitempty"`
		WriteSet       []string        `json:"writeSet,omitempty"`
		ReadOnly       bool            `json:"readOnly,omitempty"`
		ItemID         int             `json:"itemId,omitempty"`
		// ReuseSessionID 是目标成员已有会话的宿主 id；0 表示新开任务会话。
		// 不能与上面的 SessionID 合并：后者是调用方 leader 的 RPC 绑定。
		ReuseSessionID int `json:"reuseSessionId,omitempty"`
		// BranchFromSessionID 复制该成员已有会话的上下文为新分支会话，原会话不动。
		BranchFromSessionID int `json:"branchFromSessionId,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/assign 参数非法")
	}
	var targetBotID int
	if len(p.To) == 0 || string(p.To) == "null" {
		return nil, errors.New("team/assign 缺少 to：必须是 team_info 里的成员数字 botId，不能使用名字")
	}
	if err := json.Unmarshal(p.To, &targetBotID); err != nil || targetBotID <= 0 {
		return nil, errors.New("team/assign 的 to 必须是 team_info 里的成员数字 botId，不能使用名字")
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
	// 任务对象归界面线程所有:状态、冲突清单随时会被改。只把 id 带出 OnUI,
	// 要回给模型的内容在界面线程上取快照,带指针出去再读是数据竞争。
	var (
		taskID int
		op     error
	)
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		task, aerr := s.app.TeamTaskAssignWithOptions(team.ID, botID, targetBotID, p.Title, p.Brief, p.Key,
			p.ReadOnly, p.WriteSet, p.ItemID, p.ReuseSessionID, p.BranchFromSessionID)
		if aerr != nil {
			op = aerr
			return
		}
		if task == nil {
			op = errors.New("任务创建失败")
			return
		}
		taskID = task.ID
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	if !wait {
		var snap app.TeamTask
		if !s.app.OnUI(func() {
			s.app.SetTeamTaskOrigin(taskID, botID, bind.SessionID)
			snap = taskSnapshot(s.app.TeamTaskByID(taskID))
		}) {
			return nil, errors.New("界面线程未响应")
		}
		return snap, nil
	}
	if taskID == 0 {
		return nil, errors.New("任务创建失败")
	}
	ch := s.app.TeamTaskWaitChan(taskID)
	select {
	case <-ch:
	case <-ctx.Done():
	case <-time.After(timeout):
	}
	var out app.TeamTask
	if !s.app.OnUI(func() {
		out = taskSnapshot(s.app.TeamTaskByID(taskID))
	}) {
		return nil, errors.New("界面线程未响应")
	}
	return out, nil
}

// taskSnapshot 取任务的深拷贝。切片字段要连底层数组一起拷:浅拷贝仍和原对象共享
// 底层数组,界面线程往后追加冲突条目时照样竞争。新增切片/映射字段时记得一起拷,
// TestTaskSnapshotCopiesEverySlice 会盯着。
func taskSnapshot(t *app.TeamTask) app.TeamTask {
	if t == nil {
		return app.TeamTask{}
	}
	out := *t
	out.WriteSet = slices.Clone(t.WriteSet)
	out.MergeConflicts = slices.Clone(t.MergeConflicts)
	out.Conflicts = slices.Clone(t.Conflicts)
	out.OutOfScope = slices.Clone(t.OutOfScope)
	out.ForeignChanges = slices.Clone(t.ForeignChanges)
	out.ChangedFiles = slices.Clone(t.ChangedFiles)
	out.DiffFileStats = slices.Clone(t.DiffFileStats)
	if t.ResolvedFiles != nil {
		out.ResolvedFiles = make(map[string]string, len(t.ResolvedFiles))
		for p, action := range t.ResolvedFiles {
			out.ResolvedFiles[p] = action
		}
	}
	return out
}

func (s *Supervisor) rpcTeamTasks(r *instance, params json.RawMessage) (any, error) {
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
	// 列表和计数都在界面线程上定下来:任务对象归它所有,带指针出去再编码是数据竞争。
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
		tasks := s.app.TeamTaskList(team.ID, strings.TrimSpace(p.Status), filterBot)
		out = make([]*app.TeamTask, 0, len(tasks))
		for _, t := range tasks {
			snap := taskSnapshot(t)
			out = append(out, &snap)
		}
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

func (s *Supervisor) rpcTeamResult(r *instance, params json.RawMessage) (any, error) {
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

func (s *Supervisor) rpcTeamCancel(r *instance, params json.RawMessage) (any, error) {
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
	// 取消后的任务内容在界面线程上取快照,理由同 team/assign。
	var out *app.TeamTask
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		canceled, cerr := s.app.CancelTeamTask(team.ID, botID, p.TaskID)
		if cerr != nil {
			op = cerr
			return
		}
		snap := taskSnapshot(canceled)
		out = &snap
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcTeamStopSession 是 leader 停止成员会话的入口。身份仍由调用方会话绑定决定：
// 模型只能选本组成员和它的会话，不能借由参数伪造 leader 或跨组停止。
func (s *Supervisor) rpcTeamStopSession(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID       string `json:"sessionId"`
		BotID           int    `json:"botId"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
		Reason          string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.BotID <= 0 {
		return nil, errors.New("team/stopSession 参数非法：需要 sessionId 与 botId")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.TeamSessionStopResult
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		out, op = s.app.TeamStopSession(team.ID, botID, p.BotID, p.TargetSessionID, p.Reason)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcTeamResolve 是 leader 对任务副本冲突/写集外文件的逐文件裁决。
// 身份由会话绑定确定，只能裁决自己项目组里的任务；参数 decisions 是
// 路径 -> copy/source/skip，校验与执行在 app.TeamTaskResolveFiles。
func (s *Supervisor) rpcTeamResolve(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string            `json:"sessionId"`
		TaskID    int               `json:"taskId"`
		Decisions map[string]string `json:"decisions"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 || len(p.Decisions) == 0 {
		return nil, errors.New("team/resolve 参数非法：需要 sessionId、taskId 与 decisions（路径->copy/source/skip）")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out *app.TeamResolveResult
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		out, op = s.app.TeamTaskResolveFiles(team.ID, p.TaskID, p.Decisions)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		// 部分文件已生效时 out 带剩余现场，一并回给 leader 再报错。
		if out != nil {
			return map[string]any{"result": out, "error": op.Error()}, nil
		}
		return nil, op
	}
	return out, nil
}
