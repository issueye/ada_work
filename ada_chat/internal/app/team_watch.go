// team_watch.go 是「项目组 leader 后台监听」:宿主的常驻后台循环。
//
// 它解决的问题:leader 不该靠人肉轮询。任务跑偏、长时间没有新进展、leader 的提示
// 被无视,这些都要在「任务超时之前」被发现。监听循环定期扫描运行中任务,把一条
// 紧凑的提醒推进 leader 会话(或按配置直接注入 hint/warning),由 leader 自己决定
// 继续、纠偏还是取消。
//
// 边界(刻意不做的事):
//   - 不自动取消/重派任务;纠偏是 leader 的职责,监听只提供证据与建议;
//   - 不代替用户发消息:推送来源固定为「leader 监听」,正文明确标注「宿主自动推送」;
//   - 不写新的存储:提醒次数/时间落在 TeamTask 上,随 state.json 一起持久化;
//   - 不做无上限推送:同一任务冷却、每个任务各自每小时配额,避免把会话刷成噪音,
//     也不让一个下属的提醒挤掉其它人的提醒。
//
// 一切状态改动都在 UI 线程(a.apply)里做,与 StartScheduleLoop 同一套约束。
package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TeamWatch 的默认值。阈值留出「人能看到并反应」的余量:任务上限是 30 分钟,
// 长任务提醒默认在 20 分钟时先到;空闲提醒 3 分钟,少于对话空闲判定(10 分钟)。
const (
	DefaultTeamWatchInterval   = 10 * time.Second
	DefaultTeamWatchIdleAlert  = 3 * time.Minute
	DefaultTeamWatchLongAlert  = 20 * time.Minute
	DefaultTeamWatchCooldown   = 10 * time.Minute
	DefaultTeamWatchMaxPerHour = 6
	DefaultTeamWatchDigestRune = 1200
	DefaultTeamWatchAutoSteers = 2
	// DefaultTeamWatchSteerGrace 是「纠偏后仍无活动」的观察窗口,兜底 Cooldown。
	DefaultTeamWatchSteerGrace = 2 * time.Minute
)

// 监听原因码:落进 TeamTask.LastWatchReason,也给界面/工具一个稳定词表。
const (
	TeamWatchReasonIdle         = "idle"
	TeamWatchReasonLong         = "long"
	TeamWatchReasonSteerIgnored = "steer-ignored"
	TeamWatchReasonToolFailures = "tool-failures"
)

// TeamWatchConfig 是监听循环的策略参数;零值经 normalize 补默认值。
type TeamWatchConfig struct {
	Enabled bool
	// Interval 是扫描周期;<=0 用默认 10s。
	Interval time.Duration
	// IdleAlert 是「会话多久没有新活动」触发提醒;<=0 用默认 3 分钟。
	IdleAlert time.Duration
	// LongAlert 是「任务已运行多久」触发提醒;<=0 用默认 20 分钟。
	LongAlert time.Duration
	// Cooldown 是同一任务两次提醒的最小间隔;<=0 用默认 10 分钟。
	Cooldown time.Duration
	// MaxPerHour 是同一个任务每小时最多收到几条监听提醒;<=0 用默认 6。
	// 配额按任务独立计算，多个任务各自一份，不共享同一 leader 的额度。
	MaxPerHour int
	// SteerLevel 为空表示只提醒;设为 hint/warning 时直接注入任务当前回合,
	// 失败或超过 MaxAutoSteers 次后回退为提醒。
	SteerLevel string
	// MaxAutoSteers 是自动纠偏的次数上限(只统计监听自动注入,不含 leader 手动)。
	MaxAutoSteers int
	// DigestRunes 是单条提醒的正文上限;<=0 用默认 1200。
	DigestRunes int
}

// DefaultTeamWatchConfig 返回开启监听的默认策略。
func DefaultTeamWatchConfig() TeamWatchConfig {
	return TeamWatchConfig{
		Enabled:       true,
		Interval:      DefaultTeamWatchInterval,
		IdleAlert:     DefaultTeamWatchIdleAlert,
		LongAlert:     DefaultTeamWatchLongAlert,
		Cooldown:      DefaultTeamWatchCooldown,
		MaxPerHour:    DefaultTeamWatchMaxPerHour,
		MaxAutoSteers: DefaultTeamWatchAutoSteers,
		DigestRunes:   DefaultTeamWatchDigestRune,
	}
}

// TeamWatchConfigFromEnv 读取宿主进程的监听配置:
//
//	ADA_TEAM_WATCH=off|0|false        关闭监听(默认开启)
//	ADA_TEAM_WATCH_INTERVAL=10s       扫描周期
//	ADA_TEAM_WATCH_IDLE=3m            空闲提醒阈值
//	ADA_TEAM_WATCH_LONG=20m           长任务提醒阈值
//	ADA_TEAM_WATCH_COOLDOWN=10m       同一任务冷却
//	ADA_TEAM_WATCH_MAX_PER_HOUR=6     同一任务每小时配额
//	ADA_TEAM_WATCH_STEER=hint|warning 自动纠偏(默认关)
func TeamWatchConfigFromEnv(getenv func(string) string) TeamWatchConfig {
	cfg := DefaultTeamWatchConfig()
	if getenv == nil {
		return cfg
	}
	if v := strings.TrimSpace(getenv("ADA_TEAM_WATCH")); v != "" {
		switch strings.ToLower(v) {
		case "0", "off", "false", "no":
			cfg.Enabled = false
		}
	}
	cfg.Interval = envDuration(getenv, "ADA_TEAM_WATCH_INTERVAL", cfg.Interval)
	cfg.IdleAlert = envDuration(getenv, "ADA_TEAM_WATCH_IDLE", cfg.IdleAlert)
	cfg.LongAlert = envDuration(getenv, "ADA_TEAM_WATCH_LONG", cfg.LongAlert)
	cfg.Cooldown = envDuration(getenv, "ADA_TEAM_WATCH_COOLDOWN", cfg.Cooldown)
	if n, ok := envInt(getenv, "ADA_TEAM_WATCH_MAX_PER_HOUR"); ok && n > 0 {
		cfg.MaxPerHour = n
	}
	if level := strings.ToLower(strings.TrimSpace(getenv("ADA_TEAM_WATCH_STEER"))); level == TeamSteerHint || level == TeamSteerWarning {
		cfg.SteerLevel = level
	}
	return cfg.normalize()
}

// TeamWatchConfigFromPrefs 合并设置页偏好与环境变量。和技能自检同一优先级:
// 环境变量只要显式设置了某一项就以它为准，没设置的那一项才看设置页保存的偏好。
func TeamWatchConfigFromPrefs(p Prefs, getenv func(string) string) TeamWatchConfig {
	cfg := TeamWatchConfigFromEnv(getenv)
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if strings.TrimSpace(getenv("ADA_TEAM_WATCH")) == "" && p.TeamWatchOff {
		cfg.Enabled = false
	}
	if strings.TrimSpace(getenv("ADA_TEAM_WATCH_IDLE")) == "" && p.TeamWatchIdleMinutes > 0 {
		cfg.IdleAlert = time.Duration(p.TeamWatchIdleMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_TEAM_WATCH_LONG")) == "" && p.TeamWatchLongMinutes > 0 {
		cfg.LongAlert = time.Duration(p.TeamWatchLongMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_TEAM_WATCH_COOLDOWN")) == "" && p.TeamWatchCooldownMinutes > 0 {
		cfg.Cooldown = time.Duration(p.TeamWatchCooldownMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_TEAM_WATCH_MAX_PER_HOUR")) == "" && p.TeamWatchMaxPerHour > 0 {
		cfg.MaxPerHour = p.TeamWatchMaxPerHour
	}
	return cfg.normalize()
}

// TeamWatchConfig 返回设置页偏好与环境变量合并后的监听策略。
func (a *App) TeamWatchConfig() TeamWatchConfig {
	if a == nil {
		return DefaultTeamWatchConfig()
	}
	return TeamWatchConfigFromPrefs(a.Prefs, os.Getenv)
}

func envDuration(getenv func(string) string, key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func envInt(getenv func(string) string, key string) (int, bool) {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

func (c TeamWatchConfig) normalize() TeamWatchConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultTeamWatchInterval
	}
	if c.IdleAlert <= 0 {
		c.IdleAlert = DefaultTeamWatchIdleAlert
	}
	if c.LongAlert <= 0 {
		c.LongAlert = DefaultTeamWatchLongAlert
	}
	if c.Cooldown <= 0 {
		c.Cooldown = DefaultTeamWatchCooldown
	}
	if c.MaxPerHour <= 0 {
		c.MaxPerHour = DefaultTeamWatchMaxPerHour
	}
	if c.MaxAutoSteers <= 0 {
		c.MaxAutoSteers = DefaultTeamWatchAutoSteers
	}
	if c.DigestRunes <= 0 {
		c.DigestRunes = DefaultTeamWatchDigestRune
	}
	if c.SteerLevel != TeamSteerHint && c.SteerLevel != TeamSteerWarning {
		c.SteerLevel = ""
	}
	return c
}

// TeamWatchAlert 是扫描得出的一条提醒(尚未投递)。
type TeamWatchAlert struct {
	TeamID          int
	TaskID          int
	LeaderBotID     int
	LeaderSessionID int
	// Reasons 是原因码;Text 是投递正文(已按 DigestRunes 截断)。
	Reasons []string
	Text    string
	// Level 为空表示只提醒;hint/warning 表示自动纠偏。
	Level string
}

// teamWatchLoop 是一次常驻监听循环的句柄;和自检循环一样单独成类型，
// 重载时旧循环的 stop 不会把新循环一起关掉。
type teamWatchLoop struct {
	stop chan struct{}
	once sync.Once
}

func (l *teamWatchLoop) close() { l.once.Do(func() { close(l.stop) }) }

// StopTeamWatchLoop 停掉当前 leader 监听循环；没有循环时是空操作。
func (a *App) StopTeamWatchLoop() {
	a.teamWatchMu.Lock()
	loop := a.teamWatchLoop
	a.teamWatchLoop = nil
	a.teamWatchMu.Unlock()
	if loop != nil {
		loop.close()
	}
}

// ReloadTeamWatchLoop 按新配置立即重启 leader 监听；关闭时只停旧循环。
// 设置页保存调用它，因此改间隔不必重启整个桌面应用。
func (a *App) ReloadTeamWatchLoop(cfg TeamWatchConfig) {
	a.StartTeamWatchLoop(cfg)
}

// StartTeamWatchLoop 启动常驻监听循环,返回停止函数。每隔 cfg.Interval 扫描一次;
// 重复调用会先停掉旧循环,设置保存后的重载因此不会留下两个扫描器。
// 停止函数幂等,调用后该次循环不再扫描。
func (a *App) StartTeamWatchLoop(cfg TeamWatchConfig) func() {
	cfg = cfg.normalize()
	a.StopTeamWatchLoop()
	// 即使关闭也留下配置:桌面浮窗要能明确显示「监听已关闭」以及原本的周期,
	// 而不是把「没启动」和「关闭」混成同一份零值。
	a.teamWatchMu.Lock()
	a.watchCfg = cfg
	a.teamWatchMu.Unlock()
	if !cfg.Enabled {
		return func() {}
	}
	loop := &teamWatchLoop{stop: make(chan struct{})}
	a.teamWatchMu.Lock()
	a.teamWatchLoop = loop
	a.teamWatchMu.Unlock()
	go func() {
		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-loop.stop:
				return
			case now := <-ticker.C:
				// 与定时任务同一个约束:状态改动只在 UI 线程做。
				a.apply(func() {
					// 旧循环已在重载时被替换:在途的这一次 tick 不能再按旧策略扫描。
					a.teamWatchMu.Lock()
					current := a.teamWatchLoop == loop
					a.teamWatchMu.Unlock()
					if !current {
						return
					}
					a.watchTeamTasks(now, cfg)
				})
			}
		}
	}()
	return func() {
		loop.close()
		a.teamWatchMu.Lock()
		if a.teamWatchLoop == loop {
			a.teamWatchLoop = nil
		}
		a.teamWatchMu.Unlock()
	}
}

// TeamWatchSettings 返回当前 leader 后台监听的配置快照。
// 只应由 UI 线程(或监听循环启动前的装配阶段)调用:配置只在启动/重载循环时写入。
func (a *App) TeamWatchSettings() TeamWatchConfig {
	if a == nil {
		return TeamWatchConfig{}
	}
	a.teamWatchMu.Lock()
	defer a.teamWatchMu.Unlock()
	return a.watchCfg
}

// watchTeamTasks 是一次扫描 + 投递;只在 UI 线程调用。
func (a *App) watchTeamTasks(now time.Time, cfg TeamWatchConfig) {
	if !cfg.Enabled {
		return
	}
	a.applyTeamWatchAlerts(a.scanTeamWatch(now, cfg), now)
}

// ScanTeamWatch 是只读的扫描入口(测试与诊断用):不投递、不改状态。
func (a *App) ScanTeamWatch(now time.Time, cfg TeamWatchConfig) []TeamWatchAlert {
	return a.scanTeamWatch(now, cfg.normalize())
}

func (a *App) scanTeamWatch(now time.Time, cfg TeamWatchConfig) []TeamWatchAlert {
	var out []TeamWatchAlert
	if a == nil || !cfg.Enabled {
		return out
	}
	if a.teamWatchAutoSteers == nil {
		a.teamWatchAutoSteers = map[int]int{}
	}
	// 先按配额去掉已过期的投递记录（teamWatchSentByTask 的 key 是任务 ID）。
	a.teamWatchTrim(now)
	for _, task := range a.Tasks {
		if task == nil || task.Status != TeamTaskRunning {
			continue
		}
		team := a.TeamByID(task.TeamID)
		if team == nil || team.LeaderID == 0 {
			continue
		}
		leader := a.BotByID(team.LeaderID)
		if leader == nil {
			continue
		}
		sessionID := task.OriginSessionID
		if sessionID == 0 {
			sessionID = a.latestLeaderSession(team.LeaderID)
		}
		sess := a.SessionByID(sessionID)
		if sess == nil || sess.Archived {
			// origin 会话被归档/删除后回退到 leader 最近一条普通会话:
			// 否则任务再停滞也不会有任何提醒。
			sessionID = a.latestLeaderSession(team.LeaderID)
			sess = a.SessionByID(sessionID)
			if sess == nil || sess.Archived {
				continue
			}
		}
		if !task.LastWatchAt.IsZero() && now.Sub(task.LastWatchAt) < cfg.Cooldown {
			continue
		}
		// 配额按任务独立计算：多个下属同时运行各有各的每小时额度，不会因彼此的
		// 提醒把共享额度用光；同一任务仍受冷却和每小时配额双重限制。
		if len(a.teamWatchSentByTask[task.ID]) >= cfg.MaxPerHour {
			continue
		}
		prog, err := a.TeamTaskProgress(team.ID, task.ID)
		if err != nil {
			continue
		}
		reasons := teamWatchReasons(task, prog, now, cfg)
		if len(reasons) == 0 {
			continue
		}
		alert := TeamWatchAlert{
			TeamID:          team.ID,
			TaskID:          task.ID,
			LeaderBotID:     leader.ID,
			LeaderSessionID: sess.ID,
			Reasons:         reasons,
			Text:            teamWatchText(task, prog, reasons, cfg.DigestRunes),
			Level:           cfg.SteerLevel,
		}
		if alert.Level != "" && a.teamWatchAutoSteers[task.ID] >= cfg.MaxAutoSteers {
			// 自动纠偏次数用尽:退化为提醒,让 leader 自己决定下一步。
			alert.Level = ""
		}
		out = append(out, alert)
	}
	return out
}

// teamWatchReasons 判定一个运行中任务是否值得提醒;只读。
func teamWatchReasons(task *TeamTask, prog TeamTaskProgress, now time.Time, cfg TeamWatchConfig) []string {
	var reasons []string
	elapsed := prog.Elapsed
	if elapsed <= 0 && !task.StartedAt.IsZero() {
		if d := now.Sub(task.StartedAt); d > 0 {
			elapsed = d
		}
	}
	if prog.IdleSeconds > 0 && time.Duration(prog.IdleSeconds)*time.Second >= cfg.IdleAlert {
		reasons = append(reasons, TeamWatchReasonIdle)
	}
	if elapsed > 0 && elapsed >= cfg.LongAlert {
		reasons = append(reasons, TeamWatchReasonLong)
	}
	// 纠偏后仍无新进展:看的是**任务会话**的空闲时长(prog.IdleSeconds 由任务会话
	// 的最后活动算出)。旧实现比较 leader 会话 Updated,成员恢复了也不会解除,
	// leader 自己发一句话反而会解除。
	if task.SteerCount > 0 && !task.LastSteerAt.IsZero() {
		grace := maxDuration(cfg.Cooldown, DefaultTeamWatchSteerGrace)
		idle := time.Duration(prog.IdleSeconds) * time.Second
		if now.Sub(task.LastSteerAt) >= grace && idle >= grace {
			reasons = append(reasons, TeamWatchReasonSteerIgnored)
		}
	}
	if failed := countFailedTools(prog.Tools); failed >= 2 {
		reasons = append(reasons, TeamWatchReasonToolFailures)
	}
	return reasons
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func countFailedTools(tools []TeamTaskProgressTool) int {
	n := 0
	for _, t := range tools {
		if t.State == "failed" {
			n++
		}
	}
	return n
}

// latestLeaderSession 取 leader 最近一条普通会话(任务会话只读,不能推提醒)。
func (a *App) latestLeaderSession(botID int) int {
	best := 0
	var bestAt time.Time
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || s.TaskID != 0 || s.Archived {
			continue
		}
		if best == 0 || s.Updated.After(bestAt) {
			best, bestAt = s.ID, s.Updated
		}
	}
	return best
}

// teamWatchText 组装投递正文:只给证据与建议,不替 leader 做决定。
func teamWatchText(task *TeamTask, prog TeamTaskProgress, reasons []string, maxRunes int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "【项目组任务 #%d 后台监听】%s\n", task.ID, clipWatchText(task.Title, 120))
	sb.WriteString("状态：执行中")
	if prog.Elapsed > 0 {
		sb.WriteString("，已运行 " + formatWatchDuration(prog.Elapsed))
	}
	if prog.IdleSeconds > 0 {
		sb.WriteString("，空闲 " + formatWatchDuration(time.Duration(prog.IdleSeconds)*time.Second))
	}
	if prog.BotName != "" {
		sb.WriteString("，成员 " + prog.BotName)
	}
	sb.WriteString("\n")
	if prog.SteerCount > 0 {
		fmt.Fprintf(&sb, "leader 已提示/警告 %d 次", prog.SteerCount)
		if !prog.LastSteerAt.IsZero() {
			sb.WriteString("，最近 " + prog.LastSteerAt.Format("15:04:05"))
		}
		sb.WriteString("\n")
	}
	sb.WriteString("监听原因：" + strings.Join(watchReasonText(reasons), "；") + "\n")
	if text := strings.TrimSpace(prog.Progress); text != "" {
		sb.WriteString("最新正文（可能仍在生成）：\n")
		sb.WriteString("> " + strings.ReplaceAll(clipWatchText(text, 420), "\n", "\n> ") + "\n")
	}
	if len(prog.Tools) > 0 {
		names := make([]string, 0, len(prog.Tools))
		for _, t := range prog.Tools {
			label := t.Name
			if t.State != "" {
				label += "(" + t.State + ")"
			}
			names = append(names, label)
		}
		sb.WriteString("最近工具：" + strings.Join(names, "、") + "\n")
	}
	fmt.Fprintf(&sb, "建议：先用 team_progress(taskId=%d) 核对细节；确实跑偏就用 "+
		"team_steer(taskId=%d, level=warning, message=...) 指明必须恢复的边界与验收；"+
		"仍不纠正则 team_cancel 后重派，并把问题登记为 issue。\n", task.ID, task.ID)
	sb.WriteString("（宿主后台监听自动推送，不是用户消息。）")
	return clipWatchText(sb.String(), maxRunes)
}

func watchReasonText(reasons []string) []string {
	out := make([]string, 0, len(reasons))
	for _, r := range reasons {
		switch r {
		case TeamWatchReasonIdle:
			out = append(out, "长时间没有新活动")
		case TeamWatchReasonLong:
			out = append(out, "任务运行接近上限")
		case TeamWatchReasonSteerIgnored:
			out = append(out, "leader 纠偏后仍无新进展")
		case TeamWatchReasonToolFailures:
			out = append(out, "最近工具连续失败")
		default:
			out = append(out, r)
		}
	}
	return out
}

func formatWatchDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		m := int(d / time.Minute)
		s := int((d % time.Minute) / time.Second)
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm%ds", m, s)
	default:
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%dm", h, m)
	}
}

func clipWatchText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	return string(rs[:maxRunes]) + "…"
}

// applyTeamWatchAlerts 投递扫描结果并记录计数;只在 UI 线程调用。
func (a *App) applyTeamWatchAlerts(alerts []TeamWatchAlert, now time.Time) int {
	if a.teamWatchSentByTask == nil {
		a.teamWatchSentByTask = map[int][]time.Time{}
	}
	if a.teamWatchAutoSteers == nil {
		a.teamWatchAutoSteers = map[int]int{}
	}
	delivered := 0
	for _, alert := range alerts {
		if alert.Level != "" {
			// 自动纠偏优先:直接进入任务当前回合,leader 不必再走一步。
			if err := a.TeamTaskSteer(alert.TeamID, alert.LeaderBotID, alert.TaskID, alert.Level, alert.Text); err == nil {
				a.teamWatchAutoSteers[alert.TaskID]++
			} else {
				alert.Level = ""
			}
		}
		if alert.Level == "" {
			s := a.SessionByID(alert.LeaderSessionID)
			if s == nil || s.Archived {
				continue
			}
			a.deliverContext(s, alert.Text, "leader 监听")
		}
		if task := a.TeamTaskByID(alert.TaskID); task != nil {
			task.WatchCount++
			task.LastWatchAt = now
			task.LastWatchReason = strings.Join(alert.Reasons, ",")
		}
		a.teamWatchSentByTask[alert.TaskID] = append(a.teamWatchSentByTask[alert.TaskID], now)
		delivered++
	}
	if delivered > 0 {
		a.persist()
	}
	return delivered
}

// teamWatchTrim 去掉配额窗口之外的投递记录。
func (a *App) teamWatchTrim(now time.Time) {
	if len(a.teamWatchSentByTask) == 0 {
		return
	}
	cut := now.Add(-time.Hour)
	for taskID, times := range a.teamWatchSentByTask {
		kept := times[:0]
		for _, t := range times {
			if t.After(cut) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(a.teamWatchSentByTask, taskID)
		} else {
			a.teamWatchSentByTask[taskID] = kept
		}
	}
}

// teamWatchRemaining 返回某任务在当前窗口内还能收到的提醒条数(诊断用)。
func (a *App) teamWatchRemaining(taskID int, now time.Time, max int) int {
	a.teamWatchTrim(now)
	n := len(a.teamWatchSentByTask[taskID])
	left := max - n
	if left < 0 {
		return 0
	}
	return left
}
