package ui

// 批 E 第四轮子代理抽屉真保留式守卫:打开只建一次、等值帧
// 零重跑;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"encoding/json"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestSubagentDrawerRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": "sess-child-1",
		"agent":          "explore",
		"description":    "查 foo",
		"status":         "ok",
		"startedAt":      "2026-11-30T08:00:00Z",
		"endedAt":        "2026-11-30T08:00:05Z",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "找 foo 的定义"},
			map[string]any{"kind": "assistant", "text": "我先查一下。"},
			map[string]any{"kind": "tool", "name": "read_file",
				"args": `{"path":"a.go"}`, "status": "ok", "text": "package main"},
			map[string]any{"kind": "assistant", "text": "子代理结论:foo 在 a.go。"},
		},
	}})
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			Updated: time.Now(),
			Messages: []*app.Message{{
				ID: 2, Role: app.RoleAssistant,
				Tools: []*app.ToolCall{{
					ID: "call-sub-1", Name: "subagent", State: app.ToolDone,
					Details: string(details),
				}},
			}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	d, ok := parseSubagentDetails(string(details))
	if !ok {
		t.Fatal("details 解析失败")
	}
	u.openSubagent(1, 2, "call-sub-1", d)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.subagentRetained
	if br == nil {
		t.Fatal("子代理抽屉桥未创建")
	}
	for _, want := range []string{"子会话 · explore", "查 foo", "找 foo 的定义",
		"read_file", "子代理结论:foo 在 a.go。", "发送"} {
		if !tt.HasText(want) {
			t.Fatalf("抽屉应显示 %q: %v", want, tt.Texts())
		}
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重建: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	shotInternal(t, tt, "subagent-drawer-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "subagent-drawer-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "subagent-drawer-retained-dark.png")
}
