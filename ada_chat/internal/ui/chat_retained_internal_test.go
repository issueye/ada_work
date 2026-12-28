package ui

// 批 E 第五轮对话消息流真保留式守卫:视图只建一次、等值帧
// 零重跑、流式尾段增量只更新信号不重跑行、长会话分页窗口
// 保留批 C 300 行语义;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestTranscriptRetainedBuildsOnceAndStreamTail(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	call := &app.ToolCall{
		ID: "c1", Name: "run_shell", State: app.ToolDone,
		Args: `{"command":"go test ./..."}`, Result: "ok",
		Took: 1200 * time.Millisecond,
	}
	stream := &app.Message{
		ID: 5, Role: app.RoleAssistant, At: now, Streaming: true,
		Parts: []app.Part{
			{Kind: app.PartReasoning, Text: "先定位", Open: false},
			{Kind: app.PartText, Text: "正在整理结论"},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "消息流", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleAssistant, At: now, Text: "较早历史摘要",
					Compact: &app.CompactInfo{
						State: app.CompactDone, OriginalCount: 2, KeptCount: 3,
						Original: []*app.Message{
							{ID: 90, Role: app.RoleUser, Text: "原文一"},
							{ID: 91, Role: app.RoleAssistant, Text: "原文二"},
						},
					}},
				{ID: 2, Role: app.RoleUser, Text: "修好登录", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now, Text: "登录已修复",
					Elapsed: 2 * time.Minute,
					Parts: []app.Part{
						{Kind: app.PartTool, ToolID: call.ID},
						{Kind: app.PartText, Text: "登录已修复"},
					},
					Tools: []*app.ToolCall{call}},
				{ID: 4, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Ack:      "收到。目标：修好登录。后台推进，做完逐项汇报。",
					Elapsed:  time.Minute,
					Report: &app.ExecReport{
						Conclusion: "登录链路已修复",
						Changes:    []string{"login.go"},
						Validation: []string{"run_shell go test ./...（通过）：ok"},
					}},
				stream,
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 1100)
	tt.Frame()
	br := u.transcriptRetained
	if br == nil {
		t.Fatal("消息流桥未创建")
	}
	for _, want := range []string{"已压缩：较早 2 条", "查看原文（2 条）",
		"修好登录", "已完成", "登录已修复", "汇报", "登录链路已修复",
		"思考过程", "生成中"} {
		if !tt.HasText(want) {
			t.Fatalf("消息流应显示 %q: %v", want, tt.Texts())
		}
	}
	built, rows, skips := br.Builds, br.rowBuilds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built || br.rowBuilds != rows {
		t.Fatalf("等值帧不应重跑: builds=%d→%d rows=%d→%d",
			built, br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	// 流式尾段增量:只写信号,行项目不变,末行不重跑。
	stream.Parts[1].Text = "正在整理结论，已经确认根因"
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if br.rowBuilds != rows {
		t.Fatalf("流式增量不应重跑行: rows=%d→%d", rows, br.rowBuilds)
	}
	if got := br.streamSrc.Peek(); !strings.Contains(got, "已经确认根因") {
		t.Fatalf("流式信号未更新: %q", got)
	}
	shotInternal(t, tt, "transcript-retained-wide.png")
	tt.Resize(700, 1100)
	tt.Frame()
	shotInternal(t, tt, "transcript-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "transcript-retained-dark.png")
}

func TestTranscriptRetainedPaginationWindow(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	msgs := make([]*app.Message, 0, chatWindowPage+5)
	for i := 0; i < chatWindowPage+5; i++ {
		msgs = append(msgs, &app.Message{
			ID: i + 1, Role: app.RoleUser, At: now,
			Text: fmt.Sprintf("消息 %d", i+1),
		})
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "长会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: now, Messages: msgs,
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	br := u.transcriptRetained
	if br == nil || br.Snap.Peek() == nil {
		t.Fatal("消息流桥未创建")
	}
	snap := br.Snap.Peek()
	if snap.HiddenEarlier != 5 || len(snap.Rows) != chatWindowPage {
		t.Fatalf("默认窗口应尾部 %d 行/隐藏 5: hidden=%d rows=%d",
			chatWindowPage, snap.HiddenEarlier, len(snap.Rows))
	}
	if !tt.HasText("显示更早的消息（还有 5 条）") {
		t.Fatalf("应显示分页入口: %v", tt.Texts())
	}
	tt.Scroll(500, 300, 0, -100000)
	tt.Frame()
	if err := tt.Click("显示更早的消息"); err != nil {
		t.Fatalf("点击显示更早失败: %v", err)
	}
	tt.Frame()
	snap = br.Snap.Peek()
	if snap.HiddenEarlier != 0 || len(snap.Rows) != chatWindowPage+5 {
		t.Fatalf("展开后应显示全部: hidden=%d rows=%d",
			snap.HiddenEarlier, len(snap.Rows))
	}
}
