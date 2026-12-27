package app

// 批 F 只读总览：收件箱/恢复/记忆投影齐全且严格只读——不标记
// 已读、恢复只明示桌面做、记忆不带桌面路径。

import (
	"strings"
	"testing"
	"time"
)

func TestBotOverviewReadOnly(t *testing.T) {
	a, bot := blocksApp(t)
	if _, err := a.AppendMemoryBlock(bot.ID, BlockUser, "用户偏好简体中文沟通", "回顾", 5, ""); err != nil {
		t.Fatal(err)
	}
	s := &Session{ID: 7, BotID: bot.ID, Title: "主线", Kind: SessionKindMain,
		Messages: []*Message{{ID: 9, Role: RoleAssistant, ExecMode: ExecModeRobot,
			Recovery: &RunRecovery{State: "recoverable", Reason: "进程被杀",
				PlanDone: 2, PlanTotal: 5, WritesDone: 3, UnknownWrite: true}}}}
	a.Sessions = append(a.Sessions, s)
	a.Inbox = []*InboxEntry{
		{ID: 1, Key: "k1", Kind: InboxDone, BotID: bot.ID, SessionID: 7,
			Title: "子任务完成", At: time.Now()},
		{ID: 2, Key: "k2", Kind: InboxBudget, BotID: bot.ID,
			Title: "用量达 80%", At: time.Now(), Reported: true},
		{ID: 3, Key: "k3", Kind: InboxFailed, BotID: 999,
			Title: "别人的", At: time.Now()},
	}
	ov, err := a.BotOverview(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ov.Note, "只读") || !strings.Contains(ov.Note, "桌面") {
		t.Fatalf("只读口径应明示: %q", ov.Note)
	}
	if len(ov.Inbox) != 2 || ov.InboxUnread != 2 || ov.InboxPending != 1 { // 已汇报未读仍计未读
		t.Fatalf("收件箱投影/计数不符: %+v unread=%d pending=%d", ov.Inbox, ov.InboxUnread, ov.InboxPending)
	}
	if a.Inbox[0].Read {
		t.Fatal("总览只读，不能标记已读")
	}
	foundSession := false
	for _, item := range ov.Inbox {
		if item.SessionID != "" {
			foundSession = true
			if !strings.HasPrefix(item.SessionID, "1:") && !strings.Contains(item.SessionID, ":7") {
				t.Fatalf("来源会话应是聚合键: %q", item.SessionID)
			}
		}
		if item.KindLabel == "" {
			t.Fatal("里程碑应带中文标签")
		}
	}
	if !foundSession {
		t.Fatal("收件箱应带来源会话聚合键")
	}
	if len(ov.Recovery) != 1 || ov.Recovery[0].State != "recoverable" ||
		!strings.Contains(ov.Recovery[0].Action, "桌面") ||
		ov.Recovery[0].WritesDone != 3 || !ov.Recovery[0].UnknownWrite {
		t.Fatalf("恢复投影不符: %+v", ov.Recovery)
	}
	if len(ov.Memory) != 4 {
		t.Fatalf("应有四块记忆: %d", len(ov.Memory))
	}
	userFound := false
	for _, b := range ov.Memory {
		for _, e := range b.Entries {
			if strings.Contains(e.Text, "简体中文") {
				userFound = true
			}
		}
	}
	if !userFound {
		t.Fatal("记忆条目应下发")
	}
	if _, err := a.BotOverview(999); err == nil {
		t.Fatal("机器人不存在应明示报错")
	}
}
