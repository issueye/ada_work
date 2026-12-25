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
