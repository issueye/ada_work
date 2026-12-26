package app

import (
	"fmt"
	"strings"
)

// BotTaskStopSessionResult 是 leader 停掉一条成员会话后的快照。TaskID/TaskStatus 仅在
// 这条会话正在执行一个运行中的编排任务时出现：该任务会按取消收尾，不会留在
// running 状态让调度器继续等。
type BotTaskStopSessionResult struct {
	BotID      int    `json:"botId"`
	BotName    string `json:"botName,omitempty"`
	SessionID  int    `json:"sessionId"`
	Title      string `json:"title,omitempty"`
	TaskID     int    `json:"taskId,omitempty"`
	TaskStatus string `json:"taskStatus,omitempty"`
}

// BotTaskStopSession 让 leader 立即停止自己名单里一个成员当前正在生成的会话。
//
// targetSessionID 为 0 时选该成员最近更新的正在生成的会话(别的 leader 的
// 任务会话不算);有多条时可以明确传 id。停止只作用于这一条会话的当前回合：
// 消息和上下文保留、标注已停止，排队的消息清掉；如果它正在执行运行中的编排任务，
// 同时走取消任务的收尾（task canceled、停任务进程、回收订阅、通知 leader、派下一个）。
// 只有名单的 leader 有权调用(actorID 即调用方)，不能停自己的会话，
// 也不能停别的 leader 的任务会话。
func (a *App) BotTaskStopSession(actorID, botID, targetSessionID int, reason string) (BotTaskStopSessionResult, error) {
	o := a.OrchestrationOf(actorID)
	if o == nil {
		return BotTaskStopSessionResult{}, fmt.Errorf("当前机器人没有编排")
	}
	if botID <= 0 {
		return BotTaskStopSessionResult{}, fmt.Errorf("botId 必须是 bot_task_info 中的成员数字 botId")
	}
	if botID == actorID {
		return BotTaskStopSessionResult{}, fmt.Errorf("不能停止自己的会话")
	}
	if !o.HasMember(botID) {
		return BotTaskStopSessionResult{}, fmt.Errorf("目标机器人不在你的编排名单里")
	}
	b := a.BotByID(botID)
	if b == nil {
		return BotTaskStopSessionResult{}, fmt.Errorf("目标机器人不存在")
	}
	out := BotTaskStopSessionResult{BotID: botID, BotName: b.Name}

	var s *Session
	if targetSessionID > 0 {
		s = a.SessionByID(targetSessionID)
		if s == nil {
			return out, fmt.Errorf("会话 #%d 不存在", targetSessionID)
		}
		if s.BotID != botID {
			return out, fmt.Errorf("会话 #%d 不属于目标成员", targetSessionID)
		}
		if s.Archived {
			return out, fmt.Errorf("会话 #%d 已归档", targetSessionID)
		}
		if s.TaskID != 0 {
			if task := a.BotTaskByID(s.TaskID); task != nil && task.LeaderID != actorID &&
				(task.Status == BotTaskRunning || task.Status == BotTaskQueued) {
				return out, fmt.Errorf("会话 #%d 是别的 leader 的任务会话", targetSessionID)
			}
		}
	} else {
		s = a.latestRunningMemberSession(actorID, botID)
		if s == nil {
			return out, fmt.Errorf("机器人「%s」当前没有正在生成的会话", b.Name)
		}
	}
	out.SessionID, out.Title = s.ID, s.Title
	if !s.Running() {
		return out, fmt.Errorf("会话 #%d 当前没有正在生成的回合，无需停止", s.ID)
	}

	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "leader 停止了成员的会话"
	}
	if task := a.runningBotTaskOfSession(actorID, botID, s.ID); task != nil {
		// 先用任务取消的正常入口收尾（停进程、回收订阅、通知、状态落盘、派下一个），
		// 再补上消息层的已停止标记。cancelBotTask 已经通知过引擎取消这一轮，这里
		// 不再重复 cancel。
		canceled, err := a.cancelBotTask(actorID, task.ID, reason, false)
		if err != nil {
			return out, err
		}
		if !a.stopTurnWith(s, canceled.Turn == 0, false) {
			return out, fmt.Errorf("会话 #%d 的当前回合已经结束", s.ID)
		}
		out.TaskID, out.TaskStatus = canceled.ID, canceled.Status
		a.applyPendingRestart(botID)
		a.dispatchAfterTaskReleased(botID)
		return out, nil
	}
	if !a.stopTurn(s) {
		return out, fmt.Errorf("会话 #%d 的当前回合已经结束", s.ID)
	}
	a.applyPendingRestart(botID)
	return out, nil
}

// latestRunningMemberSession 找该成员最近更新的正在生成的会话;
// 别的 leader 的任务会话不算。
func (a *App) latestRunningMemberSession(leaderID, botID int) *Session {
	var out *Session
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || !s.Running() || s.Archived {
			continue
		}
		if s.TaskID != 0 {
			if task := a.BotTaskByID(s.TaskID); task != nil && task.LeaderID != leaderID {
				continue
			}
		}
		if out == nil || s.Updated.After(out.Updated) {
			out = s
		}
	}
	return out
}

// runningBotTaskOfSession 找占用这条会话的运行中任务。优先看会话的 TaskID，
// 再退到按 SessionID 扫描：复用会话的 TaskID 在旧任务完成后仍指旧记录，不能只信它。
func (a *App) runningBotTaskOfSession(leaderID, botID, sessionID int) *BotTask {
	if s := a.SessionByID(sessionID); s != nil && s.TaskID != 0 {
		if task := a.BotTaskByID(s.TaskID); task != nil &&
			task.LeaderID == leaderID && task.BotID == botID && task.SessionID == sessionID &&
			task.Status == BotTaskRunning {
			return task
		}
	}
	for _, task := range a.Tasks {
		if task != nil && task.LeaderID == leaderID && task.BotID == botID &&
			task.SessionID == sessionID && task.Status == BotTaskRunning {
			return task
		}
	}
	return nil
}
