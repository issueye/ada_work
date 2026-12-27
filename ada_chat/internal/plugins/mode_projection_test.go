package plugins

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestPublishModeProjection 守住 UI 插件快照的模式投影(批 1):
// bots 带 defaultExecMode,sessions 带 execMode/kind/brief,
// AGENT 会话 brief 缺省(JSON 无 brief 键),session 事件载荷同口径。
func TestPublishModeProjection(t *testing.T) {
	a := &app.App{ActiveID: 5}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot", DefaultExecMode: app.ExecModeRobot}}
	a.Sessions = []*app.Session{
		{ID: 5, BotID: 1, Title: "主会话", Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot,
			Messages: []*app.Message{{ID: 100, Role: app.RoleAssistant, ExecMode: app.ExecModeRobot,
				Brief: &app.TaskBrief{Goal: "修托盘退出", Kind: "change",
					Acceptance: []app.BriefItem{{ID: "A1", Text: "测试全绿"}}}}}},
		{ID: 6, BotID: 1, Title: "旁聊", Kind: app.SessionKindSide, ExecMode: app.ExecModeAgent},
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.Publish(a)
	snap := h.snapshot()
	if len(snap.Bots) != 1 || snap.Bots[0].DefaultExecMode != app.ExecModeRobot {
		t.Fatalf("BotInfo 默认模式投影不符: %+v", snap.Bots)
	}
	if len(snap.Sessions) != 2 {
		t.Fatalf("会话快照不符: %+v", snap.Sessions)
	}
	main, side := snap.Sessions[0], snap.Sessions[1]
	if main.ExecMode != app.ExecModeRobot || main.Kind != app.SessionKindMain ||
		main.Brief == nil || main.Brief.Goal != "修托盘退出" {
		t.Fatalf("主会话投影不符: %+v brief=%+v", main, main.Brief)
	}
	if side.ExecMode != app.ExecModeAgent || side.Kind != app.SessionKindSide || side.Brief != nil {
		t.Fatalf("旁聊投影不符: %+v brief=%+v", side, side.Brief)
	}
	raw, err := json.Marshal(side)
	if err != nil || strings.Contains(string(raw), `"brief"`) {
		t.Fatalf("AGENT 会话 JSON 不应带 brief 键: %s err=%v", raw, err)
	}
	payload := sessionEventPayload(snap)
	if payload["execMode"] != app.ExecModeRobot || payload["kind"] != app.SessionKindMain ||
		payload["brief"] == nil {
		t.Fatalf("session 事件载荷投影不符: %+v", payload)
	}

	// 同一会话新一轮契约:SessionKey 变化,session 事件会重推。
	a.Sessions[0].Messages = append(a.Sessions[0].Messages, &app.Message{
		ID: 101, Role: app.RoleAssistant, ExecMode: app.ExecModeRobot,
		Brief: &app.TaskBrief{Goal: "新任务", Kind: "analysis"}})
	h.Publish(a)
	if h.snapshot().SessionKey == snap.SessionKey {
		t.Fatal("契约变化后 SessionKey 应变化")
	}
	if got := h.snapshot().Sessions[0].Brief; got == nil || got.Goal != "新任务" {
		t.Fatalf("快照 brief 应为最近一轮契约: %+v", got)
	}
}

// 评审 9:变化键含条目 Kind/Boundaries/Decisions,只改这些也
// 算变化重推,不漏推过期投影。
func TestSessionProjectionKeyBriefFields(t *testing.T) {
	base := func() *Snapshot {
		return &Snapshot{ActiveID: 5, Sessions: []SessionInfo{{
			ID: 5, ExecMode: app.ExecModeRobot, Kind: app.SessionKindMain,
			Brief: &app.BriefInfo{Goal: "修托盘", Kind: "change",
				Deliverables: []app.BriefItem{{ID: "D1", Text: "改动", Kind: "change"}},
				Boundaries:   []string{"只改投影"},
				Decisions:    []string{"是否推送"}},
		}}}
	}
	key := sessionProjectionKey(base())
	mutate := map[string]func(*app.BriefInfo){
		"条目Kind": func(b *app.BriefInfo) { b.Deliverables[0].Kind = "validation" },
		"Boundaries": func(b *app.BriefInfo) {
			b.Boundaries = []string{"只改投影", "不推送"}
		},
		"Decisions": func(b *app.BriefInfo) { b.Decisions = []string{"是否发布"} },
		"契约Kind":    func(b *app.BriefInfo) { b.Kind = "analysis" },
	}
	for name, fn := range mutate {
		snap := base()
		fn(snap.Sessions[0].Brief)
		if sessionProjectionKey(snap) == key {
			t.Fatalf("只改 %s 时变化键应变化", name)
		}
	}
	if sessionProjectionKey(base()) != key {
		t.Fatal("相同投影变化键应稳定")
	}
}
