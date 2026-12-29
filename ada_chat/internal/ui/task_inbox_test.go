package ui

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 任务收件箱:任务页「通知与里程碑」入口、单层弹窗列里程碑与频率/静默控制、
// 定位到子会话/任务先关弹窗再跳转(深度 ≤1);宽窄截图。
func TestTaskInboxUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "leader", Workspace: t.TempDir(), Icon: "bot", Color: "#5e6ad2"},
			{ID: 2, Name: "成员", Workspace: t.TempDir(), Icon: "bot", Color: "#62626a"},
		},
		ActiveID: 10,
		Sessions: []*app.Session{
			{ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
				ExecMode: app.ExecModeRobot, Updated: now},
			{ID: 30, BotID: 2, Title: "任务会话", TaskID: 99, Updated: now,
				Messages: []*app.Message{{ID: 31, Role: app.RoleAssistant, At: now,
					Tools: []*app.ToolCall{{ID: "t1", Name: "subagent", State: app.ToolDone,
						Details: `{"subagent":{"childSessionId":"child-1","agent":"explore","description":"仓库结构","status":"ok","transcript":[{"kind":"text","text":"结构结论"}]}}`}}}}},
		},
		Tasks: []*app.BotTask{{ID: 99, LeaderID: 1, BotID: 2, SessionID: 30,
			Title: "查仓库", Status: app.BotTaskDone}},
		Inbox: []*app.InboxEntry{
			{ID: 1, Key: "subagent:30:31:t1", Kind: app.InboxDone, BotID: 1,
				SessionID: 30, Turn: 31, TaskID: 99, LeaderID: 1, ToolID: "t1",
				ChildSessionID: "child-1", Title: "子任务「仓库结构」完成",
				Detail: "子会话 child-1", At: now},
			{ID: 2, Key: "decision:ask:q1", Kind: app.InboxDecision, BotID: 1,
				Title: "需拍板：等待回答", Detail: "用哪个方案?", At: now, Reported: true},
		},
	}
	// 通知先关着:条目待汇报状态才看得见,打开后应立即收敛。
	a.Prefs.InboxNotifyOff = true
	u := New(a)

	for _, tc := range []struct {
		name string
		w, h int
	}{{"task-inbox-wide.png", 1280, 860}, {"task-inbox-narrow.png", 700, 860}} {
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		if err := tt.Click("任务"); err != nil {
			t.Fatalf("%s 点侧栏任务入口: %v", tc.name, err)
		}
		tt.Frame()
		if err := tt.Click("通知与里程碑"); err != nil {
			t.Fatalf("%s 点通知与里程碑入口: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"任务收件箱", "不报普通工具流水", "没有新结果不通知",
			"通知：关", "合并窗口：立即", "静默时段：关",
			"完成", "子任务「仓库结构」完成", "待汇报",
			"需拍板", "用哪个方案?", "已汇报",
			"查看子会话", "查看任务", "打开会话", "关闭",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 收件箱应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
		if err := tt.Click("关闭"); err != nil {
			t.Fatalf("%s 关收件箱: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.inboxUp {
			t.Fatalf("%s 关闭后 inboxUp 应为 false", tc.name)
		}
	}
	if a.InboxUnread() != 0 {
		t.Fatalf("打开收件箱后未读应清零,实际 %d", a.InboxUnread())
	}

	// 通知开关:关→开后攒着的条目立即收敛一条合并汇报到主会话。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("任务"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("通知与里程碑"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("通知：关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Prefs.InboxNotifyOff {
		t.Fatal("点通知开关后应打开")
	}
	main := a.MainSession(1)
	found := false
	for _, m := range main.Messages {
		if strings.Contains(m.Text, "【后台任务汇报】") {
			found = true
		}
	}
	if !found || a.InboxPending() != 0 {
		t.Fatalf("打开通知后应收敛汇报: found=%v pending=%d", found, a.InboxPending())
	}

	// 定位子会话:先关收件箱再开抽屉,并切到来源会话。
	if err := tt.Click("查看子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.inboxUp || !u.subagentUp || a.ActiveID != 30 {
		t.Fatalf("查看子会话应关弹窗开抽屉并定位来源会话: inboxUp=%v subagentUp=%v active=%d",
			u.inboxUp, u.subagentUp, a.ActiveID)
	}
	u.subagentUp = false

	// 定位任务:先关收件箱再开协作任务板。
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("任务"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("通知与里程碑"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("查看任务"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.inboxUp || !u.boardCollabOpen() || u.collabLeaderID != 1 {
		t.Fatalf("查看任务应关弹窗开任务板: inboxUp=%v collab=%v leader=%d",
			u.inboxUp, u.boardCollabOpen(), u.collabLeaderID)
	}
}

// 空收件箱:明示暂无新结果,不通知。
func TestTaskInboxEmptyUI(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: time.Now()}},
	}
	u := New(a)
	u.inboxUp = true
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "暂无新结果") {
		t.Fatalf("空收件箱应明示暂无新结果: %q", texts)
	}
	if len(a.Notices) != 0 {
		t.Fatal("无新结果不应产生通知")
	}
}
