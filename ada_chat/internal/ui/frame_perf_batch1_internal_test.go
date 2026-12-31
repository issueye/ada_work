package ui

// 卡顿修复批1 守卫:卡解码缓存失效、徽标轻量计数与整表
// 折算同口径、揭示重试上限、打字只推 composer 桥。

import (
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// 解码缓存:原文未变命中同一条目;Details/Result 变化重解,
// 投影随之更新,不拿旧结论冒充现状。
func TestSubagentDecodeCacheInvalidatesOnChange(t *testing.T) {
	call := &app.ToolCall{
		ID: "c1", Name: "subagent", State: app.ToolDone,
		Args: `{"agent":"execute","description":"任务一"}`,
		Details: `{"subagent":{"childSessionId":"child-1","status":"ok",` +
			`"transcript":[{"kind":"assistant","text":"结论甲。"}]}}`,
		Result: "[ok]\n结论甲。",
	}
	first := decodeSubagentCard(call)
	if again := decodeSubagentCard(call); again != first {
		t.Fatal("原文未变应命中同一缓存条目")
	}
	msg := &app.Message{ID: 1, Role: app.RoleAssistant}
	if v := subagentViewOf(1, msg, call, time.Now()); v.Conclusion != "结论甲。" {
		t.Fatalf("结论应为结论甲,实际 %q", v.Conclusion)
	}
	call.Details = `{"subagent":{"childSessionId":"child-1","status":"error",` +
		`"error":"炸了","transcript":[{"kind":"assistant","text":"结论乙。"}]}}`
	call.State = app.ToolFailed
	if decodeSubagentCard(call) == first {
		t.Fatal("Details 变化应重解,不命中旧条目")
	}
	v := subagentViewOf(1, msg, call, time.Now())
	if v.Status != SubagentFailed || v.Conclusion != "结论乙。" || v.Error != "炸了" {
		t.Fatalf("投影应随新 details 更新: %+v", v)
	}
}

// 徽标轻量计数与 collectTaskRows 同口径:含同一子会话
// 跨轮合并、最新卡定状态(先运行后完成不计数,反之计数)。
func TestTaskRunningCountMatchesCollectTaskRows(t *testing.T) {
	isolateStatePath(t)
	now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.Local)
	u := New(taskFixtureApp(t, now))
	want := 0
	for _, row := range u.collectTaskRows(now) {
		if row.Active {
			want++
		}
	}
	if got := u.taskRunningCount(now); got != want {
		t.Fatalf("徽标计数 %d 应与整表活跃行 %d 一致", got, want)
	}
	// 同一 child 先运行后完成:合并后不活跃。
	sess := u.App.Sessions[0]
	sess.Messages = append(sess.Messages, &app.Message{
		ID: 99, Role: app.RoleAssistant, At: now,
		Tools: []*app.ToolCall{{
			ID: "c-run-2", Name: "subagent", State: app.ToolDone,
			Details: `{"subagent":{"childSessionId":"child-run","status":"ok"}}`,
		}},
	})
	if got := u.taskRunningCount(now); got != 0 {
		t.Fatalf("最新卡已完成,徽标应为 0,实际 %d", got)
	}
}

// 揭示目标行不存在时重试有上限:插件列表与任务弹窗的
// 16ms 揭示链超限放弃,不无限排全帧。
func TestRevealRetryCapAbandonsMissingRow(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	tt := hostui.NewTester(u.Root(), 1280, 900)
	defer tt.Close()
	tt.Frame()

	u.openPluginDetail("不存在的插件")
	for range revealRetryLimit + 5 {
		tt.Frame()
		if u.pluginListReveal == "" {
			break
		}
	}
	if u.pluginListReveal != "" {
		t.Fatal("插件揭示目标不存在应超限放弃")
	}
	u.pluginListPage = false

	u.taskModalUp = true
	u.taskModalPendingProc = 9999
	u.taskModalPendingFrames = 0
	for range revealRetryLimit + 5 {
		tt.Frame()
		if u.taskModalPendingProc < 0 {
			break
		}
	}
	if u.taskModalPendingProc >= 0 {
		t.Fatal("任务弹窗揭示目标不存在应超限放弃")
	}
}

// 打字只推 composer 桥:草稿与桥快照更新,侧栏等其它桥
// 不被失效(全窗帧折算不跑)。
func TestComposerTypingOnlyPushesComposerBridge(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "输入区", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: time.Now(),
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("给 程序员 发消息"); err != nil {
		t.Fatalf("聚焦输入框失败: %v", err)
	}
	tt.Frame()
	sidebar := u.sidebarRetained
	composer := u.composerRetained
	if sidebar == nil || composer == nil {
		t.Fatal("侧栏/composer 桥未创建")
	}
	sidePushes, sideSkips := sidebar.Pushes, sidebar.Skips
	compPushes := composer.Pushes
	tt.Type("你好")
	if u.App.Draft != "你好" {
		t.Fatalf("打字应写回宿主草稿,实际 %q", u.App.Draft)
	}
	if snap := composer.Snap.Peek(); snap == nil || snap.Draft != "你好" {
		t.Fatalf("composer 桥快照应随打字更新: %+v", snap)
	}
	if composer.Pushes <= compPushes {
		t.Fatal("打字应推 composer 桥快照")
	}
	if sidebar.Pushes != sidePushes || sidebar.Skips != sideSkips {
		t.Fatalf("打字不应触发全窗帧:侧栏 pushes %d→%d skips %d→%d",
			sidePushes, sidebar.Pushes, sideSkips, sidebar.Skips)
	}
}
