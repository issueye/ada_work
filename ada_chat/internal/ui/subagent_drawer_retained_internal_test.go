package ui

// 批 E 第四轮子代理抽屉真保留式守卫:打开只建一次、等值帧
// 零重跑;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"encoding/json"
	"strings"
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

// TestSubagentDrawerLongConclusionScrolls 守长结论滚动回归:
// 描述+结论+过程同一 ScrollView,已结束打开停顶部看结论首行,
// 向下滚结论整体上移、滚到底过程可见;头部与 footer 固定不动。
// 旧结构结论 NoShrink 在滚动区外撑满面板,结论滚不了、过程被挤没。
func TestSubagentDrawerLongConclusionScrolls(t *testing.T) {
	isolateStatePath(t)
	conclusion := "结论首行标记。\n\n" +
		strings.Repeat("这是结论正文段落,用于把抽屉内容撑到远超面板高度。\n\n", 40) +
		"结论末行标记。"
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId":  "sess-child-long",
		"agent":           "explore",
		"description":     "查长结论",
		"status":          "ok",
		"stageConclusion": conclusion,
		"startedAt":       "2026-11-30T08:00:00Z",
		"endedAt":         "2026-11-30T08:00:05Z",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "找 foo 的定义"},
			map[string]any{"kind": "assistant", "text": "过程末行标记。"},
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
					ID: "call-sub-long", Name: "subagent", State: app.ToolDone,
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
	u.openSubagent(1, 2, "call-sub-long", d)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	first, ok := tt.Find("结论首行标记。")
	if !ok {
		t.Fatalf("结论首行应存在: %v", tt.Texts())
	}
	// 已结束不 FollowEnd:打开停在顶部,首行在窗内、末行在窗外。
	if first.Y < 0 || first.Y >= 860 {
		t.Fatalf("已结束打开应停顶部看结论首行: y=%.1f", first.Y)
	}
	last, ok := tt.Find("结论末行标记。")
	if !ok || last.Y < 860 {
		t.Fatalf("长结论末行应在窗外待滚: ok=%v y=%.1f", ok, last.Y)
	}
	title, ok := tt.Find("子会话 · explore")
	if !ok {
		t.Fatalf("抽屉标题应存在: %v", tt.Texts())
	}
	footer, ok := tt.Access("子会话续聊")
	if !ok || footer.Bounds.Y < 0 || footer.Bounds.Y >= 860 {
		t.Fatalf("footer 应固定在窗内: ok=%v bounds=%+v", ok, footer.Bounds)
	}

	// 向下滚:结论整体上移,头部与 footer 不动。
	tt.Scroll(980, 400, 0, 600)
	tt.Frame()
	firstAfter, ok := tt.Find("结论首行标记。")
	if !ok || firstAfter.Y >= first.Y {
		t.Fatalf("长结论应随滚动区上移: y %.1f → %.1f", first.Y, firstAfter.Y)
	}
	if titleAfter, _ := tt.Find("子会话 · explore"); titleAfter.Y != title.Y {
		t.Fatalf("头部应固定: y %.1f → %.1f", title.Y, titleAfter.Y)
	}
	if footerAfter, _ := tt.Access("子会话续聊"); footerAfter.Bounds.Y != footer.Bounds.Y {
		t.Fatalf("footer 应固定: y %.1f → %.1f", footer.Bounds.Y, footerAfter.Bounds.Y)
	}

	// 滚到底:过程区在结论之后、footer 之上可见,不再被挤没。
	tt.Scroll(980, 400, 0, 100000)
	tt.Frame()
	proc, ok := tt.Find("过程末行标记。")
	if !ok || proc.Y < 0 || proc.Y >= footer.Bounds.Y {
		t.Fatalf("滚到底过程应可见于 footer 之上: ok=%v y=%.1f footerY=%.1f",
			ok, proc.Y, footer.Bounds.Y)
	}
	if lastAfter, _ := tt.Find("结论末行标记。"); lastAfter.Y >= proc.Y {
		t.Fatalf("结论末行应在过程之前: 结论 y=%.1f 过程 y=%.1f", lastAfter.Y, proc.Y)
	}
	shotInternal(t, tt, "subagent-drawer-long-conclusion-scroll.png")
}
