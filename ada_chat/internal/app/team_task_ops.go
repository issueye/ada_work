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
	MaxTeamTaskTitle   = 80
	MaxTeamTaskBrief   = 8000
	MaxTeamResultRunes = 32000
	// MaxTeamRunningTasks 是全工作台同时运行的项目组任务上限。
	MaxTeamRunningTasks = 8
	// MaxTeamQueuedPerBot 是单个成员的任务排队上限。
	MaxTeamQueuedPerBot = 4
)

var closedTaskWait = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// TeamTaskAssign 由 leader 按成员数字 id 指派一个任务给成员。它是 UI 线程方法。
// itemIDs 可选：传入时把任务挂到已登记的需求/问题上，并把待处理项改为处理中。
// 默认每个任务新开托管任务会话；要接续成员的已有会话用 TeamTaskAssignWithSession。
//
// targetBotID 必须是 team_info 返回的数字 botId；这里不再按名字解析，避免同名、
// 改名或模型抄错称呼时把任务派给错误的人。
//
// wait 只影响 RPC 侧是否阻塞等待，不进入 App。任务默认在共享工作区执行；
// copy 工作区接入后再按 team.Isolation 分派。
func (a *App) TeamTaskAssign(teamID, leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, itemIDs ...int) (*TeamTask, error) {
	itemID := 0
	if len(itemIDs) > 0 {
		itemID = itemIDs[0]
	}
	return a.teamTaskAssign(teamID, leaderID, targetBotID, title, brief, key, readOnly, writeSet, itemID, 0, 0)
}

// TeamTaskAssignWithSession 与 TeamTaskAssign 相同，但允许模型指定
// reuseSessionID：复用目标成员的一条已有会话，保留它的上下文。0 表示按默认
// 新开任务会话。复用会话若不属目标成员、已归档、正在生成、属于别的项目组
// 或已被未结束任务占用，会明确报错，不会悄悄换成另一条会话。
func (a *App) TeamTaskAssignWithSession(teamID, leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, itemID, reuseSessionID int) (*TeamTask, error) {
	if reuseSessionID < 0 {
		return nil, fmt.Errorf("复用会话 id 非法")
	}
	return a.teamTaskAssign(teamID, leaderID, targetBotID, title, brief, key, readOnly, writeSet, itemID, reuseSessionID, 0)
}

// TeamTaskAssignWithOptions 是指派任务的完整入口：reuseSessionId 接续一条
// 空闲旧会话，branchFromSessionId 则复制一条旧会话的上下文为新的分支会话再
// 开会话。两者互斥；都不传（0）则照旧新开任务会话。
func (a *App) TeamTaskAssignWithOptions(teamID, leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, itemID, reuseSessionID, branchFromSessionID int) (*TeamTask, error) {
	if reuseSessionID < 0 || branchFromSessionID < 0 {
		return nil, fmt.Errorf("会话 id 非法")
	}
	if reuseSessionID > 0 && branchFromSessionID > 0 {
		return nil, fmt.Errorf("reuseSessionId 和 branchFromSessionId 只能选一个：接续原会话，或从原会话分支新开会话")
	}
	return a.teamTaskAssign(teamID, leaderID, targetBotID, title, brief, key, readOnly, writeSet, itemID, reuseSessionID, branchFromSessionID)
}

func (a *App) teamTaskAssign(teamID, leaderID, targetBotID int, title, brief, key string, readOnly bool, writeSet []string, itemID, reuseSessionID, branchFromSessionID int) (*TeamTask, error) {
	t := a.TeamByID(teamID)
	if t == nil {
		return nil, fmt.Errorf("项目组不存在")
	}
	if t.LeaderID != leaderID {
		return nil, fmt.Errorf("只有 leader 能指派任务")
	}
	if t.Isolation == TeamIsolationWorktree {
		return nil, fmt.Errorf("项目组「%s」的隔离模式是 worktree，尚未实现；请在项目组设置里改成 copy 或 shared", t.Name)
	}
	if targetBotID <= 0 {
		return nil, fmt.Errorf("team_assign 的目标必须是 team_info 中的成员数字 botId，不能使用名字")
	}
	target := a.BotByID(targetBotID)
	if target == nil {
		return nil, fmt.Errorf("成员 botId #%d 不存在", targetBotID)
	}
	if !t.HasMember(target.ID) {
		return nil, fmt.Errorf("目标机器人不在项目组里")
	}
	if target.ID == leaderID {
		return nil, fmt.Errorf("不能把任务指派给自己")
	}
	title = strings.TrimSpace(title)
	brief = strings.TrimSpace(brief)
	if title == "" {
		return nil, fmt.Errorf("任务标题不能为空")
	}
	if utf8.RuneCountInString(title) > MaxTeamTaskTitle {
		return nil, fmt.Errorf("任务标题不能超过 %d 字符", MaxTeamTaskTitle)
	}
	if brief == "" {
		return nil, fmt.Errorf("任务说明不能为空")
	}
	if utf8.RuneCountInString(brief) > MaxTeamTaskBrief {
		return nil, fmt.Errorf("任务说明不能超过 %d 字符", MaxTeamTaskBrief)
	}
	key = strings.TrimSpace(key)
	if key != "" {
		for _, old := range a.Tasks {
			if old != nil && old.TeamID == teamID && old.Key == key {
				return old, nil
			}
		}
	}
	if reuseSessionID > 0 {
		if _, err := a.reusableTeamSession(teamID, target.ID, reuseSessionID, 0); err != nil {
			return nil, err
		}
	}
	var branchSource *Session
	if branchFromSessionID > 0 {
		src, err := a.branchableTeamSession(teamID, target.ID, branchFromSessionID)
		if err != nil {
			return nil, err
		}
		branchSource = src
	}
	var item *TeamItem
	if itemID > 0 {
		item = a.teamItemRef(teamID, itemID)
		if item == nil {
			return nil, fmt.Errorf("登记项 #%d 不存在；先用 team_item_add 登记需求或问题，再按其 id 指派", itemID)
		}
		if item.Status == TeamItemDone || item.Status == TeamItemClosed {
			return nil, fmt.Errorf("登记项 #%d 已 %s，不能继续指派；先用 team_item_update 重新打开或登记新项", item.ID, item.Status)
		}
	}
	running, queued := 0, 0
	for _, task := range a.Tasks {
		if task == nil || task.TeamID != teamID {
			continue
		}
		if task.Status == TeamTaskRunning {
			running++
		}
		if task.Status == TeamTaskQueued && task.BotID == target.ID {
			queued++
		}
	}
	if running >= MaxTeamRunningTasks {
		return nil, fmt.Errorf("项目组同时运行的任务已达上限 %d", MaxTeamRunningTasks)
	}
	if queued >= MaxTeamQueuedPerBot {
		return nil, fmt.Errorf("成员「%s」的排队任务已达上限 %d", target.Name, MaxTeamQueuedPerBot)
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
	task := &TeamTask{
		ID: a.id(), TeamID: teamID, BotID: target.ID, Title: title, Brief: brief,
		Key: key, Status: TeamTaskQueued, Isolation: TeamIsolationShared,
		WriteSet: cleanSet, Managed: len(cleanSet) > 0, ReadOnly: readOnly,
		CreatedAt: now, ItemID: 0, ReuseSessionID: reuseSessionID, wait: make(chan struct{}),
	}
	if item != nil {
		task.ItemID = item.ID
	}
	if t.Isolation == TeamIsolationCopy {
		if err := a.createTeamTaskCopy(t, task); err != nil {
			return nil, err
		}
	} else {
		task.Isolation = TeamIsolationShared
	}
	if branchSource != nil {
		// 复制来源上下文为一个独立新会话，再把任务接到这条分支上。
		branch := a.newBranchSession(branchSource, teamID)
		a.Sessions = append([]*Session{branch}, a.Sessions...)
		task.ReuseSessionID = branch.ID
		task.BranchFromSessionID = branchSource.ID
	}
	a.Tasks = append(a.Tasks, task)
	a.linkTeamItemTask(item, task.ID)
	a.persist()
	a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
	// 同一机器人可以同时接多个任务，前提是它们用不同的会话。copy 任务各有
	// 自己的副本和进程；shared 任务继续按写集判断能否并行。不要再按 bot 串行。
	if task.Isolation != TeamIsolationCopy && !a.teamSharedCanStart(task) {
		return task, nil
	}
	a.startTeamTask(task)
	return task, nil
}

// botForSend 返回发送这一轮应使用的机器人视图：copy 任务用任务副本 cwd 的克隆，
// 普通会话用自己的 Workspace。克隆不写回 a.Bots，避免污染成员常驻实例。
func (a *App) botForSend(s *Session) *Bot {
	b := a.BotByID(s.BotID)
	if b == nil || s.TaskID == 0 {
		return b
	}
	task := a.TeamTaskByID(s.TaskID)
	if task == nil || task.CopyPath == "" {
		return b
	}
	clone := *b
	clone.TaskID = task.ID
	clone.TaskWorkspace = task.CopyPath
	clone.State = BotRunning
	return &clone
}

// teamTaskUsingSession 返回正在排队或运行、且已经占用这条会话的任务（exceptTaskID
// 用于 startTeamTask 校验自己）。派发时选中复用会话会写入 ReuseSessionID，
// 但直到真正启动前 SessionID 仍为 0，所以两个字段都要看。
func (a *App) teamTaskUsingSession(sessionID, exceptTaskID int) *TeamTask {
	if sessionID <= 0 {
		return nil
	}
	for _, task := range a.Tasks {
		if task == nil || task.ID == exceptTaskID {
			continue
		}
		if task.Status != TeamTaskQueued && task.Status != TeamTaskRunning {
			continue
		}
		if task.SessionID == sessionID || task.ReuseSessionID == sessionID {
			return task
		}
	}
	return nil
}

// reusableTeamSession 校验一条已有会话是否可以作为目标任务的工作会话。
// 它必须属于目标成员、未归档、不在生成中、未绑定其他项目组，也不能被未结束任务占用。
func (a *App) reusableTeamSession(teamID, targetBotID, sessionID, exceptTaskID int) (*Session, error) {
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
	if s.TeamID != 0 && s.TeamID != teamID {
		return nil, fmt.Errorf("会话 #%d 属于其他项目组，不能用于任务", sessionID)
	}
	if busy := a.teamTaskUsingSession(sessionID, exceptTaskID); busy != nil {
		return nil, fmt.Errorf("会话 #%d 已被任务 #%d 占用；等它结束后再复用，或省略 reuseSessionId 新开会话", sessionID, busy.ID)
	}
	if s.Running() {
		return nil, fmt.Errorf("会话 #%d 正在生成，等它结束后再复用，或省略 reuseSessionId 新开会话", sessionID)
	}
	return s, nil
}

// stopTaskProcess 停掉 copy 任务的任务级进程。不是 copy 任务、引擎不支持任务进程、
// 或者进程已经不在时什么都不做。
func (a *App) stopTaskProcess(task *TeamTask) {
	if task == nil || task.CopyPath == "" {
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
	clone.TaskWorkspace = task.CopyPath
	_ = engine.StopTask(&clone, task.ID)
}

// ActiveTaskCount 返回某些机器人名下还没结束(排队或运行中)的项目组任务数。
// 界面在移出成员、删除机器人之前用它决定要不要先确认。
func (a *App) ActiveTaskCount(botIDs ...int) int {
	n := 0
	for _, task := range a.Tasks {
		if task == nil {
			continue
		}
		if task.Status != TeamTaskQueued && task.Status != TeamTaskRunning {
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

// cancelTasksOfBot 取消某个机器人名下所有未结束的项目组任务,reason 写进任务的错误栏,
// 随通知一起发给 leader。删除机器人、把成员移出项目组时调用:它都要离开这个组了,
// 任务进程不该继续跑,结果更不该再应用回项目目录。
//
// 以执行者自己的身份收尾,和它在任务板里取消自己的任务走同一条路:发布事件、
// 通知 leader、停任务进程。中间不派下一个任务,全部收完再派一次:边取消边派的话,
// 这个机器人还没轮到的排队任务会被先起起来,再被下一轮循环取消——copy 任务起一次
// 就要复制一遍项目。
func (a *App) cancelTasksOfBot(botID int, reason string) {
	teams := map[int]bool{}
	for _, task := range a.Tasks {
		if task == nil || task.BotID != botID {
			continue
		}
		if task.Status != TeamTaskQueued && task.Status != TeamTaskRunning {
			continue
		}
		teams[task.TeamID] = true
		_, _ = a.cancelTeamTask(task.TeamID, botID, task.ID, reason, false)
	}
	for teamID := range teams {
		if t := a.TeamByID(teamID); t != nil {
			a.dispatchAfterTaskReleased(t, botID)
		}
	}
}

// teamSharedCanStart 是 shared 模式的严格调度：只读任务可并行；写任务要求
// 双方都声明了写集且互不相交；未声明写集的任务在没有任何写任务运行时才启动。
// 同机器人也一样：不同会话的只读任务可并行，写任务按整个共享工作区的写集判定。
func (a *App) teamSharedCanStart(task *TeamTask) bool {
	if task == nil || a.botRestartPending(task.BotID) {
		return false
	}
	for _, other := range a.Tasks {
		if other == nil || other.TeamID != task.TeamID || other.Status != TeamTaskRunning || other.ID == task.ID {
			continue
		}
		if other.CopyPath != "" || other.Isolation == TeamIsolationCopy {
			continue // copy 任务在副本里，不和共享工作区抢文件
		}
		if task.ReadOnly || other.ReadOnly {
			continue
		}
		if len(task.WriteSet) == 0 || len(other.WriteSet) == 0 {
			return false
		}
		if teamWriteSetsOverlap(task.WriteSet, other.WriteSet) {
			return false
		}
	}
	return true
}

func teamWriteSetsOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasPrefix(x, strings.TrimSuffix(y, "/")+"/") ||
				strings.HasPrefix(y, strings.TrimSuffix(x, "/")+"/") {
				return true
			}
			if matchTeamWriteSet(x, []string{y}) || matchTeamWriteSet(y, []string{x}) {
				return true
			}
		}
	}
	return false
}

func (a *App) startTeamTask(task *TeamTask) {
	if task == nil || task.Status != TeamTaskQueued {
		return
	}
	if a.botRestartPending(task.BotID) {
		// 执行机器人的进程级配置变了,正等它当前这一轮结束换进程:
		// 新任务不在旧进程里起,换完之后由 dispatchBotTasks 派。
		return
	}
	t := a.TeamByID(task.TeamID)
	b := a.BotByID(task.BotID)
	if t == nil || b == nil {
		task.Status = TeamTaskFailed
		task.Error = "项目组或成员不存在"
		task.EndedAt = a.now()
		a.closeTeamTaskWait(task)
		a.persist()
		a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
		a.dispatchNextTeamTask(task.BotID)
		return
	}
	leader := a.BotByID(t.LeaderID)
	reuse := task.ReuseSessionID > 0
	var s *Session
	if reuse {
		reused, err := a.reusableTeamSession(t.ID, b.ID, task.ReuseSessionID, task.ID)
		if err != nil {
			task.Status = TeamTaskFailed
			task.Error = "复用会话失败: " + err.Error()
			task.EndedAt = a.now()
			a.closeTeamTaskWait(task)
			a.persist()
			a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
			a.dispatchNextTeamTask(task.BotID)
			return
		}
		s = reused
		if s.TeamID == 0 {
			s.TeamID = t.ID
		}
		task.SessionID = s.ID
	} else {
		s = &Session{
			ID: a.id(), Title: "任务 · " + task.Title, Preview: "项目组任务",
			Updated: a.now(), BotID: b.ID, TeamID: t.ID, TaskID: task.ID,
		}
		a.Sessions = append([]*Session{s}, a.Sessions...)
		task.SessionID = s.ID
	}
	task.Status = TeamTaskRunning
	task.StartedAt = a.now()
	task.TimeoutAt = task.StartedAt.Add(30 * time.Minute)
	if task.CopyPath == "" {
		task.Isolation = TeamIsolationShared
		if err := a.snapshotSharedTaskBase(t, task); err != nil {
			task.Status = TeamTaskFailed
			task.Error = "共享任务基线失败: " + err.Error()
			task.EndedAt = a.now()
			a.closeTeamTaskWait(task)
			a.persist()
			a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
			a.dispatchNextTeamTask(task.BotID)
			return
		}
	} else {
		task.Isolation = TeamIsolationCopy
		if engine, ok := a.Engine.(BotTaskEngine); ok {
			clone := *b
			clone.TaskID = task.ID
			clone.TaskWorkspace = task.CopyPath
			clone.State = BotStarting
			if err := engine.StartTask(&clone, task.ID); err != nil {
				task.Status = TeamTaskFailed
				task.Error = "任务进程启动失败: " + err.Error()
				task.EndedAt = a.now()
				a.closeTeamTaskWait(task)
				a.persist()
				a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
				a.dispatchNextTeamTask(task.BotID)
				return
			}
		}
	}
	a.writeTeamTaskFile(t, task, "brief.md", teamTaskPrompt(task, leader))
	// 到这里任务副本/进程等启动准备都已成功，再把复用会话标成托管任务会话；
	// 前面失败不能把用户原来的普通会话永久锁成只读。
	s.TaskID = task.ID
	a.persist()
	a.sendText(s, teamTaskPrompt(task, leader), nil)
	// 新任务会话固定写自己的标题；复用旧会话则保留原标题，避免用户找不到那条会话。
	if !reuse {
		s.Title = "任务 · " + task.Title
	}
	s.Preview = "来自 " + leader.Name + " 的任务"
	task.Turn = lastTurnID(s)
	a.persist()
	a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
}

func teamTaskPrompt(task *TeamTask, leader *Bot) string {
	leaderName := "leader"
	if leader != nil {
		leaderName = leader.Name
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【项目组任务】#%d · %s\n", task.ID, task.Title)
	fmt.Fprintf(&sb, "leader「%s」指派给你。\n\n%s\n\n", leaderName, task.Brief)
	sb.WriteString("要求：\n")
	sb.WriteString("- 完成后直接回答，回答会作为任务结果交给 leader；\n")
	if task.ReadOnly {
		sb.WriteString("- 这是只读任务：不要修改文件。\n")
	} else if task.Isolation == TeamIsolationCopy {
		sb.WriteString("- 这是你的任务副本：改动不会直接影响其他成员；完成后宿主会按基线应用并报告冲突。\n")
	} else {
		sb.WriteString("- 列出你改动/新增/删除的文件路径；共享工作区里的改动所有成员都能看到。\n")
	}
	if len(task.WriteSet) > 0 {
		sb.WriteString("- 尽量只改这些路径：" + strings.Join(task.WriteSet, ", ") + "\n")
	}
	sb.WriteString("- 执行中若收到「leader 提示/警告」，立即按它纠正；不要当成新任务，也不要擅自扩大范围。\n")
	sb.WriteString("- 需要用户决策时直接说明阻塞点，不要假装完成。\n")
	return sb.String()
}

// finishTeamTask 由 BotTurnDone/BotTurnFailed 调用；它把成员这一轮映射回任务。
func (a *App) finishTeamTask(botID, sessionID, turn int, text string, failed bool, reason string) {
	for _, task := range a.Tasks {
		if task == nil || task.SessionID != sessionID || task.BotID != botID {
			continue
		}
		if task.Status != TeamTaskRunning {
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
			task.Status = TeamTaskFailed
			task.Error = strings.TrimSpace(reason)
		} else if strings.TrimSpace(task.Result) == "" {
			// 空回答不能算成功：编排里「等着消息但没等到」的任务会以空正文收尾，
			// 静默判 done 会让 leader 以为有结论。显式标成失败并说明原因。
			task.Status = TeamTaskFailed
			task.Error = "empty-result: 模型没有输出正文"
		} else {
			task.Status = TeamTaskDone
		}
		team := a.TeamByID(task.TeamID)
		if task.CopyPath == "" && task.Isolation == TeamIsolationShared && team != nil {
			a.checkSharedTaskChanges(team, task)
		}
		if task.CopyPath != "" {
			a.stopTaskProcess(task)
			if !failed && team != nil {
				if task.ReadOnly {
					// 只读任务不回写基线，也不做写集审计：副本里的系统缓存/临时文件
					// 不是工作区改动，逐条列成「写集外」只会污染审计。
					task.MergeStatus = TeamMergeNoChange
					_ = os.RemoveAll(task.CopyPath)
				} else {
					a.applyTeamTaskCopy(team, task)
				}
			}
		}
		if team != nil {
			body := fmt.Sprintf("状态：%s\n耗时：%s\n\n%s", task.Status, task.Elapsed.Round(time.Second), task.Result)
			if task.Error != "" {
				body += "\n\n错误：" + task.Error
			}
			if task.MergeStatus != "" {
				body += "\n\n应用状态：" + task.MergeStatus
			}
			if task.CopyFiles > 0 || task.ApplyElapsed > 0 {
				body += fmt.Sprintf("\n副本统计：复制 %d 文件 / %s，用时 %s；应用用时 %s，实际哈希 %d 文件",
					task.CopyFiles, formatTeamBytes(task.CopyBytes),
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
			a.writeTeamTaskFile(team, task, "result.md", body)
		}
		a.closeTeamTaskWait(task)
		a.releaseTaskSubscriptions(task)
		a.persist()
		a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
		a.notifyTeamTask(task)
		if team != nil && team.Isolation == TeamIsolationShared {
			a.dispatchTeamTasks(team.ID)
		} else {
			a.dispatchNextTeamTask(botID)
		}
		return
	}
}

func clipTaskResult(text string) string {
	if utf8.RuneCountInString(text) <= MaxTeamResultRunes {
		return text
	}
	return string([]rune(text)[:MaxTeamResultRunes]) + "\n(结果已截断)"
}

// writeTeamTaskFile 把任务 brief/result 写到团队工作区，便于事后追溯。
func (a *App) writeTeamTaskFile(t *Team, task *TeamTask, name, body string) {
	if t == nil || task == nil {
		return
	}
	dir := a.TeamTaskDir(t.ID, task.ID)
	path := filepath.Join(dir, name)
	_ = writeFileAtomic(path, []byte(body))
}

func (a *App) closeTeamTaskWait(task *TeamTask) {
	if task == nil || task.wait == nil {
		return
	}
	close(task.wait)
	task.wait = nil
}

// releaseTaskSubscriptions 回收任务会话的总线订阅：任务结束后该会话不会再发模型
// 请求，订阅与队列留着只会占配额、并把旧任务的「已丢弃」混进 bus_list。
func (a *App) releaseTaskSubscriptions(task *TeamTask) {
	if a.Bus == nil || task == nil || task.SessionID <= 0 {
		return
	}
	a.Bus.RemoveForSession(task.BotID, task.SessionID)
}

func (a *App) dispatchNextTeamTask(botID int) {
	// 同一个机器人也可以同时跑多个任务：按会话/副本隔离，不再只放行第一个。
	// shared 组继续走 teamSharedCanStart 的写集约束；copy 各自有任务副本和进程。
	if a.botRestartPending(botID) {
		return
	}
	for _, task := range a.Tasks {
		if task == nil || task.BotID != botID || task.Status != TeamTaskQueued {
			continue
		}
		if t := a.TeamByID(task.TeamID); t != nil && t.Isolation == TeamIsolationShared {
			a.dispatchTeamTasks(t.ID)
			continue
		}
		a.startTeamTask(task)
	}
}

// dispatchTeamTasks 反复启动 shared 模式下当前可运行的任务（同机器人不同会话
// 的只读或写集不冲突的任务也可以并行）；copy 任务走 dispatchNextTeamTask。
func (a *App) dispatchTeamTasks(teamID int) {
	for {
		started := false
		for _, task := range a.Tasks {
			if task == nil || task.TeamID != teamID || task.Status != TeamTaskQueued {
				continue
			}
			if task.Isolation == TeamIsolationCopy {
				continue
			}
			if a.teamSharedCanStart(task) {
				a.startTeamTask(task)
				started = true
			}
		}
		if !started {
			return
		}
	}
}

// TeamTaskWaitChan 返回任务完成通知；任务已结束则返回已关闭的通道。
func (a *App) TeamTaskWaitChan(id int) <-chan struct{} {
	task := a.TeamTaskByID(id)
	if task == nil || task.wait == nil {
		return closedTaskWait
	}
	return task.wait
}

// TeamTaskList 返回项目组任务；status/botID 为 0 表示不过滤。
func (a *App) TeamTaskList(teamID int, status string, botID int) []*TeamTask {
	out := make([]*TeamTask, 0)
	for _, task := range a.Tasks {
		if task == nil || task.TeamID != teamID {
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

// TeamTaskResult 返回任务结果；offset 用于分页（按 rune）。
func (a *App) TeamTaskResult(teamID, taskID, offset, maxChars int) (string, int, string, error) {
	task := a.TeamTaskByID(taskID)
	if task == nil || task.TeamID != teamID {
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

// CancelTeamTask 取消一个任务；leader 或执行者可以取消。
func (a *App) CancelTeamTask(teamID, actorID, taskID int) (*TeamTask, error) {
	return a.cancelTeamTask(teamID, actorID, taskID, "已取消", true)
}

// cancelTeamTask 是取消的内部版：reason 写进任务的错误栏，随通知一起发给 leader。
// dispatch 为 false 时结尾不派下一个任务，留给批量取消的调用方最后统一派。
func (a *App) cancelTeamTask(teamID, actorID, taskID int, reason string, dispatch bool) (*TeamTask, error) {
	t := a.TeamByID(teamID)
	task := a.TeamTaskByID(taskID)
	if t == nil || task == nil || task.TeamID != teamID {
		return nil, fmt.Errorf("任务不存在")
	}
	if actorID != t.LeaderID && actorID != task.BotID {
		return nil, fmt.Errorf("只有 leader 或执行者能取消任务")
	}
	switch task.Status {
	case TeamTaskQueued:
		task.Status = TeamTaskCanceled
		task.EndedAt = a.now()
		task.Error = reason
		a.closeTeamTaskWait(task)
	case TeamTaskRunning:
		if a.Engine != nil && task.Turn != 0 {
			_ = a.Engine.Cancel(task.BotID, task.Turn)
		}
		// copy 任务有自己的进程。只取消轮次的话，这一轮收尾时任务状态已经不是运行中，
		// finishTeamTask 会直接返回，任务进程和副本就一直留着了。
		a.stopTaskProcess(task)
		task.Status = TeamTaskCanceled
		task.EndedAt = a.now()
		task.Error = reason
		a.closeTeamTaskWait(task)
	default:
		return task, fmt.Errorf("任务已经结束")
	}
	a.releaseTaskSubscriptions(task)
	a.persist()
	a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
	a.notifyTeamTask(task)
	if dispatch {
		a.dispatchAfterTaskReleased(t, task.BotID)
	}
	return task, nil
}

// dispatchAfterTaskReleased 在一个任务结束、腾出位置之后派下一个：
// shared 的组按组派（别的成员可能在等写集），copy 的按成员派。
func (a *App) dispatchAfterTaskReleased(t *Team, botID int) {
	if t.Isolation == TeamIsolationShared {
		a.dispatchTeamTasks(t.ID)
		return
	}
	a.dispatchNextTeamTask(botID)
}

// sweepTeamTaskTimeouts 由宿主定时循环调用：超过任务上限的轮次显式收尾。
// 它不应用 copy 副本，保留现场供 leader 查看。
func (a *App) sweepTeamTaskTimeouts(now time.Time) {
	teams := map[int]bool{}
	bots := map[int]bool{}
	for _, task := range a.Tasks {
		if task == nil || task.Status != TeamTaskRunning || task.TimeoutAt.IsZero() || now.Before(task.TimeoutAt) {
			continue
		}
		if a.Engine != nil && task.Turn != 0 {
			_ = a.Engine.Cancel(task.BotID, task.Turn)
		}
		a.stopTaskProcess(task)
		task.Status = TeamTaskTimeout
		task.Error = "任务超过 30 分钟上限"
		task.EndedAt = now
		task.Elapsed = task.EndedAt.Sub(task.StartedAt)
		a.publishTeamTask(task.TeamID, task.ID, task.BotID, task.Status, task.Title)
		if t := a.TeamByID(task.TeamID); t != nil {
			a.writeTeamTaskFile(t, task, "result.md", fmt.Sprintf("状态：timeout\n错误：%s\n", task.Error))
		}
		a.closeTeamTaskWait(task)
		a.releaseTaskSubscriptions(task)
		a.notifyTeamTask(task)
		teams[task.TeamID] = true
		bots[task.BotID] = true
	}
	if len(teams) == 0 {
		return
	}
	a.persist()
	for teamID := range teams {
		if t := a.TeamByID(teamID); t != nil && t.Isolation == TeamIsolationShared {
			a.dispatchTeamTasks(teamID)
		}
	}
	for botID := range bots {
		a.dispatchNextTeamTask(botID)
	}
}

// CancelTeamTaskByUser 是 UI 入口：用户可以直接取消团队任务，不要求是 leader/执行者。
func (a *App) CancelTeamTaskByUser(teamID, taskID int) (*TeamTask, error) {
	task := a.TeamTaskByID(taskID)
	if task == nil || task.TeamID != teamID {
		return nil, fmt.Errorf("任务不存在")
	}
	return a.CancelTeamTask(teamID, task.BotID, taskID)
}

// SetTeamTaskOrigin 记录 leader 会话，供 wait:false 的任务完成后唤醒 leader。
func (a *App) SetTeamTaskOrigin(taskID, botID, sessionID int) {
	task := a.TeamTaskByID(taskID)
	if task == nil {
		return
	}
	task.OriginBotID, task.OriginSessionID = botID, sessionID
	a.persist()
	// 任务可能在设置 origin 前已经结束（极快任务）；补一次通知。
	if task.Status != TeamTaskRunning && task.Status != TeamTaskQueued {
		a.notifyTeamTask(task)
	}
}

// notifyTeamTask 把任务结果作为一条新消息送回 leader 会话，启动下一轮 leader。
// 它只在 wait:false 的指派上设置 origin，避免和同步返回重复。
func (a *App) notifyTeamTask(task *TeamTask) {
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
	fmt.Fprintf(&sb, "【项目组任务 #%d %s】状态：%s\n", task.ID, task.Title, task.Status)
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
	// 走 deliverContext:leader 的回合若还活着就直接注入(它正等着结果),
	// 真正的忙/闲分支与 bot_send、唤醒通知共用同一套判定,不再各自写一份。
	a.deliverContext(s, sb.String(), fmt.Sprintf("任务 #%d 结果", task.ID))
}

// TeamTaskCounts 返回任务状态计数，供 team/info 与 UI 用。
func (a *App) TeamTaskCounts(teamID int) map[string]int {
	out := map[string]int{}
	for _, task := range a.Tasks {
		if task != nil && task.TeamID == teamID {
			out[task.Status]++
		}
	}
	return out
}
