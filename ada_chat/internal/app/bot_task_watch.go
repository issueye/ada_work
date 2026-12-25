// bot_task_watch.go 是「leader 后台监听」:宿主的常驻后台循环。
//
// 它解决的问题:leader 不该靠人肉轮询。任务跑偏、长时间没有新进展、leader 的提示
// 被无视,这些都要在「任务超时之前」被发现。监听循环定期扫描运行中任务,把一条
// 紧凑的提醒推进 leader 会话(或按配置直接注入 hint/warning),由 leader 自己决定
// 继续、纠偏还是取消。
//
// 边界(刻意不做的事):
//   - 不自动取消/重派任务;纠偏是 leader 的职责,监听只提供证据与建议;
//   - 不代替用户发消息:推送来源固定为「leader 监听」,正文明确标注「宿主自动推送」;
//   - 不写新的存储:提醒次数/时间落在 BotTask 上,随 state.json 一起持久化;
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

// Watch 的默认值。阈值留出「人能看到并反应」的余量:任务上限是 30 分钟,
// 长任务提醒默认在 20 分钟时先到;空闲提醒 3 分钟,少于对话空闲判定(10 分钟)。
const (
	DefaultWatchInterval   = 10 * time.Second
	DefaultWatchIdleAlert  = 3 * time.Minute
	DefaultWatchLongAlert  = 20 * time.Minute
	DefaultWatchCooldown   = 10 * time.Minute
	DefaultWatchMaxPerHour = 6
	DefaultWatchDigestRune = 1200
	DefaultWatchAutoSteers = 2
	// DefaultWatchSteerGrace 是「纠偏后仍无活动」的观察窗口,兜底 Cooldown。
	DefaultWatchSteerGrace = 2 * time.Minute
)

// 监听原因码:落进 BotTask.LastWatchReason,也给界面/工具一个稳定词表。
const (
	WatchReasonIdle         = "idle"
	WatchReasonLong         = "long"
	WatchReasonSteerIgnored = "steer-ignored"
	WatchReasonToolFailures = "tool-failures"
)

// WatchConfig 是监听循环的策略参数;零值经 normalize 补默认值。
type WatchConfig struct {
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

// DefaultWatchConfig 返回开启监听的默认策略。
func DefaultWatchConfig() WatchConfig {
	return WatchConfig{
		Enabled:       true,
		Interval:      DefaultWatchInterval,
		IdleAlert:     DefaultWatchIdleAlert,
		LongAlert:     DefaultWatchLongAlert,
		Cooldown:      DefaultWatchCooldown,
		MaxPerHour:    DefaultWatchMaxPerHour,
		MaxAutoSteers: DefaultWatchAutoSteers,
		DigestRunes:   DefaultWatchDigestRune,
	}
}

// WatchConfigFromEnv 读取宿主进程的监听配置:
//
//	ADA_BOT_TASK_WATCH=off|0|false        关闭监听(默认开启)
//	ADA_BOT_TASK_WATCH_INTERVAL=10s       扫描周期
//	ADA_BOT_TASK_WATCH_IDLE=3m            空闲提醒阈值
//	ADA_BOT_TASK_WATCH_LONG=20m           长任务提醒阈值
//	ADA_BOT_TASK_WATCH_COOLDOWN=10m       同一任务冷却
//	ADA_BOT_TASK_WATCH_MAX_PER_HOUR=6     同一任务每小时配额
//	ADA_BOT_TASK_WATCH_STEER=hint|warning 自动纠偏(默认关)
func WatchConfigFromEnv(getenv func(string) string) WatchConfig {
	cfg := DefaultWatchConfig()
	if getenv == nil {
		return cfg
	}
	if v := strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH")); v != "" {
		switch strings.ToLower(v) {
		case "0", "off", "false", "no":
			cfg.Enabled = false
		}
	}
	cfg.Interval = envDuration(getenv, "ADA_BOT_TASK_WATCH_INTERVAL", cfg.Interval)
	cfg.IdleAlert = envDuration(getenv, "ADA_BOT_TASK_WATCH_IDLE", cfg.IdleAlert)
	cfg.LongAlert = envDuration(getenv, "ADA_BOT_TASK_WATCH_LONG", cfg.LongAlert)
	cfg.Cooldown = envDuration(getenv, "ADA_BOT_TASK_WATCH_COOLDOWN", cfg.Cooldown)
	if n, ok := envInt(getenv, "ADA_BOT_TASK_WATCH_MAX_PER_HOUR"); ok && n > 0 {
		cfg.MaxPerHour = n
	}
	if level := strings.ToLower(strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH_STEER"))); level == SteerHint || level == SteerWarning {
		cfg.SteerLevel = level
	}
	return cfg.normalize()
}

// WatchConfigFromPrefs 合并设置页偏好与环境变量。和技能自检同一优先级:
// 环境变量只要显式设置了某一项就以它为准，没设置的那一项才看设置页保存的偏好。
func WatchConfigFromPrefs(p Prefs, getenv func(string) string) WatchConfig {
	cfg := WatchConfigFromEnv(getenv)
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH")) == "" && p.WatchOff {
		cfg.Enabled = false
	}
	if strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH_IDLE")) == "" && p.WatchIdleMinutes > 0 {
		cfg.IdleAlert = time.Duration(p.WatchIdleMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH_LONG")) == "" && p.WatchLongMinutes > 0 {
		cfg.LongAlert = time.Duration(p.WatchLongMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH_COOLDOWN")) == "" && p.WatchCooldownMinutes > 0 {
		cfg.Cooldown = time.Duration(p.WatchCooldownMinutes) * time.Minute
	}
	if strings.TrimSpace(getenv("ADA_BOT_TASK_WATCH_MAX_PER_HOUR")) == "" && p.WatchMaxPerHour > 0 {
		cfg.MaxPerHour = p.WatchMaxPerHour
	}
	return cfg.normalize()
}

// WatchConfig 返回设置页偏好与环境变量合并后的监听策略。
func (a *App) WatchConfig() WatchConfig {
	if a == nil {
		return DefaultWatchConfig()
	}
	return WatchConfigFromPrefs(a.Prefs, os.Getenv)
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

func (c WatchConfig) normalize() WatchConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultWatchInterval
	}
	if c.IdleAlert <= 0 {
		c.IdleAlert = DefaultWatchIdleAlert
	}
	if c.LongAlert <= 0 {
		c.LongAlert = DefaultWatchLongAlert
	}
	if c.Cooldown <= 0 {
		c.Cooldown = DefaultWatchCooldown
	}
	if c.MaxPerHour <= 0 {
		c.MaxPerHour = DefaultWatchMaxPerHour
	}
	if c.MaxAutoSteers <= 0 {
		c.MaxAutoSteers = DefaultWatchAutoSteers
	}
	if c.DigestRunes <= 0 {
		c.DigestRunes = DefaultWatchDigestRune
	}
	if c.SteerLevel != SteerHint && c.SteerLevel != SteerWarning {
		c.SteerLevel = ""
	}
	return c
}

// forOrch 把单份编排的 Watch 覆盖叠到全局配置上;零值字段跟随全局。
func (c WatchConfig) forOrch(o *Orchestration) WatchConfig {
	if o == nil || o.Watch == nil {
		return c
	}
	w := o.Watch
	if w.Off {
		c.Enabled = false
	}
	if w.IdleMinutes > 0 {
		c.IdleAlert = time.Duration(w.IdleMinutes) * time.Minute
	}
	if w.LongMinutes > 0 {
		c.LongAlert = time.Duration(w.LongMinutes) * time.Minute
	}
	if w.CooldownMinutes > 0 {
		c.Cooldown = time.Duration(w.CooldownMinutes) * time.Minute
	}
	if w.MaxPerHour > 0 {
		c.MaxPerHour = w.MaxPerHour
	}
	return c.normalize()
}

// WatchAlert 是扫描得出的一条提醒(尚未投递)。
type WatchAlert struct {
	LeaderID        int
	TaskID          int
	LeaderBotID     int
	LeaderSessionID int
	// Reasons 是原因码;Text 是投递正文(已按 DigestRunes 截断)。
	Reasons []string
	Text    string
	// Level 为空表示只提醒;hint/warning 表示自动纠偏。
	Level string
}

// watchLoop 是一次常驻监听循环的句柄;和自检循环一样单独成类型，
// 重载时旧循环的 stop 不会把新循环一起关掉。
type watchLoop struct {
	stop chan struct{}
	once sync.Once
}

func (l *watchLoop) close() { l.once.Do(func() { close(l.stop) }) }

// StopWatchLoop 停掉当前 leader 监听循环；没有循环时是空操作。
func (a *App) StopWatchLoop() {
	a.watchMu.Lock()
	loop := a.watchLoop
	a.watchLoop = nil
	a.watchMu.Unlock()
	if loop != nil {
		loop.close()
	}
}

// ReloadWatchLoop 按新配置立即重启 leader 监听；关闭时只停旧循环。
// 设置页保存调用它，因此改间隔不必重启整个桌面应用。
func (a *App) ReloadWatchLoop(cfg WatchConfig) {
	a.StartWatchLoop(cfg)
}

// StartWatchLoop 启动常驻监听循环,返回停止函数。每隔 cfg.Interval 扫描一次;
// 重复调用会先停掉旧循环,设置保存后的重载因此不会留下两个扫描器。
// 停止函数幂等,调用后该次循环不再扫描。
func (a *App) StartWatchLoop(cfg WatchConfig) func() {
	cfg = cfg.normalize()
	a.StopWatchLoop()
	// 即使关闭也留下配置:桌面浮窗要能明确显示「监听已关闭」以及原本的周期,
	// 而不是把「没启动」和「关闭」混成同一份零值。
	a.watchMu.Lock()
	a.watchCfg = cfg
	a.watchMu.Unlock()
	if !cfg.Enabled {
		return func() {}
	}
	loop := &watchLoop{stop: make(chan struct{})}
	a.watchMu.Lock()
	a.watchLoop = loop
	a.watchMu.Unlock()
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
					a.watchMu.Lock()
					current := a.watchLoop == loop
					a.watchMu.Unlock()
					if !current {
						return
					}
					a.watchBotTasks(now, cfg)
				})
			}
		}
	}()
	return func() {
		loop.close()
		a.watchMu.Lock()
		if a.watchLoop == loop {
			a.watchLoop = nil
		}
		a.watchMu.Unlock()
	}
}

// WatchSettings 返回当前 leader 后台监听的配置快照。
// 只应由 UI 线程(或监听循环启动前的装配阶段)调用:配置只在启动/重载循环时写入。
func (a *App) WatchSettings() WatchConfig {
	if a == nil {
		return WatchConfig{}
	}
	a.watchMu.Lock()
	defer a.watchMu.Unlock()
	return a.watchCfg
}

// watchBotTasks 是一次扫描 + 投递;只在 UI 线程调用。
func (a *App) watchBotTasks(now time.Time, cfg WatchConfig) {
	if !cfg.Enabled {
		return
	}
	a.applyWatchAlerts(a.scanWatch(now, cfg), now)
	// 单机器人直聊慢路监听与编排 watch 同一 tick(见 bot_watch.go)。
	a.scanBotSessions(now, cfg)
}

// ScanWatch 是只读的扫描入口(测试与诊断用):不投递、不改状态。
func (a *App) ScanWatch(now time.Time, cfg WatchConfig) []WatchAlert {
	return a.scanWatch(now, cfg.normalize())
}

func (a *App) scanWatch(now time.Time, cfg WatchConfig) []WatchAlert {
	var out []WatchAlert
	if a == nil || !cfg.Enabled {
		return out
	}
	if a.watchAutoSteers == nil {
		a.watchAutoSteers = map[int]int{}
	}
	// 先按配额去掉已过期的投递记录（watchSentByTask 的 key 是任务 ID）。
	a.watchTrim(now)
	for _, task := range a.Tasks {
		if task == nil || task.Status != BotTaskRunning {
			continue
		}
		o := a.OrchestrationOf(task.LeaderID)
		if o == nil {
			continue
		}
		// 单份编排的 Watch 覆盖全局配置(零值字段跟随全局)。
		cfg := cfg.forOrch(o)
		if !cfg.Enabled {
			continue
		}
		leader := a.BotByID(task.LeaderID)
		if leader == nil {
			continue
		}
		sessionID := task.OriginSessionID
		if sessionID == 0 {
			sessionID = a.latestLeaderSession(task.LeaderID)
		}
		sess := a.SessionByID(sessionID)
		if sess == nil || sess.Archived {
			// origin 会话被归档/删除后回退到 leader 最近一条普通会话:
			// 否则任务再停滞也不会有任何提醒。
			sessionID = a.latestLeaderSession(task.LeaderID)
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
		if len(a.watchSentByTask[task.ID]) >= cfg.MaxPerHour {
			continue
		}
		prog, err := a.BotTaskProgress(task.LeaderID, task.ID)
		if err != nil {
			continue
		}
		reasons := watchReasons(task, prog, now, cfg)
		if len(reasons) == 0 {
			continue
		}
		alert := WatchAlert{
			LeaderID:        task.LeaderID,
			TaskID:          task.ID,
			LeaderBotID:     leader.ID,
			LeaderSessionID: sess.ID,
			Reasons:         reasons,
			Text:            watchText(task, prog, reasons, cfg.DigestRunes),
			Level:           cfg.SteerLevel,
		}
		if alert.Level != "" && a.watchAutoSteers[task.ID] >= cfg.MaxAutoSteers {
			// 自动纠偏次数用尽:退化为提醒,让 leader 自己决定下一步。
			alert.Level = ""
		}
		out = append(out, alert)
	}
	return out
}

// watchReasons 判定一个运行中任务是否值得提醒;只读。
func watchReasons(task *BotTask, prog BotTaskProgress, now time.Time, cfg WatchConfig) []string {
	var reasons []string
	elapsed := prog.Elapsed
	if elapsed <= 0 && !task.StartedAt.IsZero() {
		if d := now.Sub(task.StartedAt); d > 0 {
			elapsed = d
		}
	}
	if prog.IdleSeconds > 0 && time.Duration(prog.IdleSeconds)*time.Second >= cfg.IdleAlert {
		reasons = append(reasons, WatchReasonIdle)
	}
	if elapsed > 0 && elapsed >= cfg.LongAlert {
		reasons = append(reasons, WatchReasonLong)
	}
	// 纠偏后仍无新进展:看的是**任务会话**的空闲时长(prog.IdleSeconds 由任务会话
	// 的最后活动算出)。旧实现比较 leader 会话 Updated,成员恢复了也不会解除,
	// leader 自己发一句话反而会解除。
	if task.SteerCount > 0 && !task.LastSteerAt.IsZero() {
		grace := maxDuration(cfg.Cooldown, DefaultWatchSteerGrace)
		idle := time.Duration(prog.IdleSeconds) * time.Second
		if now.Sub(task.LastSteerAt) >= grace && idle >= grace {
			reasons = append(reasons, WatchReasonSteerIgnored)
		}
	}
	if failed := countFailedTools(prog.Tools); failed >= 2 {
		reasons = append(reasons, WatchReasonToolFailures)
	}
	return reasons
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func countFailedTools(tools []BotTaskProgressTool) int {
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

// watchText 组装投递正文:只给证据与建议,不替 leader 做决定。
func watchText(task *BotTask, prog BotTaskProgress, reasons []string, maxRunes int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "【编排任务 #%d 后台监听】%s\n", task.ID, clipWatchText(task.Title, 120))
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
	fmt.Fprintf(&sb, "建议：先用 bot_task_progress(taskId=%d) 核对细节；确实跑偏就用 "+
		"bot_task_steer(taskId=%d, level=warning, message=...) 指明必须恢复的边界与验收；"+
		"仍不纠正则 bot_task_cancel 后重派。\n", task.ID, task.ID)
	sb.WriteString("（宿主后台监听自动推送，不是用户消息。）")
	return clipWatchText(sb.String(), maxRunes)
}

func watchReasonText(reasons []string) []string {
	out := make([]string, 0, len(reasons))
	for _, r := range reasons {
		switch r {
		case WatchReasonIdle:
			out = append(out, "长时间没有新活动")
		case WatchReasonLong:
			out = append(out, "任务运行接近上限")
		case WatchReasonSteerIgnored:
			out = append(out, "leader 纠偏后仍无新进展")
		case WatchReasonToolFailures:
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

// applyWatchAlerts 投递扫描结果并记录计数;只在 UI 线程调用。
func (a *App) applyWatchAlerts(alerts []WatchAlert, now time.Time) int {
	if a.watchSentByTask == nil {
		a.watchSentByTask = map[int][]time.Time{}
	}
	if a.watchAutoSteers == nil {
		a.watchAutoSteers = map[int]int{}
	}
	delivered := 0
	for _, alert := range alerts {
		if alert.Level != "" {
			// 自动纠偏优先:直接进入任务当前回合,leader 不必再走一步。
			if err := a.BotTaskSteer(alert.LeaderBotID, alert.TaskID, alert.Level, alert.Text); err == nil {
				a.watchAutoSteers[alert.TaskID]++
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
		if task := a.BotTaskByID(alert.TaskID); task != nil {
			task.WatchCount++
			task.LastWatchAt = now
			task.LastWatchReason = strings.Join(alert.Reasons, ",")
		}
		a.watchSentByTask[alert.TaskID] = append(a.watchSentByTask[alert.TaskID], now)
		delivered++
	}
	if delivered > 0 {
		a.persist()
	}
	return delivered
}

// watchTrim 去掉配额窗口之外的投递记录。
func (a *App) watchTrim(now time.Time) {
	if len(a.watchSentByTask) == 0 {
		return
	}
	cut := now.Add(-time.Hour)
	for taskID, times := range a.watchSentByTask {
		kept := times[:0]
		for _, t := range times {
			if t.After(cut) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(a.watchSentByTask, taskID)
		} else {
			a.watchSentByTask[taskID] = kept
		}
	}
}

// watchRemaining 返回某任务在当前窗口内还能收到的提醒条数(诊断用)。
func (a *App) watchRemaining(taskID int, now time.Time, max int) int {
	a.watchTrim(now)
	n := len(a.watchSentByTask[taskID])
	left := max - n
	if left < 0 {
		return 0
	}
	return left
}
