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
			{ID: 30, BotID: 1, Title: "归档会话", Archived: true, Updated: now},
		},
		nextID: 100,
	}
}

// 旧数据无 kind:最近更新的未归档普通会话成主会话,其余旁聊,不丢消息。
func TestNormalizeSessionKindsLegacy(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	if got := a.MainSession(1); got == nil || got.ID != 20 {
		t.Fatalf("主会话应为最近更新的 20,实际 %+v", got)
	}
	if !a.SessionByID(10).IsSideSession() {
		t.Fatal("旧会话甲应归旁聊")
	}
	if a.SessionByID(30).Kind == SessionKindMain {
		t.Fatal("归档会话不应成主会话")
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
	activateMailbox(t, a)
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
	if notes := pendingMainNoteTexts(a, main); len(notes) != 1 || !strings.Contains(notes[0], "结论是这样") {
		t.Fatalf("主会话待消费 note 缺结论: %v", notes)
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

func TestExecModeCreationFixed(t *testing.T) {
	a := modesApp()
	// 旧值迁移定性:quiet→robot、detail→agent;无模式按类型补定。
	a.SessionByID(10).ExecMode = "detail"
	a.SessionByID(20).ExecMode = "quiet"
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	if main.ExecMode != ExecModeRobot || a.SessionByID(10).ExecMode != ExecModeAgent {
		t.Fatalf("旧值应迁移定性: main=%s side=%s", main.ExecMode, a.SessionByID(10).ExecMode)
	}
	// 中途切换拒绝。
	if err := a.SetSessionExecMode(main.ID, ExecModeAgent); err == nil {
		t.Fatal("模式创建时固定,中途切换应拒绝")
	}
	// 创建时选模式:机器人旁聊/AGENT 旁聊各自定死。
	robotSide, err := a.NewSideSessionMode(1, ExecModeRobot)
	if err != nil || robotSide.ExecMode != ExecModeRobot || !robotSide.IsSideSession() {
		t.Fatalf("新建机器人旁聊失败: %v %+v", err, robotSide)
	}
	agentSide, err := a.NewSideSessionMode(1, ExecModeAgent)
	if err != nil || agentSide.ExecMode != ExecModeAgent {
		t.Fatalf("新建 AGENT 旁聊失败: %v %+v", err, agentSide)
	}
	if _, err := a.NewSideSessionMode(1, "bogus"); err == nil {
		t.Fatal("非法模式创建应拒绝")
	}
	// 无显式选择:机器人默认优先,再按类型(旁聊 AGENT)。
	if err := a.SetBotDefaultExecMode(1, ExecModeRobot); err != nil {
		t.Fatal(err)
	}
	defSide, err := a.NewSideSession(1)
	if err != nil || defSide.ExecMode != ExecModeRobot {
		t.Fatalf("应继承机器人创建默认: %v %+v", err, defSide)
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
	if a.MainSession(1).ExecMode != ExecModeRobot {
		t.Fatal("主会话默认机器人模式")
	}
}

// 创建切换选 AGENT 建出的机器人,主会话定性为 AGENT 模式;没选过的仍机器人模式。
func TestNewAgentMainSessionMode(t *testing.T) {
	a := &App{
		Bots:   []*Bot{{ID: 1, Name: "代理", Workspace: "/tmp", DefaultExecMode: ExecModeAgent}},
		nextID: 100,
	}
	if !a.OpenBotChat(1) {
		t.Fatal("打开新建 AGENT 失败")
	}
	if got := a.MainSession(1); got == nil || got.ExecMode != ExecModeAgent {
		t.Fatalf("新建 AGENT 主会话应为 AGENT 模式,实际 %+v", got)
	}
	b := &App{Bots: []*Bot{{ID: 2, Name: "机器人", Workspace: "/tmp"}}, nextID: 100}
	if !b.OpenBotChat(2) || b.MainSession(2).ExecMode != ExecModeRobot {
		t.Fatalf("新建机器人主会话应为机器人模式,实际 %+v", b.MainSession(2))
	}
}

// 批 F：移动端选模式建会话创建即定性；空模式按类型默认（旧行为），
// 非法模式明示报错且不建会话；选了模式后机器人默认不能带偏。
func TestGatewaySessionModeSelection(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员", DefaultExecMode: ExecModeAgent}}, nextID: 100}
	main, err := a.NewGatewaySessionMode(1, "主线", ExecModeRobot)
	if err != nil || main.Kind != SessionKindMain || main.ExecMode != ExecModeRobot {
		t.Fatalf("选机器人模式建主会话应定性 robot: %v %+v", err, main)
	}
	if got := a.EffectiveExecMode(main); got != ExecModeRobot {
		t.Fatalf("定性后机器人默认 agent 不能带偏: %s", got)
	}
	side, err := a.NewGatewaySessionMode(1, "支线", ExecModeAgent)
	if err != nil || side.Kind != SessionKindSide || side.ExecMode != ExecModeAgent {
		t.Fatalf("选 AGENT 建旁聊应定性 agent: %v %+v", err, side)
	}
	legacy, err := a.NewGatewaySession(1, "旧移动端")
	if err != nil || legacy.ExecMode != ExecModeAgent {
		t.Fatalf("空模式应按机器人默认定性（旧行为）: %v %+v", err, legacy)
	}
	before := len(a.Sessions)
	if _, err := a.NewGatewaySessionMode(1, "坏模式", "turbo"); err == nil {
		t.Fatal("非法模式应明示报错")
	}
	if len(a.Sessions) != before {
		t.Fatal("非法模式不应建会话")
	}
	// 旧值 quiet/detail 归一（与桌面同口径）。
	old, err := a.NewGatewaySessionMode(1, "旧值", "quiet")
	if err != nil || old.ExecMode != ExecModeRobot {
		t.Fatalf("旧值 quiet 应归一 robot: %v %+v", err, old)
	}
}
