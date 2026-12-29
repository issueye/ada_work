package ui

// 紧急 bug 回归(UI 侧):用户发送记录投影成主对话用户
// 气泡+去向标记,顺序按锚点;分页窗口外锚点不串位,
// 锚点 0/孤儿/最新附尾部;真渲染能看到气泡与标记。

import (
	"fmt"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func userSentTestUI(sess *app.Session) *UI {
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Icon: "code"}},
		ActiveID: sess.ID,
		Sessions: []*app.Session{sess},
	}
	a.Prefs.Onboarded = true
	return New(a)
}

func TestUserSentProjectionOrderAndRouteNote(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "发送气泡", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
		Messages: []*app.Message{
			{ID: 1, Role: app.RoleUser, Text: "第一问", At: now},
			{ID: 2, Role: app.RoleAssistant, Text: "已分发", At: now,
				ExecMode: app.ExecModeRobot},
			{ID: 3, Role: app.RoleAssistant, Text: "生成中", At: now,
				Streaming: true, ExecMode: app.ExecModeRobot},
		},
		UserSent: []app.UserSentRecord{
			{ID: 10, Text: "补充给子代理", At: now, AnchorTurnID: 2,
				Route: "发给子代理「前端分析」·已送达"},
			{ID: 11, Text: "插话一句", At: now, AnchorTurnID: 3,
				Route: "已插话当前轮"},
			{ID: 12, Text: "排队一句", At: now, AnchorTurnID: 3,
				Route: "排队中"},
		},
	}
	u := userSentTestUI(sess)
	snap, _, streaming := u.transcriptSnapshotOf(&hostui.Context{}, sess)
	if !streaming {
		t.Fatal("流式状态应保留")
	}
	want := []struct {
		id    int
		text  string
		route string
	}{
		{1, "第一问", ""},
		{2, "", ""},
		{-10, "补充给子代理", "发给子代理「前端分析」·已送达"},
		{3, "", ""},
		{-11, "插话一句", "已插话当前轮"},
		{-12, "排队一句", "排队中"},
	}
	if len(snap.Rows) != len(want) {
		t.Fatalf("行数不符: %+v", snap.Rows)
	}
	for i, w := range want {
		row := snap.Rows[i]
		if row.ID != w.id || row.RouteNote != w.route ||
			(w.text != "" && (row.Mode != "user" || row.Text != w.text)) {
			t.Fatalf("第 %d 行不符: %+v want id=%d text=%q route=%q",
				i, row, w.id, w.text, w.route)
		}
	}
	// 真渲染:气泡正文与去向标记都可见。
	tt := hostui.NewTester(u.Root(), 1000, 900)
	tt.Frame()
	for _, text := range []string{"补充给子代理", "已插话当前轮",
		"发给子代理「前端分析」·已送达", "排队中"} {
		if !tt.HasText(text) {
			t.Fatalf("主对话区应显示 %q: %v", text, tt.Texts())
		}
	}
}

// 分页窗口外锚点不投影不串位;锚点 0/孤儿(锚点消息已
// 删)附尾部且与锚最新记录按原序合并;展开窗口后旧锚
// 点记录出现。
func TestUserSentProjectionWindowAndTail(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	msgs := make([]*app.Message, 0, chatWindowPage+5)
	for i := 0; i < chatWindowPage+5; i++ {
		msgs = append(msgs, &app.Message{
			ID: i + 1, Role: app.RoleUser, At: now,
			Text: fmt.Sprintf("消息 %d", i+1),
		})
	}
	lastID := chatWindowPage + 5
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "长会话", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeAgent, Updated: now, Messages: msgs,
		UserSent: []app.UserSentRecord{
			{ID: 1001, Text: "窗口外旧插话", At: now, AnchorTurnID: 2,
				Route: "已插话当前轮"},
			{ID: 1002, Text: "无锚点排队", At: now, AnchorTurnID: 0,
				Route: "排队中"},
			{ID: 1003, Text: "锚最新一句", At: now, AnchorTurnID: lastID,
				Route: "已插话当前轮"},
			{ID: 1004, Text: "孤儿锚点一句", At: now, AnchorTurnID: 99999,
				Route: "续聊子代理「后端分析」·已发送"},
		},
	}
	u := userSentTestUI(sess)
	snap, _, _ := u.transcriptSnapshotOf(&hostui.Context{}, sess)
	if snap.HiddenEarlier != 5 {
		t.Fatalf("隐藏计数应只认消息行: %d", snap.HiddenEarlier)
	}
	var sentTexts []string
	for _, row := range snap.Rows {
		if row.RouteNote != "" {
			sentTexts = append(sentTexts, row.Text)
		}
	}
	want := []string{"无锚点排队", "锚最新一句", "孤儿锚点一句"}
	if fmt.Sprint(sentTexts) != fmt.Sprint(want) {
		t.Fatalf("窗口外不投影、尾部按原序: got %v want %v", sentTexts, want)
	}
	// 尾部三行就是最后三行(附在最新消息之后)。
	tail := snap.Rows[len(snap.Rows)-3:]
	for i, w := range want {
		if tail[i].Text != w || tail[i].Mode != "user" {
			t.Fatalf("尾行 %d 不符: %+v", i, tail[i])
		}
	}
	// 展开全部窗口后窗口外锚点记录出现且排在锚点行后。
	u.chatShown = chatWindowPage + 10
	snap, _, _ = u.transcriptSnapshotOf(&hostui.Context{}, sess)
	for i, row := range snap.Rows {
		if row.Text == "窗口外旧插话" {
			if i == 0 || snap.Rows[i-1].ID != 2 {
				t.Fatalf("旧锚点记录应排在锚点行后: index=%d prev=%+v",
					i, snap.Rows[i-1])
			}
			return
		}
	}
	t.Fatal("展开窗口后旧锚点记录应出现")
}

// 空会话只有发送记录时不显示空状态,气泡附尾部可见。
func TestUserSentProjectionEmptySession(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "空会话", Kind: app.SessionKindMain,
		Updated: now,
		UserSent: []app.UserSentRecord{
			{ID: 10, Text: "只有排队一句", At: now, Route: "排队中"},
		},
	}
	u := userSentTestUI(sess)
	snap, _, _ := u.transcriptSnapshotOf(&hostui.Context{}, sess)
	if snap.Empty || len(snap.Rows) != 1 ||
		snap.Rows[0].ID != -10 || snap.Rows[0].Text != "只有排队一句" ||
		snap.Rows[0].RouteNote != "排队中" {
		t.Fatalf("空会话发送记录应投影气泡: %+v", snap)
	}
}
