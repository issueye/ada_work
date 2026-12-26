package app

import (
	"strings"
	"testing"
	"time"
)

func modesApp() *App {
	now := time.Now()
	return &App{
		Bots: []*Bot{{ID: 1, Name: "程序员", Workspace: "/tmp"}},
		Sessions: []*Session{
			{ID: 10, BotID: 1, Title: "旧会话甲", Updated: now.Add(-time.Hour),
				Messages: []*Message{{ID: 11, Role: RoleUser, Text: "甲"}}},
			{ID: 20, BotID: 1, Title: "旧会话乙", Updated: now,
				Messages: []*Message{{ID: 21, Role: RoleUser, Text: "乙"}}},
			{ID: 30, BotID: 1, Title: "任务会话", TaskID: 99, Updated: now},
		},
		nextID: 100,
	}
}

// 旧数据无 kind:最近更新的未归档普通会话成主会话,其余旁聊,任务不归类,不丢消息。
func TestNormalizeSessionKindsLegacy(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	if got := a.MainSession(1); got == nil || got.ID != 20 {
		t.Fatalf("主会话应为最近更新的 20,实际 %+v", got)
	}
	if !a.SessionByID(10).IsSideSession() {
		t.Fatal("旧会话甲应归旁聊")
	}
	if a.SessionByID(30).Kind != "" {
		t.Fatal("任务会话不应归类")
	}
	if len(a.SessionByID(10).Messages) != 1 {
		t.Fatal("归一不能丢消息")
	}
	// 多主会话异常数据:保留最近更新,其余降旁聊。
	a.SessionByID(10).Kind = SessionKindMain
	a.normalizeSessionKinds()
	if a.SessionByID(10).Kind != SessionKindSide || a.MainSession(1).ID != 20 {
		t.Fatal("多主会话应只留一条")
	}
}

func TestSideSessionLifecycle(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	side, err := a.NewSideSession(1)
	if err != nil || !side.IsSideSession() || a.ActiveID != side.ID {
		t.Fatalf("新建旁聊失败: %v %+v", err, side)
	}
	side.Messages = append(side.Messages,
		&Message{ID: a.id(), Role: RoleUser, Text: "旁聊问什么"},
		&Message{ID: a.id(), Role: RoleAssistant, Text: "结论是这样"},
	)
	main, err := a.BringSideConclusionToMain(side.ID)
	if err != nil || main.ID != 20 {
		t.Fatalf("带回主会话失败: %v", err)
	}
	if len(main.PendingContext) != 1 || !strings.Contains(main.PendingContext[0], "结论是这样") {
		t.Fatalf("主会话待注入上下文缺结论: %v", main.PendingContext)
	}
	if err := a.PromoteSideSession(side.ID); err != nil {
		t.Fatalf("转正失败: %v", err)
	}
	if a.MainSession(1).ID != side.ID || !a.SessionByID(20).IsSideSession() {
		t.Fatal("转正后原主会话应降旁聊")
	}
	if err := a.DiscardSideSession(side.ID); err == nil {
		t.Fatal("主会话不应能丢弃")
	}
	if err := a.DiscardSideSession(20); err != nil {
		t.Fatalf("丢弃旁聊失败: %v", err)
	}
	if a.SessionByID(20) != nil {
		t.Fatal("旁聊应已删除")
	}
}

func TestExecModeInheritance(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	if got := a.EffectiveExecMode(main); got != ExecModeDetail {
		t.Fatalf("默认应详细,实际 %s", got)
	}
	if err := a.SetBotDefaultExecMode(1, ExecModeQuiet); err != nil {
		t.Fatal(err)
	}
	if got := a.EffectiveExecMode(main); got != ExecModeQuiet {
		t.Fatalf("应继承机器人默认静默,实际 %s", got)
	}
	if err := a.SetSessionExecMode(main.ID, ExecModeDetail); err != nil {
		t.Fatal(err)
	}
	if got := a.EffectiveExecMode(main); got != ExecModeDetail {
		t.Fatalf("会话显式详细应优先,实际 %s", got)
	}
	if err := a.SetSessionExecMode(main.ID, "bogus"); err == nil {
		t.Fatal("非法模式应拒绝")
	}
}

// 点机器人进主会话;跨机器人投递落主会话不落旁聊。
func TestOpenBotChatGoesMain(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	a.ActiveID = 10
	if !a.OpenBotChat(1) || a.ActiveID != 20 {
		t.Fatalf("点机器人应进主会话 20,实际 ActiveID=%d", a.ActiveID)
	}
	if got := a.latestChatSession(1); got == nil || got.ID != 20 {
		t.Fatalf("投递应落主会话,实际 %+v", got)
	}
}
