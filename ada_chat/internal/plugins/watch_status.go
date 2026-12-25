package plugins

// leader 监听浮窗的数据侧。监听循环由 app 的常驻后台 goroutine 执行;
// 这里只把「当前编排的监听是否开启、正在看几个任务、已提醒几次」交给桌面插件。

import (
	"fmt"
	"strings"

	"ada_chat/internal/app"
)

// WatchStatusInfo 是 leader 后台监听的只读快照。
//
// Enabled 是监听循环的配置开关,不是「正在运行」的进程状态。RunningTasks 是
// 当前 leader 名下状态为 running 的任务数,也就是这一轮扫描会实际观察的数量。
type WatchStatusInfo struct {
	SessionID int `json:"sessionId"`
	LeaderID  int `json:"leaderId,omitempty"`
	// LeaderName 是接收提醒的 leader;CurrentIsLeader 用于显示「当前会话即 leader」。
	LeaderName      string `json:"leaderName,omitempty"`
	CurrentIsLeader bool   `json:"currentIsLeader,omitempty"`
	Enabled         bool   `json:"enabled"`
	RunningTasks    int    `json:"runningTasks"`
	// Reminders 是所有任务 WatchCount 的累计值（不是本小时配额用量）。
	Reminders       int `json:"reminders"`
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
	IdleSeconds     int `json:"idleSeconds,omitempty"`
	LongSeconds     int `json:"longSeconds,omitempty"`
	CooldownSeconds int `json:"cooldownSeconds,omitempty"`
	// MaxPerHour 是单个任务每小时的提醒上限；多个任务各自独立计数。
	MaxPerHour int    `json:"maxPerHour,omitempty"`
	AutoSteer  bool   `json:"autoSteer,omitempty"`
	SteerLevel string `json:"steerLevel,omitempty"`
}

// watchStatusOf 在 UI 线程读取当前会话对应编排的监听状态。
// 任务会话看任务的 leader;leader 自己会话看自己;成员自己会话只在一个
// 名单里时看那个 leader,多个名单不猜(无卡)。
func watchStatusOf(a *app.App, s *app.Session) WatchStatusInfo {
	if a == nil || s == nil {
		return WatchStatusInfo{}
	}
	info := WatchStatusInfo{SessionID: s.ID}
	leaderID := 0
	if s.TaskID != 0 {
		for _, task := range a.Tasks {
			if task != nil && task.ID == s.TaskID {
				leaderID = task.LeaderID
				break
			}
		}
	}
	if leaderID == 0 {
		if a.OrchestrationOf(s.BotID) != nil {
			leaderID = s.BotID
		} else if leaders := a.LeadersOf(s.BotID); len(leaders) == 1 {
			leaderID = leaders[0]
		}
	}
	if leaderID == 0 || a.OrchestrationOf(leaderID) == nil {
		return info
	}
	info.LeaderID = leaderID
	info.CurrentIsLeader = s.BotID == leaderID
	if leader := a.BotByID(leaderID); leader != nil {
		info.LeaderName = leader.Name
	}
	cfg := a.WatchSettings()
	info.Enabled = cfg.Enabled
	info.IntervalSeconds = int(cfg.Interval.Seconds())
	info.IdleSeconds = int(cfg.IdleAlert.Seconds())
	info.LongSeconds = int(cfg.LongAlert.Seconds())
	info.CooldownSeconds = int(cfg.Cooldown.Seconds())
	info.MaxPerHour = cfg.MaxPerHour
	info.SteerLevel = cfg.SteerLevel
	info.AutoSteer = cfg.SteerLevel != ""
	for _, task := range a.Tasks {
		if task == nil || task.LeaderID != leaderID {
			continue
		}
		info.Reminders += task.WatchCount
		if task.Status == app.BotTaskRunning {
			info.RunningTasks++
		}
	}
	return info
}

// watchStatusKey 覆盖开关、任务数与提醒次数;监听刚启动或一条提醒投递后,
// 浮窗都要立刻变成新状态,不能等下一次无关的界面刷新。
func watchStatusKey(info WatchStatusInfo) string {
	return fmt.Sprintf("%d|%d|%q|%t|%t|%d|%d|%d|%d|%d|%d|%d|%t|%q",
		info.SessionID, info.LeaderID, info.LeaderName,
		info.CurrentIsLeader, info.Enabled, info.RunningTasks, info.Reminders,
		info.IntervalSeconds, info.IdleSeconds, info.LongSeconds, info.CooldownSeconds,
		info.MaxPerHour, info.AutoSteer, strings.TrimSpace(info.SteerLevel))
}
