package app

import "time"

// 任务状态。done 之后仍可能带冲突字段；超时后完成用 Late 标记。
const (
	TeamTaskQueued   = "queued"
	TeamTaskRunning  = "running"
	TeamTaskDone     = "done"
	TeamTaskFailed   = "failed"
	TeamTaskCanceled = "canceled"
	TeamTaskTimeout  = "timeout"
)

// 结果应用/合并状态（copy/worktree 用）。
const (
	TeamMergeNone     = ""
	TeamMergePending  = "pending"
	TeamMergeApplied  = "applied"
	TeamMergeMerged   = "merged"
	TeamMergeConflict = "conflict"
	TeamMergeNoChange = "no-changes"
)

// TeamTask 是一次指派。会话与轮次都记下来，方便把完成回调对回任务。
type TeamTask struct {
	ID        int `json:"id"`
	TeamID    int `json:"teamId"`
	BotID     int `json:"botId"`
	SessionID int `json:"sessionId,omitempty"`
	// ReuseSessionID 是派发时选中的成员已有会话：非零时 startTeamTask 不新建会话，
	// 而是把新任务接在这条会话后面（SessionID 开始执行后与它相同）。
	// 只有用户/模型显式选旧会话才设置；零值沿用「每个任务新开任务会话」。
	ReuseSessionID int `json:"reuseSessionId,omitempty"`
	// BranchFromSessionID 是 branchFromSessionId 分支任务的来源会话：非零时
	// ReuseSessionID 指向本次新建的分支会话（保留来源上下文，但来源会话不动）。
	BranchFromSessionID int    `json:"branchFromSessionId,omitempty"`
	Turn                int    `json:"turn,omitempty"`
	Title               string `json:"title"`
	Brief               string `json:"brief,omitempty"`
	Key                 string `json:"key,omitempty"`
	// OriginBotID/OriginSessionID 是发起指派的 leader 会话；wait:false 完成任务后
	// 宿主把结果送回这里，形成新一轮 leader 回合，而不是让工具调用一直阻塞。
	OriginBotID     int `json:"originBotId,omitempty"`
	OriginSessionID int `json:"originSessionId,omitempty"`
	// ItemID 是任务针对的需求/问题登记项；leader 应先登记再指派。
	ItemID   int    `json:"itemId,omitempty"`
	Notified bool   `json:"notified,omitempty"`
	Status   string `json:"status"`
	Result   string `json:"result,omitempty"`
	Error    string `json:"error,omitempty"`
	Late     bool   `json:"late,omitempty"`
	// 并发控制：WriteSet 为空且 Managed=false 表示“未声明写集”；
	// ReadOnly=true 表示只读任务；copy 模式下未声明写集=应用全部改动。
	WriteSet []string `json:"writeSet,omitempty"`
	Managed  bool     `json:"managed,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
	// 隔离模式与 copy/worktree 的现场。
	Isolation      string   `json:"isolation,omitempty"`
	CopyPath       string   `json:"copyPath,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	BaseRef        string   `json:"baseRef,omitempty"`
	BaseBranch     string   `json:"baseBranch,omitempty"`
	Commit         string   `json:"commit,omitempty"`
	Worktree       string   `json:"worktree,omitempty"`
	MergeStatus    string   `json:"mergeStatus,omitempty"`
	MergeConflicts []string `json:"mergeConflicts,omitempty"`
	Conflicts      []string `json:"conflicts,omitempty"`
	OutOfScope     []string `json:"outOfScope,omitempty"`
	// ResolvedFiles 是逐文件裁决记录：路径 -> copy（取副本已写回）/
	// source（取源丢弃副本改动）。重新应用时尊重它：source 不再复报
	// 冲突/越界，copy 已应用幂等跳过。skip 不记录。
	ResolvedFiles  map[string]string `json:"resolvedFiles,omitempty"`
	ForeignChanges []string          `json:"foreignChanges,omitempty"`
	// ChangedFiles 是任务相对基线的全部变化（copy 与 shared 都填；
	// copy 的重命名记为 "old -> new" 一条）。
	ChangedFiles []string `json:"changedFiles,omitempty"`
	// IgnoredFiles 是 copy 应用时落在排除路径上的变化计数（生成文件/目录）：
	// 不应用、不计越界、不阻止副本清理，只报个数。
	IgnoredFiles int `json:"ignoredFiles,omitempty"`
	// DiffStat 是 copy 应用 diff 的总统计，如 "+120 -30"；明细在任务目录
	// 的 diff.patch 与 DiffFileStats（每文件一行）里。
	DiffStat      string   `json:"diffStat,omitempty"`
	DiffFileStats []string `json:"diffFileStats,omitempty"`
	// 副本统计：复制文件数/字节数/耗时、应用耗时、本次实际哈希文件数
	// （stat 预筛命中就不哈希，这个数能看出预筛省了多少）。
	CopyFiles    int           `json:"copyFiles,omitempty"`
	CopyBytes    int64         `json:"copyBytes,omitempty"`
	CopyElapsed  time.Duration `json:"copyElapsed,omitempty"`
	ApplyElapsed time.Duration `json:"applyElapsed,omitempty"`
	HashedFiles  int           `json:"hashedFiles,omitempty"`
	CreatedAt    time.Time     `json:"createdAt,omitempty"`
	StartedAt    time.Time     `json:"startedAt,omitempty"`
	TimeoutAt    time.Time     `json:"timeoutAt,omitempty"`
	EndedAt      time.Time     `json:"endedAt,omitempty"`
	Elapsed      time.Duration `json:"elapsed,omitempty"`
	// SteerCount/LastSteerAt 记录 leader 给运行中任务的提示/警告次数与时间。
	SteerCount  int       `json:"steerCount,omitempty"`
	LastSteerAt time.Time `json:"lastSteerAt,omitempty"`
	// WatchCount/LastWatchAt/LastWatchReason 是宿主后台监听的推送记录
	// （见 team_watch.go）；落盘是为了重启后不重复轰炸同一个任务。
	WatchCount      int       `json:"watchCount,omitempty"`
	LastWatchAt     time.Time `json:"lastWatchAt,omitempty"`
	LastWatchReason string    `json:"lastWatchReason,omitempty"`
	// wait 是宿主侧等待通道；不落盘，进程重启后由下次查询重新判断。
	wait chan struct{}
}

// TeamTaskByID 返回任务；不存在时返回 nil。
func (a *App) TeamTaskByID(id int) *TeamTask {
	for _, t := range a.Tasks {
		if t != nil && t.ID == id {
			return t
		}
	}
	return nil
}

// TeamTasksOf 返回项目组的任务（按创建顺序的副本）。
func (a *App) TeamTasksOf(teamID int) []*TeamTask {
	out := make([]*TeamTask, 0)
	for _, t := range a.Tasks {
		if t != nil && t.TeamID == teamID {
			out = append(out, t)
		}
	}
	return out
}
