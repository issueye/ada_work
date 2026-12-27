package main

// 批 F 只读总览移动端：机器人行入口展开面板，收件箱/恢复/记忆
// 只读渲染，恢复明示桌面做、无恢复按钮。

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

func TestOverviewPanelRendersReadOnly(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "1:7", Title: "主线", BotID: 1, Kind: "main"})
	fake.overview = &control.OverviewReply{
		BotID: 1, BotName: "A哒助手",
		Note:         "只读总览：手机上不标记已读、不改记忆；断点恢复请在桌面会话内一键恢复。",
		InboxUnread:  1,
		InboxPending: 1,
		Inbox: []control.OverviewInbox{
			{ID: 1, Kind: "done", KindLabel: "完成", Title: "子任务完成", At: time.Now(), SessionID: "1:7"},
		},
		Recovery: []control.OverviewRecovery{
			{SessionID: "1:7", SessionTitle: "主线", State: "recoverable", Reason: "进程被杀",
				PlanDone: 2, PlanTotal: 5, WritesDone: 3,
				Action: "在桌面打开该会话一键恢复（已完成写入跳过不重复）"},
		},
		Memory: []control.OverviewMemory{
			{Kind: "user", Title: "用户 user", Used: 10, Cap: 2000,
				Entries: []control.OverviewMemoryItem{{Text: "用户偏好简体中文沟通", Source: "回顾"}}},
			{Kind: "task", Title: "任务 task", Used: 0, Cap: 2000},
		},
	}
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "主线")
	if err := tt.Click("查看 A哒助手 的收件箱、恢复与记忆（只读）"); err != nil {
		t.Fatalf("打开总览失败: %v", err)
	}
	waitTextUI(t, tt, "只读总览：手机上不标记已读")
	waitTextUI(t, tt, "任务收件箱（未读 1 · 待汇报 1）")
	waitTextUI(t, tt, "完成 · 子任务完成（未读）")
	waitTextUI(t, tt, "断点恢复")
	waitTextUI(t, tt, "主线 · 可恢复")
	waitTextUI(t, tt, "在桌面打开该会话一键恢复（已完成写入跳过不重复）")
	waitTextUI(t, tt, "常驻记忆（只读）")
	waitTextUI(t, tt, "– 用户偏好简体中文沟通（回顾）")
	// 只读先行：面板不提供恢复/已读处置按钮。
	for _, label := range []string{"一键恢复", "标记已读", "全部已读"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, label); ok {
			t.Fatalf("只读面板不应有处置按钮 %q", label)
		}
	}
	// 收件箱条目可点开来源会话（导航非写入）。
	if err := tt.Click("完成 · 子任务完成（未读）"); err != nil {
		t.Fatalf("点收件箱条目失败: %v", err)
	}
	waitUntil(t, tt, "打开来源会话", func() bool {
		return a.screen.Peek() == int(screenChat) && a.activeSession.Peek() == "1:7"
	})
}
