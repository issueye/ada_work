package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// watchFixture 造一个「leader + 成员 + 运行中任务 + leader 会话」的最小现场。
// 任务在 25 分钟前开始、任务会话 5 分钟没有更新,足以触发默认空闲/长任务判定。
func watchFixture(t *testing.T) (*App, *Team, *TeamTask, *Session) {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "leader", Workspace: t.TempDir(), State: BotRunning},
		{ID: 2, Name: "member", Workspace: t.TempDir(), State: BotRunning},
	}}
	tm, err := a.CreateTeam(TeamInput{Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	leaderSession := &Session{ID: 901, BotID: 1, Updated: time.Now().Add(-10 * time.Minute)}
	a.Sessions = append(a.Sessions, leaderSession)
	task, err := a.TeamTaskAssign(tm.ID, 1, 2, "修复登录错误码", "只改错误码并补测试", "watch", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.SetTeamTaskOrigin(task.ID, 1, leaderSession.ID)
	task.StartedAt = time.Now().Add(-25 * time.Minute)
	if s := a.SessionByID(task.SessionID); s != nil {
		s.Updated = time.Now().Add(-5 * time.Minute)
	}
	return a, tm, task, leaderSession
}

func watchHasReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}

// TestTeamWatchIdleAlertDelivered 守住主路径:扫描得出空闲提醒 → 推进 leader 会话
// → 任务记 WatchCount/LastWatchAt → 冷却期内不重复推送。
func TestTeamWatchIdleAlertDelivered(t *testing.T) {
	a, _, task, leaderSession := watchFixture(t)
	cfg := DefaultTeamWatchConfig()
	// 把长任务阈值抬高,只留空闲原因,断言更聚焦。
	cfg.LongAlert = 40 * time.Minute
	now := time.Now()
	alerts := a.ScanTeamWatch(now, cfg)
	if len(alerts) != 1 {
		t.Fatalf("应得 1 条空闲提醒,实际 %+v", alerts)
	}
	if !watchHasReason(alerts[0].Reasons, TeamWatchReasonIdle) ||
		watchHasReason(alerts[0].Reasons, TeamWatchReasonLong) {
		t.Fatalf("原因应只有空闲: %+v", alerts[0].Reasons)
	}
	if alerts[0].TaskID != task.ID || alerts[0].LeaderSessionID != leaderSession.ID || alerts[0].LeaderBotID != 1 {
		t.Fatalf("提醒目标不对: %+v", alerts[0])
	}
	if !strings.Contains(alerts[0].Text, "后台监听") || !strings.Contains(alerts[0].Text, "team_steer") {
		t.Fatalf("正文缺少监听标识或建议: %q", alerts[0].Text)
	}
	if n := a.applyTeamWatchAlerts(alerts, now); n != 1 {
		t.Fatalf("应投递 1 条,实际 %d", n)
	}
	got := ""
	for _, m := range leaderSession.Messages {
		if m != nil && m.Role == RoleUser {
			got = m.Text
		}
	}
	if !strings.Contains(got, "后台监听") {
		t.Fatalf("leader 会话没收到监听消息: %q", got)
	}
	if task.WatchCount != 1 || task.LastWatchAt.IsZero() || task.LastWatchReason != TeamWatchReasonIdle {
		t.Fatalf("任务没有记录监听计数: %+v", task)
	}
	// 冷却期内再扫描不应重复推送。
	if again := a.ScanTeamWatch(now.Add(5*time.Minute), cfg); len(again) != 0 {
		t.Fatalf("冷却期内不应再提醒: %+v", again)
	}
	// 冷却过后可以再来一次(任务仍无进展)。
	if later := a.ScanTeamWatch(now.Add(11*time.Minute), cfg); len(later) != 1 {
		t.Fatalf("冷却过后应重新提醒: %+v", later)
	}
}

// TestTeamWatchSteerIgnored 守住「纠偏后仍无新进展」:会话更新时间停在注入那一刻。
func TestTeamWatchSteerIgnored(t *testing.T) {
	a, _, task, _ := watchFixture(t)
	now := time.Now()
	task.SteerCount = 1
	task.LastSteerAt = now.Add(-5 * time.Minute)
	taskSession := a.SessionByID(task.SessionID)
	taskSession.Updated = now.Add(-6 * time.Minute)
	cfg := DefaultTeamWatchConfig()
	cfg.IdleAlert = 10 * time.Minute
	cfg.LongAlert = 40 * time.Minute
	// 纠偏观察窗口取 max(Cooldown, 2m);这里用 4 分钟便于在 5 分钟处触发。
	cfg.Cooldown = 4 * time.Minute
	alerts := a.ScanTeamWatch(now, cfg)
	if len(alerts) != 1 || !watchHasReason(alerts[0].Reasons, TeamWatchReasonSteerIgnored) {
		t.Fatalf("应识别出纠偏后无进展: %+v", alerts)
	}
}

// TestTeamWatchTaskQuota 守住每小时配额按任务独立：一个下属用掉自己的额度后，
// 另一个停滞任务仍能正常提醒，不再被同一 leader 的共享额度饿死。
func TestTeamWatchTaskQuota(t *testing.T) {
	a, tm, task, _ := watchFixture(t)
	cfg := DefaultTeamWatchConfig()
	cfg.LongAlert = 40 * time.Minute
	cfg.MaxPerHour = 1
	now := time.Now()
	first := a.ScanTeamWatch(now, cfg)
	if len(first) != 1 || first[0].TaskID != task.ID {
		t.Fatalf("第一个任务应使用自己的首次配额: %+v", first)
	}
	a.applyTeamWatchAlerts(first, now)
	cfg.Cooldown = time.Second
	second, err := a.TeamTaskAssign(tm.ID, 1, 2, "第二个任务", "x", "watch-2", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	second.StartedAt = now.Add(-25 * time.Minute)
	if s := a.SessionByID(second.SessionID); s != nil {
		s.Updated = now.Add(-6 * time.Minute)
	}
	next := a.ScanTeamWatch(now.Add(2*time.Second), cfg)
	if len(next) != 1 || next[0].TaskID != second.ID {
		t.Fatalf("第二个任务应使用自己的配额，不能被第一个任务用光: %+v", next)
	}
}

// TestTeamWatchQuotaSpansScans 守住同一任务的每小时配额跨扫描生效:只按单次扫描
// 计数时,冷却一过就能再拿满额,实际远超配置。
func TestTeamWatchQuotaSpansScans(t *testing.T) {
	a, _, _, _ := watchFixture(t)
	cfg := DefaultTeamWatchConfig()
	cfg.LongAlert = 40 * time.Minute
	cfg.Cooldown = time.Second
	cfg.MaxPerHour = 1
	now := time.Now()
	if alerts := a.ScanTeamWatch(now, cfg); len(alerts) != 1 {
		t.Fatalf("第一次扫描应提醒 1 条: %+v", alerts)
	}
	a.applyTeamWatchAlerts(a.ScanTeamWatch(now, cfg), now)
	if alerts := a.ScanTeamWatch(now.Add(2*time.Second), cfg); len(alerts) != 0 {
		t.Fatalf("配额用尽后第二次扫描不应再提醒: %+v", alerts)
	}
}

// TestTeamWatchSteerIgnoredUsesTaskActivity 守住纠偏失效看的是任务会话:
// 成员已经恢复产出时,即使 leader 会话一直没动也不该报“纠偏后无进展”。
func TestTeamWatchSteerIgnoredUsesTaskActivity(t *testing.T) {
	a, _, task, _ := watchFixture(t)
	now := time.Now()
	task.SteerCount = 1
	task.LastSteerAt = now.Add(-5 * time.Minute)
	taskSession := a.SessionByID(task.SessionID)
	taskSession.Updated = now.Add(-10 * time.Second)
	cfg := DefaultTeamWatchConfig()
	cfg.IdleAlert = 10 * time.Minute
	cfg.LongAlert = 40 * time.Minute
	cfg.Cooldown = 4 * time.Minute
	if alerts := a.ScanTeamWatch(now, cfg); len(alerts) != 0 {
		t.Fatalf("任务仍有活动时不应报纠偏失效: %+v", alerts)
	}
}

// TestTeamWatchArchivedOriginFallsBack 守住 origin 会话归档后的回退:
// 没有回退时,leader 归档旧会话后任务再停滞也不会有任何提醒。
func TestTeamWatchArchivedOriginFallsBack(t *testing.T) {
	a, _, _, leaderSession := watchFixture(t)
	leaderSession.Archived = true
	fresh := &Session{ID: 902, BotID: 1, Updated: time.Now().Add(-10 * time.Minute)}
	a.Sessions = append(a.Sessions, fresh)
	cfg := DefaultTeamWatchConfig()
	cfg.LongAlert = 40 * time.Minute
	alerts := a.ScanTeamWatch(time.Now(), cfg)
	if len(alerts) != 1 || alerts[0].LeaderSessionID != fresh.ID {
		t.Fatalf("应回退到 leader 最近会话: %+v", alerts)
	}
}

// TestTeamWatchDisabledScan 守住关闭开关:扫描不产生提醒。
func TestTeamWatchDisabledScan(t *testing.T) {
	a, _, _, _ := watchFixture(t)
	cfg := DefaultTeamWatchConfig()
	cfg.Enabled = false
	if alerts := a.ScanTeamWatch(time.Now(), cfg); len(alerts) != 0 {
		t.Fatalf("关闭后不应提醒: %+v", alerts)
	}
}

// TestTeamWatchAutoSteer 守住可选的自动纠偏:直接注入任务当前回合,
// 并且只按次数上限使用;用尽后退化为提醒。
func TestTeamWatchAutoSteer(t *testing.T) {
	a, _, task, _ := watchFixture(t)
	eng := &injectEngine{}
	a.Engine = eng
	cfg := DefaultTeamWatchConfig()
	cfg.SteerLevel = TeamSteerWarning
	cfg.Cooldown = time.Minute
	cfg.IdleAlert = time.Minute
	cfg.LongAlert = 40 * time.Minute
	now := time.Now()
	alerts := a.ScanTeamWatch(now, cfg)
	if len(alerts) != 1 || alerts[0].Level != TeamSteerWarning {
		t.Fatalf("应产生自动警告: %+v", alerts)
	}
	if n := a.applyTeamWatchAlerts(alerts, now); n != 1 {
		t.Fatalf("自动纠偏应计 1 次投递,实际 %d", n)
	}
	if !strings.Contains(eng.text, "后台监听") || !strings.Contains(eng.text, "leader 警告") {
		t.Fatalf("任务会话没收到自动警告: %q", eng.text)
	}
	if eng.sessionID != task.SessionID {
		t.Fatalf("自动警告注入到了错误的会话: %d,期望 %d", eng.sessionID, task.SessionID)
	}
	if task.SteerCount != 1 || task.WatchCount != 1 || a.teamWatchAutoSteers[task.ID] != 1 {
		t.Fatalf("纠偏/监听计数不对: steer=%d watch=%d auto=%d",
			task.SteerCount, task.WatchCount, a.teamWatchAutoSteers[task.ID])
	}
	// 第二次自动警告仍允许(上限 2 次)。用 3 分钟避开「注入那一刻」的时钟抖动。
	// 任务会话保持无新活动:纠偏失效看的是任务会话,不是 leader 自己的会话。
	if s := a.SessionByID(task.SessionID); s != nil {
		s.Updated = now.Add(-5 * time.Minute)
	}
	second := a.ScanTeamWatch(now.Add(3*time.Minute), cfg)
	if len(second) != 1 || second[0].Level != TeamSteerWarning {
		t.Fatalf("第二次应仍可自动警告: %+v", second)
	}
	a.applyTeamWatchAlerts(second, now.Add(3*time.Minute))
	// 次数用尽后同一任务的 Level 退化为空(只提醒)。
	if s := a.SessionByID(task.SessionID); s != nil {
		s.Updated = now.Add(-5 * time.Minute)
	}
	if again := a.ScanTeamWatch(now.Add(10*time.Minute), cfg); len(again) != 1 {
		t.Fatalf("应仍有提醒: %+v", again)
	} else if again[0].Level != "" {
		t.Fatalf("自动纠偏次数用尽后应退化为提醒,实际 %q", again[0].Level)
	}
}

// TestTeamWatchConfigFromEnv 守住宿主环境变量入口。
func TestTeamWatchConfigFromEnv(t *testing.T) {
	cfg := TeamWatchConfigFromEnv(func(k string) string {
		switch k {
		case "ADA_TEAM_WATCH":
			return "off"
		case "ADA_TEAM_WATCH_INTERVAL":
			return "2s"
		case "ADA_TEAM_WATCH_IDLE":
			return "90s"
		case "ADA_TEAM_WATCH_STEER":
			return "warning"
		}
		return ""
	})
	if cfg.Enabled {
		t.Fatalf("ADA_TEAM_WATCH=off 应关闭监听: %+v", cfg)
	}
	if cfg.Interval != 2*time.Second || cfg.IdleAlert != 90*time.Second || cfg.SteerLevel != TeamSteerWarning {
		t.Fatalf("环境变量没有生效: %+v", cfg)
	}
}

// TestTeamWatchConfigFromPrefs 守住设置页的合并规则:设置项只在没有显式环境变量覆盖时生效。
func TestTeamWatchConfigFromPrefs(t *testing.T) {
	empty := func(string) string { return "" }
	p := Prefs{
		TeamWatchOff: true, TeamWatchIdleMinutes: 4, TeamWatchLongMinutes: 7,
		TeamWatchCooldownMinutes: 8, TeamWatchMaxPerHour: 9,
	}
	cfg := TeamWatchConfigFromPrefs(p, empty)
	if cfg.Enabled || cfg.IdleAlert != 4*time.Minute || cfg.LongAlert != 7*time.Minute ||
		cfg.Cooldown != 8*time.Minute || cfg.MaxPerHour != 9 {
		t.Fatalf("设置页偏好未生效: %+v", cfg)
	}

	// 环境变量是部署层显式覆盖:设置了哪项，该项就不再采用设置页的值。
	partial := func(k string) string {
		if k == "ADA_TEAM_WATCH_LONG" {
			return "11m"
		}
		return ""
	}
	cfg = TeamWatchConfigFromPrefs(p, partial)
	if cfg.Enabled || cfg.IdleAlert != 4*time.Minute || cfg.LongAlert != 11*time.Minute ||
		cfg.Cooldown != 8*time.Minute || cfg.MaxPerHour != 9 {
		t.Fatalf("环境变量应只覆盖它显式设置的项: %+v", cfg)
	}

	all := func(k string) string {
		switch k {
		case "ADA_TEAM_WATCH":
			return "on"
		case "ADA_TEAM_WATCH_IDLE":
			return "12m"
		case "ADA_TEAM_WATCH_LONG":
			return "13m"
		case "ADA_TEAM_WATCH_COOLDOWN":
			return "14m"
		case "ADA_TEAM_WATCH_MAX_PER_HOUR":
			return "15"
		}
		return ""
	}
	cfg = TeamWatchConfigFromPrefs(p, all)
	if !cfg.Enabled || cfg.IdleAlert != 12*time.Minute || cfg.LongAlert != 13*time.Minute ||
		cfg.Cooldown != 14*time.Minute || cfg.MaxPerHour != 15 {
		t.Fatalf("全量环境变量应覆盖设置页: %+v", cfg)
	}
}

// TestReloadTeamWatchLoop 守住设置保存后的“立即生效”:旧循环停掉、新配置成为当前配置，
// 旧停止函数也不会把已经换上的新循环清掉。
func TestReloadTeamWatchLoop(t *testing.T) {
	a := &App{}
	oldStop := a.StartTeamWatchLoop(TeamWatchConfig{Enabled: true, Interval: time.Hour})
	old := a.teamWatchLoop
	if old == nil {
		t.Fatal("启动后应有监听循环")
	}
	a.ReloadTeamWatchLoop(TeamWatchConfig{Enabled: true, Interval: time.Hour, LongAlert: 5 * time.Minute})
	if a.teamWatchLoop == nil || a.teamWatchLoop == old {
		t.Fatal("重载应替换为新的监听循环")
	}
	select {
	case <-old.stop:
	default:
		t.Fatal("重载后旧循环应停止")
	}
	if got := a.TeamWatchSettings().LongAlert; got != 5*time.Minute {
		t.Fatalf("重载后应立即采用新配置, got %s", got)
	}
	oldStop()
	if a.teamWatchLoop == nil {
		t.Fatal("旧循环的停止函数不应清掉新循环")
	}
	a.StopTeamWatchLoop()
}
