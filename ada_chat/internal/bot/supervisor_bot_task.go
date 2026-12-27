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

// rpcBotTaskCreate 让发起会话的机器人给自己建编排并自任 leader。
//
// 身份由会话绑定确定:leader 就是调用方,模型不能代别人建编排。
// 返回的快照与 bot.task.info 同形,agent 可以直接接着看名单与基准工作区。
func (s *Supervisor) rpcBotTaskCreate(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		app.CreateOrchOps
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("bot.task.create 参数非法:需要 sessionId")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.BotTaskInfo
	var op error
	if !s.app.OnUI(func() { out, op = s.app.CreateOrchForBot(botID, p.CreateOrchOps) }) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcBotTaskInfo 返回调用方编排(或它所在名单)的快照。
func (s *Supervisor) rpcBotTaskInfo(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("bot.task.info 需要 sessionId")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.BotTaskInfo
	var op error
	if !s.app.OnUI(func() { out, op = s.app.BotTaskInfoForBot(botID) }) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcBotTaskAssign 是 leader → 名单成员的任务指派;leader 即调用方。wait=true 时等成员完成再返回；
// 等待期间 ada:host.invoke 的桥会发 tools/progress 心跳，不会触发 2 分钟空闲超时。
func (s *Supervisor) rpcBotTaskAssign(r *instance, ctx context.Context, params json.RawMessage) (any, error) {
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
		// BriefRefs 关联 leader 本轮任务契约条目 id(D1/A1…,可选)。
		BriefRefs []string `json:"briefRefs,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("bot.task.assign 参数非法")
	}
	var targetBotID int
	if len(p.To) == 0 || string(p.To) == "null" {
		return nil, errors.New("bot.task.assign 缺少 to：必须是 bot_task_info 里的成员数字 botId，不能使用名字")
	}
	if err := json.Unmarshal(p.To, &targetBotID); err != nil || targetBotID <= 0 {
		return nil, errors.New("bot.task.assign 的 to 必须是 bot_task_info 里的成员数字 botId，不能使用名字")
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
		task, aerr := s.app.BotTaskAssignFull(botID, targetBotID, p.Title, p.Brief, p.Key,
			p.ReadOnly, p.WriteSet, app.BotTaskAssignOptions{
				ReuseSessionID: p.ReuseSessionID, BranchFromSessionID: p.BranchFromSessionID,
				BriefRefs: p.BriefRefs, OriginSessionID: bind.SessionID,
			})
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
		var snap app.BotTask
		if !s.app.OnUI(func() {
			s.app.SetBotTaskOrigin(taskID, botID, bind.SessionID)
			snap = taskSnapshot(s.app.BotTaskByID(taskID))
		}) {
			return nil, errors.New("界面线程未响应")
		}
		return snap, nil
	}
	if taskID == 0 {
		return nil, errors.New("任务创建失败")
	}
	ch := s.app.BotTaskWaitChan(taskID)
	select {
	case <-ch:
	case <-ctx.Done():
	case <-time.After(timeout):
	}
	var out app.BotTask
	if !s.app.OnUI(func() {
		out = taskSnapshot(s.app.BotTaskByID(taskID))
	}) {
		return nil, errors.New("界面线程未响应")
	}
	return out, nil
}

// taskSnapshot 取任务的深拷贝。切片字段要连底层数组一起拷:浅拷贝仍和原对象共享
// 底层数组,界面线程往后追加冲突条目时照样竞争。新增切片/映射字段时记得一起拷,
// TestTaskSnapshotCopiesEverySlice 会盯着。
func taskSnapshot(t *app.BotTask) app.BotTask {
	if t == nil {
		return app.BotTask{}
	}
	out := *t
	out.BriefRefs = slices.Clone(t.BriefRefs)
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

func (s *Supervisor) rpcBotTaskList(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status,omitempty"`
		Bot       string `json:"bot,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("bot.task.list 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		out    []*app.BotTask
		counts map[string]int
		op     error
	)
	// 列表和计数都在界面线程上定下来:任务对象归它所有,带指针出去再编码是数据竞争。
	if !s.app.OnUI(func() {
		filterBot := 0
		if strings.TrimSpace(p.Bot) != "" {
			target, rerr := s.app.ResolveBot(p.Bot)
			if rerr != nil {
				op = rerr
				return
			}
			filterBot = target.ID
		}
		tasks := s.app.BotTaskList(botID, strings.TrimSpace(p.Status), filterBot)
		out = make([]*app.BotTask, 0, len(tasks))
		for _, t := range tasks {
			snap := taskSnapshot(t)
			out = append(out, &snap)
		}
		counts = s.app.BotTaskCounts(botID)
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

func (s *Supervisor) rpcBotTaskResult(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
		Offset    int    `json:"offset,omitempty"`
		MaxChars  int    `json:"maxChars,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 {
		return nil, errors.New("bot.task.result 参数非法")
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
		text, next, status, op = s.app.BotTaskResult(botID, p.TaskID, p.Offset, p.MaxChars)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"taskId": p.TaskID, "status": status, "text": text, "nextOffset": next, "done": next == 0}, nil
}

func (s *Supervisor) rpcBotTaskCancel(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		TaskID    int    `json:"taskId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 {
		return nil, errors.New("bot.task.cancel 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	// 取消后的任务内容在界面线程上取快照,理由同 bot.task.assign。
	var out *app.BotTask
	var op error
	if !s.app.OnUI(func() {
		canceled, cerr := s.app.CancelBotTask(botID, p.TaskID)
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

// rpcBotTaskStopSession 是 leader 停止成员会话的入口。身份仍由调用方会话绑定决定：
// 模型只能选自己名单里的成员和它的会话，不能借由参数伪造 leader。
func (s *Supervisor) rpcBotTaskStopSession(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID       string `json:"sessionId"`
		BotID           int    `json:"botId"`
		TargetSessionID int    `json:"targetSessionId,omitempty"`
		Reason          string `json:"reason,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.BotID <= 0 {
		return nil, errors.New("bot.task.stopSession 参数非法：需要 sessionId 与 botId")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out app.BotTaskStopSessionResult
	var op error
	if !s.app.OnUI(func() {
		out, op = s.app.BotTaskStopSession(botID, p.BotID, p.TargetSessionID, p.Reason)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcBotTaskResolve 是 leader 对任务副本冲突/写集外文件的逐文件裁决。
// 身份由会话绑定确定，只能裁决自己派的任务；参数 decisions 是
// 路径 -> copy/source/skip，校验与执行在 app.BotTaskResolveFiles。
func (s *Supervisor) rpcBotTaskResolve(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string            `json:"sessionId"`
		TaskID    int               `json:"taskId"`
		Decisions map[string]string `json:"decisions"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.TaskID == 0 || len(p.Decisions) == 0 {
		return nil, errors.New("bot.task.resolve 参数非法：需要 sessionId、taskId 与 decisions（路径->copy/source/skip）")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out *app.BotTaskResolveResult
	var op error
	if !s.app.OnUI(func() {
		out, op = s.app.BotTaskResolveFiles(botID, p.TaskID, p.Decisions)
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
