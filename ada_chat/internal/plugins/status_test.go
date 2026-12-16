package plugins

import (
	"testing"
	"time"

	"ada_chat/internal/app"
)

// TestReviewStatusSnapshot 守住回顾浮窗的数据:当前机器人确实加载了
// retrospect 才显示「已开启」,并取会话里最近一条回顾结果。
func TestReviewStatusSnapshot(t *testing.T) {
	now := time.Now()
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小A",
		Caps: &app.Capabilities{Tools: []string{"read_file"}, Plugins: []string{"fs-local", "retrospect"}},
	}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1, Messages: []*app.Message{
		{ID: 10, Role: app.RoleAssistant, At: now.Add(-time.Minute),
			Review: &app.ReviewInfo{Action: "skip", Reason: "旧结果"}},
		{ID: 11, Role: app.RoleAssistant, At: now,
			Review: &app.ReviewInfo{Action: "remember", Written: 2, SkillsWritten: 1,
				Reason: "可以复用", Kinds: []string{"反思"}}},
	}}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()

	h.Publish(a)
	snap := h.snapshot()
	got := snap.Review
	if got.SessionID != 1 || got.BotID != 1 || got.BotName != "小A" {
		t.Fatalf("回顾状态属于当前会话/机器人: %+v", got)
	}
	if !got.Known || !got.Available {
		t.Fatalf("机器人报告了 retrospect,应显示已开启: %+v", got)
	}
	if got.Latest == nil || got.Latest.MessageID != 11 || got.Latest.Written != 2 ||
		got.Latest.SkillsWritten != 1 || got.Latest.Reason != "可以复用" {
		t.Fatalf("应取最近一条回顾结果: %+v", got.Latest)
	}
	if snap.ReviewKey == "" {
		t.Fatal("ReviewKey 应非空,供变化检测使用")
	}

	// 能力报告到达(或换了一个没加载 retrospect 的进程)必须换键,浮窗才会刷新。
	a.Bots[0].Caps = &app.Capabilities{Tools: []string{"read_file"}, Plugins: []string{"fs-local"}}
	h.Publish(a)
	disabled := h.snapshot().Review
	if !disabled.Known || disabled.Available {
		t.Fatalf("能力清单里没有 retrospect 时应为已知但未启用: %+v", disabled)
	}
	if h.snapshot().ReviewKey == snap.ReviewKey {
		t.Fatal("回顾可用性变化应改变 ReviewKey")
	}

	// 尚未握手时不能把「不知道」当成「未启用」。
	a.Bots[0].Caps = nil
	h.Publish(a)
	if h.snapshot().Review.Known {
		t.Fatal("机器人还没报告能力时 Known 应为 false")
	}
}

// TestWatchStatusSnapshot 守住 leader 监听浮窗的数据:当前项目组的开关、
// 运行中任务数与已经投递的提醒次数都来自宿主真实状态。
func TestWatchStatusSnapshot(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "leader"}, {ID: 2, Name: "member"}}
	a.Teams = []*app.Team{{
		ID: 7, Name: "前端组", LeaderID: 1,
		Members: []app.TeamMember{
			{BotID: 1, Role: app.TeamRoleLeader},
			{BotID: 2, Role: app.TeamRoleMember},
		},
	}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1, TeamID: 7}}
	a.Tasks = []*app.TeamTask{
		{ID: 5, TeamID: 7, BotID: 2, Status: app.TeamTaskRunning, WatchCount: 2},
		{ID: 6, TeamID: 7, BotID: 2, Status: app.TeamTaskDone},
	}
	a.StartTeamWatchLoop(app.TeamWatchConfig{Enabled: true, Interval: time.Hour})
	t.Cleanup(a.StopTeamWatchLoop)

	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Publish(a)

	snap := h.snapshot()
	got := snap.Watch
	if got.SessionID != 1 || got.TeamID != 7 || got.TeamName != "前端组" ||
		got.LeaderName != "leader" || !got.CurrentIsLeader {
		t.Fatalf("监听状态应属于当前会话的项目组与 leader: %+v", got)
	}
	if !got.Enabled || got.RunningTasks != 1 || got.Reminders != 2 ||
		got.IntervalSeconds != 3600 || got.IdleSeconds != 180 || got.LongSeconds != 1200 ||
		got.CooldownSeconds != 600 || got.MaxPerHour != app.DefaultTeamWatchMaxPerHour {
		t.Fatalf("监听快照不正确: %+v", got)
	}
	if snap.WatchKey == "" {
		t.Fatal("WatchKey 应非空,供变化检测使用")
	}

	oldKey := snap.WatchKey
	// 保存设置会立刻重载循环:新阈值也应马上进入浮窗快照。
	a.ReloadTeamWatchLoop(app.TeamWatchConfig{Enabled: true, Interval: time.Hour, LongAlert: 5 * time.Minute})
	h.Publish(a)
	if got := h.snapshot().Watch.LongSeconds; got != 300 {
		t.Fatalf("重载后长任务阈值应立即为 300 秒: %+v", h.snapshot().Watch)
	}
	if h.snapshot().WatchKey == oldKey {
		t.Fatal("监听策略变化应改变 WatchKey")
	}

	oldKey = h.snapshot().WatchKey
	a.Tasks[0].WatchCount = 3
	h.Publish(a)
	if h.snapshot().Watch.Reminders != 3 {
		t.Fatalf("提醒次数应随快照更新: %+v", h.snapshot().Watch)
	}
	if h.snapshot().WatchKey == oldKey {
		t.Fatal("提醒次数变化应改变 WatchKey")
	}
}

// TestWatchStatusDisabled 守住「有项目组但监听关闭」:浮窗仍要能显示已关闭,
// 而不是整卡消失让用户无法判断有没有监听。
func TestWatchStatusDisabled(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "leader"}}
	a.Teams = []*app.Team{{ID: 7, Name: "前端组", LeaderID: 1,
		Members: []app.TeamMember{{BotID: 1, Role: app.TeamRoleLeader}}}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1}}
	a.StartTeamWatchLoop(app.TeamWatchConfig{Enabled: false})

	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Publish(a)
	got := h.snapshot().Watch
	if got.TeamID != 7 || got.Enabled {
		t.Fatalf("项目组应可见且监听为关闭: %+v", got)
	}
}
