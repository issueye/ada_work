package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxBotTaskTitle       = 80
	MaxBotTaskBrief       = 8000
	MaxBotTaskResultRunes = 32000
	// MaxBotTaskRunning 是单个 leader 同时运行的任务上限。
	MaxBotTaskRunning = 8
	// MaxBotTaskQueuedPerBot 是单个成员的任务排队上限。
	MaxBotTaskQueuedPerBot = 4
)

var closedTaskWait = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// BotTaskAssign 由 leader 按成员数字 id 指派任务给自己名单里的成员。UI 线程方法。
// leader 身份即调用方:编排挂在 leader 机器人身上,没有单独的组 id 可传。
// 默认每个任务新开托管任务会话；要接续成员的已有会话用 BotTaskAssignWithSession。
// targetBotID 必须是 bot_task_info 返回的数字 botId,不按名字解析,避免同名、
// 改名或模型抄错称呼时把任务派给错误的人。
func (a *App) BotTaskAssign(leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string) (*BotTask, error) {
	return a.botTaskAssign(leaderID, targetBotID, title, brief, key, readOnly, writeSet, BotTaskAssignOptions{})
}

// BotTaskAssignOptions 是派单的可选项:会话选择与契约条目关联。
// 位置参数已够多,新选项只进这里,不再往签名尾部堆。
type BotTaskAssignOptions struct {
	// ReuseSessionID 接续成员已有会话;BranchFromSessionID 从已有
	// 会话分支新开;两者互斥,都为 0 时新开任务会话。
	ReuseSessionID      int
	BranchFromSessionID int
	// BriefRefs 关联 leader 本轮任务契约条目 id(D1/A1…,可选,
	// 最多 8 个):落盘进 BotTask,成员 prompt 与列表呈现。
	BriefRefs []string
	// OriginSessionID 是 leader 派单所在会话:briefRefs 悬空/
	// 已取代只对照该会话当前契约校验(评审低 12,复核残余
	// 批4);不借其它会话或本会话历史契约,0/无当前契约时
	// 带 briefRefs 直接报错。
	OriginSessionID int
}

// BotTaskAssignWithSession 与 BotTaskAssign 相同，但允许模型指定
// reuseSessionID：复用目标成员的一条已有会话，保留它的上下文。0 表示按默认
// 新开任务会话。复用会话若不属目标成员、已归档、正在生成或已被未结束任务
// 占用，会明确报错，不会悄悄换成另一条会话。
func (a *App) BotTaskAssignWithSession(leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, reuseSessionID int) (*BotTask, error) {
	if reuseSessionID < 0 {
		return nil, fmt.Errorf("复用会话 id 非法")
	}
	return a.botTaskAssign(leaderID, targetBotID, title, brief, key, readOnly, writeSet, BotTaskAssignOptions{ReuseSessionID: reuseSessionID})
}

// BotTaskAssignWithOptions 是指派任务的完整入口：reuseSessionId 接续一条
// 空闲旧会话，branchFromSessionId 则复制一条旧会话的上下文为新的分支会话再
// 开会话。两者互斥；都不传（0）则照旧新开任务会话。
func (a *App) BotTaskAssignWithOptions(leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, reuseSessionID, branchFromSessionID int) (*BotTask, error) {
	if reuseSessionID < 0 || branchFromSessionID < 0 {
		return nil, fmt.Errorf("会话 id 非法")
	}
	if reuseSessionID > 0 && branchFromSessionID > 0 {
		return nil, fmt.Errorf("reuseSessionId 和 branchFromSessionId 只能选一个：接续原会话，或从原会话分支新开会话")
	}
	return a.botTaskAssign(leaderID, targetBotID, title, brief, key, readOnly, writeSet,
		BotTaskAssignOptions{ReuseSessionID: reuseSessionID, BranchFromSessionID: branchFromSessionID})
}

// BotTaskAssignFull 是带全部可选项(含 briefRefs)的派单入口,
// RPC 层用它;校验口径与 BotTaskAssignWithOptions 一致。
func (a *App) BotTaskAssignFull(leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, opts BotTaskAssignOptions) (*BotTask, error) {
	if opts.ReuseSessionID < 0 || opts.BranchFromSessionID < 0 {
		return nil, fmt.Errorf("会话 id 非法")
	}
	if opts.ReuseSessionID > 0 && opts.BranchFromSessionID > 0 {
		return nil, fmt.Errorf("reuseSessionId 和 branchFromSessionId 只能选一个：接续原会话，或从原会话分支新开会话")
	}
	return a.botTaskAssign(leaderID, targetBotID, title, brief, key, readOnly, writeSet, opts)
}

func (a *App) botTaskAssign(leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, opts BotTaskAssignOptions) (*BotTask, error) {
	reuseSessionID, branchFromSessionID := opts.ReuseSessionID, opts.BranchFromSessionID
	o := a.OrchestrationOf(leaderID)
	if o == nil {
		return nil, fmt.Errorf("当前机器人没有编排;先用 bot_task_create 建编排并加成员")
	}
	if o.Isolation == IsolationWorktree {
		return nil, fmt.Errorf("编排的隔离模式是 worktree，尚未实现；请改成 copy 或 shared")
	}
	if targetBotID <= 0 {
		return nil, fmt.Errorf("bot_task_assign 的目标必须是 bot_task_info 中的成员数字 botId，不能使用名字")
	}
	target := a.BotByID(targetBotID)
	if target == nil {
		return nil, fmt.Errorf("成员 botId #%d 不存在", targetBotID)
	}
	if !o.HasMember(target.ID) {
		return nil, fmt.Errorf("目标机器人不在你的编排名单里")
	}
	if target.ID == leaderID {
		return nil, fmt.Errorf("不能把任务指派给自己")
	}
	title = strings.TrimSpace(title)
	brief = strings.TrimSpace(brief)
	if title == "" {
		return nil, fmt.Errorf("任务标题不能为空")
	}
	if utf8.RuneCountInString(title) > MaxBotTaskTitle {
		return nil, fmt.Errorf("任务标题不能超过 %d 字符", MaxBotTaskTitle)
	}
	if brief == "" {
		return nil, fmt.Errorf("任务说明不能为空")
	}
	if utf8.RuneCountInString(brief) > MaxBotTaskBrief {
		return nil, fmt.Errorf("任务说明不能超过 %d 字符", MaxBotTaskBrief)
	}
	// briefRefs 形态不对直接报错不静默丢弃(与 plan seam 同口径)。
	briefRefs, err := validateBriefRefs(opts.BriefRefs)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key != "" {
		for _, old := range a.Tasks {
			if old != nil && old.LeaderID == leaderID && old.Key == key {
				// 幂等命中但新 briefRefs 与已建任务不同:明示
				// 拒绝,不静默丢弃新关联(评审低 12);要改关联
				// 换幂等键重派。
				if !sameBriefRefs(old.BriefRefs, briefRefs) {
					return nil, fmt.Errorf("幂等键 %q 已有任务 #%d,其 briefRefs 为 %v,与本次 %v 不同;关联不会被静默改写,请换幂等键重派", key, old.ID, old.BriefRefs, briefRefs)
				}
				return old, nil
			}
		}
	}
	// briefRefs 悬空/已取代对照 leader 契约校验(评审低 12):
	// 契约在 leader 派单会话上,找不到契约或条目不存在/已被
	// 取代都明示报错,不让断链进成员 prompt 与验收对照。
	if len(briefRefs) > 0 {
		if err := a.validateBotTaskBriefRefs(leaderID, opts.OriginSessionID, briefRefs); err != nil {
			return nil, err
		}
	}
	if reuseSessionID > 0 {
		if _, err := a.reusableBotTaskSession(target.ID, reuseSessionID, 0); err != nil {
			return nil, err
		}
	}
	var branchSource *Session
	if branchFromSessionID > 0 {
		src, err := a.branchableBotTaskSession(target.ID, branchFromSessionID)
		if err != nil {
			return nil, err
		}
		branchSource = src
	}
	running, queued := 0, 0
	for _, task := range a.Tasks {
		if task == nil || task.LeaderID != leaderID {
			continue
		}
		if task.Status == BotTaskRunning {
			running++
		}
		if task.Status == BotTaskQueued && task.BotID == target.ID {
			queued++
		}
	}
	if running >= MaxBotTaskRunning {
		return nil, fmt.Errorf("同时运行的任务已达上限 %d", MaxBotTaskRunning)
	}
	if queued >= MaxBotTaskQueuedPerBot {
		return nil, fmt.Errorf("成员「%s」的排队任务已达上限 %d", target.Name, MaxBotTaskQueuedPerBot)
	}
	// 写集只做最基本的路径校验；真正的调度/应用在 copy 与 shared 的后续实现里。
	cleanSet := make([]string, 0, len(writeSet))
	for _, p := range writeSet {
		p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
			return nil, fmt.Errorf("非法写集路径: %s", p)
		}
		cleanSet = append(cleanSet, p)
	}
	now := a.now()
	task := &BotTask{
		ID: a.id(), LeaderID: leaderID, BotID: target.ID, Title: title, Brief: brief, BriefRefs: briefRefs,
		// 工作区是任务属性:派单时从编排基准快照,之后改基准不影响这个任务。
		Workspace: o.Workspace,
		Key:       key, Status: BotTaskQueued, Isolation: IsolationShared,
		WriteSet: cleanSet, Managed: len(cleanSet) > 0, ReadOnly: readOnly,
		CreatedAt: now, ReuseSessionID: reuseSessionID, wait: make(chan struct{}),
	}
	if o.Isolation == IsolationCopy {
		if err := a.createBotTaskCopy(o, task); err != nil {
			return nil, err
		}
	} else {
		task.Isolation = IsolationShared
	}
	if branchSource != nil {
		// 复制来源上下文为一个独立新会话，再把任务接到这条分支上。
		branch := a.newBranchSession(branchSource)
		a.Sessions = append([]*Session{branch}, a.Sessions...)
		task.ReuseSessionID = branch.ID
		task.BranchFromSessionID = branchSource.ID
	}
	a.Tasks = append(a.Tasks, task)
	a.persist()
	a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
	// copy 任务各有副本与进程,同成员可并行(含被多个 leader 引用时);
	// shared 任务同成员串行且与成员自身会话互斥,见 sharedBotTaskCanStart。
	if task.Isolation != IsolationCopy && !a.sharedBotTaskCanStart(task) {
		return task, nil
	}
	a.startBotTask(task)
	return task, nil
}

// sameBriefRefs 按集合比较两组已归一的 briefRefs。
func sameBriefRefs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, r := range a {
		seen[r] = true
	}
	for _, r := range b {
		if !seen[r] {
			return false
		}
	}
	return true
}

// leaderBriefFor 取 leader 派单的当前契约(复核残余批4):
// 只认 origin 会话当前一轮的契约——会话末条助手消息带契约,
// 或生成中的助手消息带契约(其后只有 steer 用户消息)。不借
// 其它会话的契约,也不借本会话历史轮次的最新契约:新轮次
// 无契约(AGENT/纯答复)时借旧契约校验会让断链冒充关联。
func (a *App) leaderBriefFor(leaderID, originSessionID int) *TaskBrief {
	if originSessionID <= 0 {
		return nil
	}
	s := a.SessionByID(originSessionID)
	if s == nil || s.BotID != leaderID || s.Archived {
		return nil
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil || m.Role != RoleAssistant {
			continue
		}
		// 最新助手消息就是当前轮:其后有消息且已不在生成,
		// 说明新请求已进来、这一轮已是历史。
		if i != len(s.Messages)-1 && !m.Streaming {
			return nil
		}
		return m.Brief
	}
	return nil
}

func (a *App) validateBotTaskBriefRefs(leaderID, originSessionID int, refs []string) error {
	brief := a.leaderBriefFor(leaderID, originSessionID)
	if brief == nil {
		return fmt.Errorf("briefRefs %v 无从关联:本会话当前没有任务契约(机器人模式接活才生成,不借其它会话/历史契约);请去掉 briefRefs 或在本会话契约轮次派单", refs)
	}
	byID := map[string]BriefItem{}
	for _, it := range brief.items() {
		byID[strings.ToUpper(it.ID)] = it
	}
	for _, ref := range refs {
		it, ok := byID[ref]
		if !ok {
			return fmt.Errorf("briefRefs 引用不存在的契约条目 %s,核对不会认它;请改关联现行条目或去掉", ref)
		}
		if it.SupersededBy != "" {
			return fmt.Errorf("briefRefs 关联已被取代的契约条目 %s,核对以 %s 为准,请改关联 %s", ref, it.SupersededBy, it.SupersededBy)
		}
	}
	return nil
}

// botForSend 返回发送这一轮应使用的机器人视图:任务会话用任务进程克隆
// (cwd 是任务属性工作区——copy 副本或 shared 基准,LeaderID 指明编排),
// 普通会话用成员常驻实例(自己的 Workspace)。克隆不写回 a.Bots。
func (a *App) botForSend(s *Session) *Bot {
	b := a.BotByID(s.BotID)
	if b == nil || s.TaskID == 0 {
		return b
	}
	task := a.BotTaskByID(s.TaskID)
	if task == nil {
		return b
	}
	ws := task.Workspace
	if task.CopyPath != "" {
		ws = task.CopyPath
	}
	if ws == "" {
		return b
	}
	clone := *b
	clone.TaskID = task.ID
	clone.TaskWorkspace = ws
	clone.LeaderID = task.LeaderID
	clone.State = BotRunning
	return &clone
}

// botTaskUsingSession 返回正在排队或运行、且已经占用这条会话的任务（exceptTaskID
// 用于 startBotTask 校验自己）。派发时选中复用会话会写入 ReuseSessionID，
// 但直到真正启动前 SessionID 仍为 0，所以两个字段都要看。
func (a *App) botTaskUsingSession(sessionID, exceptTaskID int) *BotTask {
	if sessionID <= 0 {
		return nil
	}
	for _, task := range a.Tasks {
		if task == nil || task.ID == exceptTaskID {
			continue
		}
		if task.Status != BotTaskQueued && task.Status != BotTaskRunning {
			continue
		}
		if task.SessionID == sessionID || task.ReuseSessionID == sessionID {
			return task
		}
	}
	return nil
}

// reusableBotTaskSession 校验一条已有会话是否可以作为目标任务的工作会话。
// 它必须属于目标成员、未归档、不在生成中，也不能被未结束任务占用。
func (a *App) reusableBotTaskSession(targetBotID, sessionID, exceptTaskID int) (*Session, error) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return nil, fmt.Errorf("会话 #%d 不存在", sessionID)
	}
	if s.BotID != targetBotID {
		return nil, fmt.Errorf("会话 #%d 不属于目标成员", sessionID)
	}
	if s.Archived {
		return nil, fmt.Errorf("会话 #%d 已归档，不能用于任务；请选未归档会话或省略 reuseSessionId 新开会话", sessionID)
	}
	if busy := a.botTaskUsingSession(sessionID, exceptTaskID); busy != nil {
		return nil, fmt.Errorf("会话 #%d 已被任务 #%d 占用；等它结束后再复用，或省略 reuseSessionId 新开会话", sessionID, busy.ID)
	}
	if s.Running() {
		return nil, fmt.Errorf("会话 #%d 正在生成，等它结束后再复用，或省略 reuseSessionId 新开会话", sessionID)
	}
	return s, nil
}

// stopTaskProcess 停掉任务级进程(copy 副本或 shared 基准 cwd)。
// 引擎不支持任务进程、或者进程已经不在时什么都不做;成员常驻进程不受影响。
func (a *App) stopTaskProcess(task *BotTask) {
	if task == nil || (task.CopyPath == "" && task.Workspace == "") {
		return
	}
	engine, ok := a.Engine.(BotTaskEngine)
	if !ok {
		return
	}
	b := a.BotByID(task.BotID)
	if b == nil {
		return
	}
	clone := *b
	clone.TaskID = task.ID
	clone.TaskWorkspace = task.Workspace
	if task.CopyPath != "" {
		clone.TaskWorkspace = task.CopyPath
	}
	clone.LeaderID = task.LeaderID
	_ = engine.StopTask(&clone, task.ID)
}

// ActiveTaskCount 返回某些机器人名下还没结束(排队或运行中)的编排任务数。
// 界面在移出成员、删除机器人之前用它决定要不要先确认。
func (a *App) ActiveTaskCount(botIDs ...int) int {
	n := 0
	for _, task := range a.Tasks {
		if task == nil {
			continue
		}
		if task.Status != BotTaskQueued && task.Status != BotTaskRunning {
			continue
		}
		for _, id := range botIDs {
			if task.BotID == id {
				n++
				break
			}
		}
	}
	return n
}

// cancelTasksOfBot 取消某个机器人作为执行者的所有未结束任务(不分 leader),
// reason 写进任务的错误栏,随通知一起发给各 leader。删除机器人时调用。
//
// 以执行者自己的身份收尾,和它在任务板里取消自己的任务走同一条路:发布事件、
// 通知 leader、停任务进程。中间不派下一个任务,全部收完再派一次:边取消边派的话,
// 这个机器人还没轮到的排队任务会被先起起来,再被下一轮循环取消——copy 任务起一次
// 就要复制一遍项目。
func (a *App) cancelTasksOfBot(botID int, reason string) {
	a.cancelTasksWhere(func(task *BotTask) bool { return task.BotID == botID }, botID, reason)
}

// cancelTasksOfMember 只取消某个 leader 名下、由该成员执行的未结束任务
// (移出名单时用;它在别的 leader 那里的任务不受影响)。
func (a *App) cancelTasksOfMember(leaderID, botID int, reason string) {
	a.cancelTasksWhere(func(task *BotTask) bool {
		return task.LeaderID == leaderID && task.BotID == botID
	}, botID, reason)
}

// cancelTasksOfLeader 取消某个 leader 名下的全部未结束任务(删编排/删 leader 时用)。
func (a *App) cancelTasksOfLeader(leaderID int, reason string) {
	a.cancelTasksWhere(func(task *BotTask) bool { return task.LeaderID == leaderID }, leaderID, reason)
}

func (a *App) cancelTasksWhere(match func(*BotTask) bool, actorID int, reason string) {
	bots := map[int]bool{}
	for _, task := range a.Tasks {
		if task == nil || !match(task) {
			continue
		}
		if task.Status != BotTaskQueued && task.Status != BotTaskRunning {
			continue
		}
		bots[task.BotID] = true
		_, _ = a.cancelBotTask(actorID, task.ID, reason, false)
	}
	for botID := range bots {
		a.dispatchAfterTaskReleased(botID)
	}
}

// sharedTaskRunningFor 报告成员是否有 shared 任务正在跑(不分 leader)。
func (a *App) sharedTaskRunningFor(botID int) bool {
	for _, task := range a.Tasks {
		if task != nil && task.BotID == botID && task.Status == BotTaskRunning &&
			task.Isolation == IsolationShared {
			return true
		}
	}
	return false
}

// memberOwnSessionRunning 报告成员自己的会话(非任务会话)是否正在生成。
func (a *App) memberOwnSessionRunning(botID int) bool {
	for _, s := range a.Sessions {
		if s != nil && s.BotID == botID && s.TaskID == 0 && s.Running() {
			return true
		}
	}
	return false
}

// sharedBotTaskCanStart 是 shared 模式的调度:
//   - 同成员串行:该成员已有 shared 任务在跑(任何 leader 的)就等;
//   - 与成员自身会话互斥:成员自己的会话正在生成就等(反过来自身会话的
//     发送在 shared 任务跑着时排队,见 Send/deliverContext/drainQueue);
//   - 同一基准工作区上不同成员的写任务按写集判定:只读可并行,写任务要求
//     双方都声明写集且互不相交,未声明写集的等没有写任务时才启动。
//     基准工作区不同的 shared 任务互不影响(copy 任务在副本里,更不参与)。
func (a *App) sharedBotTaskCanStart(task *BotTask) bool {
	if task == nil || a.botRestartPending(task.BotID) {
		return false
	}
	if a.memberOwnSessionRunning(task.BotID) {
		return false
	}
	for _, other := range a.Tasks {
		if other == nil || other.Status != BotTaskRunning || other.ID == task.ID {
			continue
		}
		if other.Isolation != IsolationShared {
			continue
		}
		if other.BotID == task.BotID {
			return false // 同成员串行,不分 leader
		}
		if !samePath(other.Workspace, task.Workspace) {
			continue
		}
		if task.ReadOnly || other.ReadOnly {
			continue
		}
		if len(task.WriteSet) == 0 || len(other.WriteSet) == 0 {
			return false
		}
		if writeSetsOverlap(task.WriteSet, other.WriteSet) {
			return false
		}
	}
	return true
}

func writeSetsOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasPrefix(x, strings.TrimSuffix(y, "/")+"/") ||
				strings.HasPrefix(y, strings.TrimSuffix(x, "/")+"/") {
				return true
			}
			if matchWriteSet(x, []string{y}) || matchWriteSet(y, []string{x}) {
				return true
			}
		}
	}
	return false
}

func (a *App) startBotTask(task *BotTask) {
	if task == nil || task.Status != BotTaskQueued {
		return
	}
	if a.botRestartPending(task.BotID) {
		// 执行机器人的进程级配置变了,正等它当前这一轮结束换进程:
		// 新任务不在旧进程里起,换完之后由 dispatchBotTasks 派。
		return
	}
	o := a.OrchestrationOf(task.LeaderID)
	b := a.BotByID(task.BotID)
	if o == nil || b == nil {
		task.Status = BotTaskFailed
		task.Error = "编排或成员不存在"
		task.EndedAt = a.now()
		a.closeBotTaskWait(task)
		a.persist()
		a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
		a.dispatchNextBotTask(task.BotID)
		return
	}
	leader := a.BotByID(task.LeaderID)
	reuse := task.ReuseSessionID > 0
	var s *Session
	if reuse {
		reused, err := a.reusableBotTaskSession(b.ID, task.ReuseSessionID, task.ID)
		if err != nil {
			task.Status = BotTaskFailed
			task.Error = "复用会话失败: " + err.Error()
			task.EndedAt = a.now()
			a.closeBotTaskWait(task)
			a.persist()
			a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
			a.dispatchNextBotTask(task.BotID)
			return
		}
		s = reused
		task.SessionID = s.ID
	} else {
		s = &Session{
			ID: a.id(), Title: "任务 · " + task.Title, Preview: "编排任务",
			Updated: a.now(), BotID: b.ID, TaskID: task.ID,
			// 任务会话钉 AGENT:编排执行面不走机器人模式契约/汇报。
			ExecMode: ExecModeAgent,
		}
		a.Sessions = append([]*Session{s}, a.Sessions...)
		task.SessionID = s.ID
	}
	task.Status = BotTaskRunning
	task.StartedAt = a.now()
	task.TimeoutAt = task.StartedAt.Add(30 * time.Minute)
	if task.CopyPath == "" {
		task.Isolation = IsolationShared
		if err := a.snapshotSharedTaskBase(o, task); err != nil {
			task.Status = BotTaskFailed
			task.Error = "共享任务基线失败: " + err.Error()
			task.EndedAt = a.now()
			a.closeBotTaskWait(task)
			a.persist()
			a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
			a.dispatchNextBotTask(task.BotID)
			return
		}
	} else {
		task.Isolation = IsolationCopy
	}
	// 任务进程与成员常驻进程分开:copy 的 cwd 是副本,shared 的 cwd 是任务
	// 基准工作区;成员常驻进程始终用它自己的 Workspace,不被任务借用。
	if engine, ok := a.Engine.(BotTaskEngine); ok {
		clone := *b
		clone.TaskID = task.ID
		clone.TaskWorkspace = task.Workspace
		if task.CopyPath != "" {
			clone.TaskWorkspace = task.CopyPath
		}
		clone.LeaderID = task.LeaderID
		clone.State = BotStarting
		if err := engine.StartTask(&clone, task.ID); err != nil {
			task.Status = BotTaskFailed
			task.Error = "任务进程启动失败: " + err.Error()
			task.EndedAt = a.now()
			a.closeBotTaskWait(task)
			a.persist()
			a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
			a.dispatchNextBotTask(task.BotID)
			return
		}
	}
	a.writeBotTaskFile(o, task, "brief.md", botTaskPrompt(task, leader))
	// 到这里任务副本/进程等启动准备都已成功，再把复用会话标成托管任务会话；
	// 前面失败不能把用户原来的普通会话永久锁成只读。
	s.TaskID = task.ID
	a.persist()
	a.sendText(s, botTaskPrompt(task, leader), nil)
	// 新任务会话固定写自己的标题；复用旧会话则保留原标题，避免用户找不到那条会话。
	if !reuse {
		s.Title = "任务 · " + task.Title
	}
	s.Preview = "来自 " + leader.Name + " 的任务"
	task.Turn = lastTurnID(s)
	a.persist()
	a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
}

func botTaskPrompt(task *BotTask, leader *Bot) string {
	leaderName := "leader"
	if leader != nil {
		leaderName = leader.Name
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【编排任务】#%d · %s\n", task.ID, task.Title)
	fmt.Fprintf(&sb, "leader「%s」指派给你。\n\n%s\n\n", leaderName, task.Brief)
	if len(task.BriefRefs) > 0 {
		sb.WriteString("关联契约条目：" + strings.Join(task.BriefRefs, "、") +
			"（leader 本轮任务契约的条目 id；结果里对照这些条目逐项给证据，leader 按它们验收）\n\n")
	}
	sb.WriteString("要求：\n")
	sb.WriteString("- 完成后直接回答，回答会作为任务结果交给 leader；\n")
	if task.ReadOnly {
		sb.WriteString("- 这是只读任务：不要修改文件。\n")
	} else if task.Isolation == IsolationCopy {
		sb.WriteString("- 这是你的任务副本：改动不会直接影响其他成员；完成后宿主会按基线应用并报告冲突。\n")
	} else {
		sb.WriteString("- 这是共享工作区任务：直接在基准工作区里改，列出你改动/新增/删除的文件路径。\n")
	}
	if len(task.WriteSet) > 0 {
		sb.WriteString("- 尽量只改这些路径：" + strings.Join(task.WriteSet, ", ") + "\n")
	}
	sb.WriteString("- 执行中若收到「leader 提示/警告」，立即按它纠正；不要当成新任务，也不要擅自扩大范围。\n")
	sb.WriteString("- 需要用户决策时直接说明阻塞点，不要假装完成。\n")
	return sb.String()
}

// finishBotTask 由 BotTurnDone/BotTurnFailed 调用；它把成员这一轮映射回任务。
func (a *App) finishBotTask(botID, sessionID, turn int, text string, failed bool, reason string) {
	for _, task := range a.Tasks {
		if task == nil || task.SessionID != sessionID || task.BotID != botID {
			continue
		}
		if task.Status != BotTaskRunning {
			// 同一会话可以被后续任务复用：旧任务的记录还在这里，跳过它继续找本轮任务。
			continue
		}
		if task.Turn != 0 && turn != 0 && task.Turn != turn {
			continue
		}
		task.Result = clipTaskResult(strings.TrimSpace(text))
		task.EndedAt = a.now()
		if task.StartedAt.IsZero() {
			task.StartedAt = task.EndedAt
		}
		task.Elapsed = task.EndedAt.Sub(task.StartedAt)
		task.Turn = turn
		if failed {
			task.Status = BotTaskFailed
			task.Error = strings.TrimSpace(reason)
		} else if strings.TrimSpace(task.Result) == "" {
			// 空回答不能算成功：编排里「等着消息但没等到」的任务会以空正文收尾，
			// 静默判 done 会让 leader 以为有结论。显式标成失败并说明原因。
			task.Status = BotTaskFailed
			task.Error = "empty-result: 模型没有输出正文"
		} else {
			task.Status = BotTaskDone
		}
		o := a.OrchestrationOf(task.LeaderID)
		if task.CopyPath == "" && task.Isolation == IsolationShared && o != nil {
			a.checkSharedTaskChanges(o, task)
		}
		// 任务进程用完即停(copy 与 shared 都是);常驻进程不受影响。
		a.stopTaskProcess(task)
		if task.CopyPath != "" {
			if !failed && o != nil {
				if task.ReadOnly {
					// 只读任务不回写基线，也不做写集审计：副本里的系统缓存/临时文件
					// 不是工作区改动，逐条列成「写集外」只会污染审计。
					task.MergeStatus = BotTaskMergeNoChange
					_ = os.RemoveAll(task.CopyPath)
				} else {
					a.applyBotTaskCopy(o, task)
				}
			}
		}
		if o != nil {
			body := fmt.Sprintf("状态：%s\n耗时：%s\n\n%s", task.Status, task.Elapsed.Round(time.Second), task.Result)
			if task.Error != "" {
				body += "\n\n错误：" + task.Error
			}
			if task.MergeStatus != "" {
				body += "\n\n应用状态：" + task.MergeStatus
			}
			if task.CopyFiles > 0 || task.ApplyElapsed > 0 {
				body += fmt.Sprintf("\n副本统计：复制 %d 文件 / %s，用时 %s；应用用时 %s，实际哈希 %d 文件",
					task.CopyFiles, formatCopyBytes(task.CopyBytes),
					task.CopyElapsed.Round(time.Millisecond),
					task.ApplyElapsed.Round(time.Millisecond), task.HashedFiles)
			}
			if len(task.ChangedFiles) > 0 {
				header := "\n变化"
				if task.DiffStat != "" {
					header += "（" + task.DiffStat + "，明细见 diff.patch）"
				}
				lines := task.ChangedFiles
				if len(task.DiffFileStats) > 0 {
					lines = task.DiffFileStats
				}
				body += header + "：\n- " + strings.Join(lines, "\n- ")
			}
			if task.IgnoredFiles > 0 {
				body += fmt.Sprintf("\n忽略 %d 个生成文件/目录（落在副本排除路径上，未应用）", task.IgnoredFiles)
			}
			if len(task.OutOfScope) > 0 {
				body += "\n写集外/只读越界：\n- " + strings.Join(task.OutOfScope, "\n- ")
			}
			if len(task.Conflicts) > 0 {
				body += "\n冲突：\n- " + strings.Join(task.Conflicts, "\n- ")
			}
			a.writeBotTaskFile(o, task, "result.md", body)
		}
		a.closeBotTaskWait(task)
		a.releaseTaskSubscriptions(task)
		a.recordBotTaskInbox(task)
		a.persist()
		a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
		// origin 显式结果回送优先于 idle 消费轮：leader 空闲时
		// 结果轮 preamble 轮次边界消费条目 note，忙时注入/排队；
		// 无 origin 或未送达时再由消费轮真汇报，不双开两轮。
		a.notifyBotTask(task)
		a.WakeMailboxConsumers()
		a.dispatchAfterTaskReleased(botID)
		return
	}
}

func clipTaskResult(text string) string {
	if utf8.RuneCountInString(text) <= MaxBotTaskResultRunes {
		return text
	}
	return string([]rune(text)[:MaxBotTaskResultRunes]) + "\n(结果已截断)"
}

// writeBotTaskFile 把任务 brief/result 写到 leader 编排目录，便于事后追溯。
func (a *App) writeBotTaskFile(o *Orchestration, task *BotTask, name, body string) {
	if o == nil || task == nil {
		return
	}
	dir := a.BotTaskDir(task.LeaderID, task.ID)
	path := filepath.Join(dir, name)
	_ = writeFileAtomic(path, []byte(body))
}

func (a *App) closeBotTaskWait(task *BotTask) {
	if task == nil || task.wait == nil {
		return
	}
	close(task.wait)
	task.wait = nil
}

// releaseTaskSubscriptions 回收任务会话的总线订阅：任务结束后该会话不会再发模型
// 请求，订阅与队列留着只会占配额、并把旧任务的「已丢弃」混进 bus_list。
func (a *App) releaseTaskSubscriptions(task *BotTask) {
	if a.Bus == nil || task == nil || task.SessionID <= 0 {
		return
	}
	a.Bus.RemoveForSession(task.BotID, task.SessionID)
}

// dispatchNextBotTask 派某个成员名下排队着的任务:copy 各有副本与进程可并行
// (含被多个 leader 同时引用);shared 受同成员串行/自身会话互斥/写集约束。
func (a *App) dispatchNextBotTask(botID int) {
	if a.botRestartPending(botID) {
		return
	}
	for _, task := range a.Tasks {
		if task == nil || task.BotID != botID || task.Status != BotTaskQueued {
			continue
		}
		if task.Isolation == IsolationShared && !a.sharedBotTaskCanStart(task) {
			continue
		}
		a.startBotTask(task)
	}
}

// dispatchSharedBotTasks 在 shared 任务结束/取消后,尝试启动同一基准工作区上
// 其它成员排队着的 shared 任务(写集腾出来了)。
func (a *App) dispatchSharedBotTasks(workspace string) {
	for _, task := range a.Tasks {
		if task == nil || task.Status != BotTaskQueued || task.Isolation != IsolationShared {
			continue
		}
		if !samePath(task.Workspace, workspace) {
			continue
		}
		if a.sharedBotTaskCanStart(task) {
			a.startBotTask(task)
		}
	}
}

// BotTaskWaitChan 返回任务完成通知；任务已结束则返回已关闭的通道。
func (a *App) BotTaskWaitChan(id int) <-chan struct{} {
	task := a.BotTaskByID(id)
	if task == nil || task.wait == nil {
		return closedTaskWait
	}
	return task.wait
}

// BotTaskList 返回某个 leader 名下的任务；status/botID 为 0 表示不过滤。
func (a *App) BotTaskList(leaderID int, status string, botID int) []*BotTask {
	out := make([]*BotTask, 0)
	for _, task := range a.Tasks {
		if task == nil || task.LeaderID != leaderID {
			continue
		}
		if status != "" && task.Status != status {
			continue
		}
		if botID != 0 && task.BotID != botID {
			continue
		}
		out = append(out, task)
	}
	return out
}

// BotTaskResult 返回任务结果；offset 用于分页（按 rune）。只有派单的 leader 能读。
func (a *App) BotTaskResult(actorID, taskID, offset, maxChars int) (string, int, string, error) {
	task := a.BotTaskByID(taskID)
	if task == nil || task.LeaderID != actorID {
		return "", 0, "", fmt.Errorf("任务不存在")
	}
	runes := []rune(task.Result)
	if offset < 0 {
		offset = 0
	}
	if offset > len(runes) {
		offset = len(runes)
	}
	if maxChars <= 0 || maxChars > 16000 {
		maxChars = 6000
	}
	end := offset + maxChars
	if end > len(runes) {
		end = len(runes)
	}
	next := 0
	if end < len(runes) {
		next = end
	}
	return string(runes[offset:end]), next, task.Status, nil
}

// CancelBotTask 取消一个任务；派单的 leader 或执行者可以取消,身份由调用方推导。
func (a *App) CancelBotTask(actorID, taskID int) (*BotTask, error) {
	return a.cancelBotTask(actorID, taskID, "已取消", true)
}

// cancelBotTask 是取消的内部版：reason 写进任务的错误栏，随通知一起发给 leader。
// dispatch 为 false 时结尾不派下一个任务，留给批量取消的调用方最后统一派。
func (a *App) cancelBotTask(actorID, taskID int, reason string, dispatch bool) (*BotTask, error) {
	task := a.BotTaskByID(taskID)
	if task == nil {
		return nil, fmt.Errorf("任务不存在")
	}
	if actorID != task.LeaderID && actorID != task.BotID {
		return nil, fmt.Errorf("只有 leader 或执行者能取消任务")
	}
	switch task.Status {
	case BotTaskQueued:
		task.Status = BotTaskCanceled
		task.EndedAt = a.now()
		task.Error = reason
		a.closeBotTaskWait(task)
	case BotTaskRunning:
		if a.Engine != nil && task.Turn != 0 {
			_ = a.Engine.Cancel(task.BotID, task.Turn)
		}
		// 任务进程有自己的实例。只取消轮次的话，这一轮收尾时任务状态已经不是运行中，
		// finishBotTask 会直接返回，任务进程和副本就一直留着了。
		a.stopTaskProcess(task)
		task.Status = BotTaskCanceled
		task.EndedAt = a.now()
		task.Error = reason
		a.closeBotTaskWait(task)
	default:
		return task, fmt.Errorf("任务已经结束")
	}
	a.releaseTaskSubscriptions(task)
	a.recordBotTaskInbox(task)
	a.persist()
	a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
	a.notifyBotTask(task)
	a.WakeMailboxConsumers()
	if dispatch {
		a.dispatchAfterTaskReleased(task.BotID)
	}
	return task, nil
}

// dispatchAfterTaskReleased 在任务结束、腾出位置之后派下一个:
// 先派该成员自己的排队任务,再看同一基准工作区上别的成员的 shared 任务,
// 最后排空成员自身会话的队列(shared 互斥期间攒下的输入)。
func (a *App) dispatchAfterTaskReleased(botID int) {
	a.dispatchNextBotTask(botID)
	seen := map[string]bool{}
	for _, task := range a.Tasks {
		if task != nil && task.Isolation == IsolationShared && task.Workspace != "" && !seen[task.Workspace] {
			seen[task.Workspace] = true
			a.dispatchSharedBotTasks(task.Workspace)
		}
	}
	if !a.sharedTaskRunningFor(botID) && a.Engine != nil {
		for _, s := range a.Sessions {
			if s != nil && s.BotID == botID && s.TaskID == 0 && a.hasQueued(s) {
				a.drainQueue(s, a.Engine)
			}
		}
	}
}

// sweepBotTaskTimeouts 由宿主定时循环调用：超过任务上限的轮次显式收尾。
// 它不应用 copy 副本，保留现场供 leader 查看。
func (a *App) sweepBotTaskTimeouts(now time.Time) {
	bots := map[int]bool{}
	for _, task := range a.Tasks {
		if task == nil || task.Status != BotTaskRunning || task.TimeoutAt.IsZero() || now.Before(task.TimeoutAt) {
			continue
		}
		if a.Engine != nil && task.Turn != 0 {
			_ = a.Engine.Cancel(task.BotID, task.Turn)
		}
		a.stopTaskProcess(task)
		task.Status = BotTaskTimeout
		task.Error = "任务超过 30 分钟上限"
		task.EndedAt = now
		task.Elapsed = task.EndedAt.Sub(task.StartedAt)
		a.publishBotTask(task.LeaderID, task.ID, task.BotID, task.Status, task.Title)
		if o := a.OrchestrationOf(task.LeaderID); o != nil {
			a.writeBotTaskFile(o, task, "result.md", fmt.Sprintf("状态：timeout\n错误：%s\n", task.Error))
		}
		a.closeBotTaskWait(task)
		a.releaseTaskSubscriptions(task)
		a.recordBotTaskInbox(task)
		a.notifyBotTask(task)
		bots[task.BotID] = true
	}
	if len(bots) == 0 {
		return
	}
	a.persist()
	a.WakeMailboxConsumers()
	for botID := range bots {
		a.dispatchAfterTaskReleased(botID)
	}
}

// CancelBotTaskByUser 是 UI 入口：用户可以直接取消任务，不要求是 leader/执行者。
func (a *App) CancelBotTaskByUser(taskID int) (*BotTask, error) {
	task := a.BotTaskByID(taskID)
	if task == nil {
		return nil, fmt.Errorf("任务不存在")
	}
	return a.CancelBotTask(task.BotID, taskID)
}

// SetBotTaskOrigin 记录 leader 会话，供 wait:false 的任务完成后唤醒 leader。
func (a *App) SetBotTaskOrigin(taskID, botID, sessionID int) {
	task := a.BotTaskByID(taskID)
	if task == nil {
		return
	}
	task.OriginBotID, task.OriginSessionID = botID, sessionID
	a.persist()
	// 任务可能在设置 origin 前已经结束（极快任务）；补一次通知。
	if task.Status != BotTaskRunning && task.Status != BotTaskQueued {
		a.notifyBotTask(task)
	}
}

// notifyBotTask 把任务结果作为一条新消息送回 leader 会话，启动下一轮 leader。
// 它只在 wait:false 的指派上设置 origin，避免和同步返回重复。
func (a *App) notifyBotTask(task *BotTask) {
	if task == nil || task.Notified || task.OriginSessionID == 0 || task.OriginBotID == 0 {
		return
	}
	s := a.SessionByID(task.OriginSessionID)
	if s == nil || s.Archived {
		return
	}
	task.Notified = true
	result := clipTaskResult(strings.TrimSpace(task.Result))
	if len([]rune(result)) > 6000 {
		result = string([]rune(result)[:6000]) + "\n…（结果已截断，可在任务板查看）"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【编排任务 #%d %s】状态：%s\n", task.ID, task.Title, task.Status)
	if task.Error != "" {
		sb.WriteString("原因：" + task.Error + "\n")
	}
	if task.MergeStatus != "" {
		sb.WriteString("应用状态：" + task.MergeStatus + "\n")
	}
	if len(task.Conflicts) > 0 {
		sb.WriteString("冲突：" + strings.Join(task.Conflicts, ", ") + "\n")
	}
	if len(task.OutOfScope) > 0 {
		sb.WriteString("写集外：" + strings.Join(task.OutOfScope, ", ") + "\n")
	}
	if result != "" {
		sb.WriteString("\n" + result)
	}
	sb.WriteString("\n\n请据此继续：汇总结果、决定是否重试/继续派发，或回答用户。")
	// 入信箱系统信封（批 5，旧 deliverContext 直投整删）:
	// leader 回合还活着消费者注入(它正等着结果),忙排队、
	// 闲开新一轮,与 bot_send、唤醒通知共用同一消费者。
	a.deliverSessionMessage(s, sessionMessage{
		kind: MailboxSystemNotice, legacy: "context",
		text: sb.String(), source: fmt.Sprintf("任务 #%d 结果", task.ID),
	})
}

// BotTaskCounts 返回某个 leader 的任务状态计数，供 bot_task_info 与 UI 用。
func (a *App) BotTaskCounts(leaderID int) map[string]int {
	out := map[string]int{}
	for _, task := range a.Tasks {
		if task != nil && task.LeaderID == leaderID {
			out[task.Status]++
		}
	}
	return out
}
