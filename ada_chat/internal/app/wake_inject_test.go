package app

// 机器人完成通知必须**注入当前回合**,而不是堆进待发送区。
//
// 故障现象(界面):等待方还在生成,收到「【项目管理助手 已完成】…」,
// 它出现在输入框上方的「待发送 1 条」里,要用户手动点「插入」才生效。
// 而等待方的这一轮正等着这个结果——它永远等不到。
//
// 根因:wakeSession 先看 s.Running() 再决定,而 Running 只认「最后一条消息是
// streaming 的 assistant」。等待方常常处在「刚唤醒、等模型第一步」(最后一条是
// user)或「工具执行中」,回合是活的却判成 false。

import (
	"path/filepath"
	"strings"
	"testing"
)

// wakeInjectApp 造一个「等待方会话最后一条不是 streaming」的工作台,
// 引擎支持注入(injectEngine 在 inject_test.go)。
func wakeInjectApp(t *testing.T) (*App, *injectEngine) {
	t.Helper()
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	eng := &injectEngine{}
	a := &App{nextID: 20, Engine: eng}
	a.Bots = []*Bot{
		{ID: 1, Name: "小张", Workspace: dir, State: BotRunning, Permission: PermissionWorkspace},
		{ID: 2, Name: "小李", Workspace: dir, State: BotRunning, Permission: PermissionWorkspace},
	}
	a.Sessions = []*Session{
		// 等待方:最后一条是 user(刚发出去、模型还没回第一步)。
		{ID: 10, Title: "小张的会话", BotID: 1,
			Messages: []*Message{{ID: 40, Role: RoleUser, Text: "等我"}}},
		{ID: 11, Title: "小李的会话", BotID: 2},
	}
	a.ActiveID = 10
	return a, eng
}

// TestWakeInjectsIntoWaitingTurn 守住主修复:回合活着就注入,不进待发送。
func TestWakeInjectsIntoWaitingTurn(t *testing.T) {
	a, eng := wakeInjectApp(t)
	s := a.SessionByID(10)
	if s.Running() {
		t.Fatal("前提:最后一条不是 streaming,不应被判为 Running")
	}

	a.wakeSession(s, "【小李 已完成】结果如下:42")

	if len(a.queuedTexts(s)) != 0 {
		t.Fatalf("不该进待发送(用户要手动点「插入」): %+v", a.queuedTexts(s))
	}
	if !strings.Contains(eng.text, "42") {
		t.Fatalf("应注入到 agent,实际 %q", eng.text)
	}
	// 过程里要留一条「上下文注入 · 机器人结果」，用户能回看。
	last := s.Messages[len(s.Messages)-1]
	found := false
	for _, p := range last.Parts {
		if p.Kind == PartContext && strings.Contains(p.Text, "机器人结果") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应留下上下文注入过程行: %+v", last.Parts)
	}
}

// TestWakeQueuesWhenEngineCannotInject 守住兜底:
// 引擎明确拒绝(回合真的结束了/连接已关)时才排队,而不是丢掉。
func TestWakeQueuesWhenEngineCannotInject(t *testing.T) {
	a, _ := wakeInjectApp(t)
	s := a.SessionByID(10)
	// 连接已关闭的现场:引擎报错,且会话看起来还在生成。
	a.Engine = &injectEngine{err: errInjectClosed}
	s.Messages = append(s.Messages, &Message{ID: 41, Role: RoleAssistant, Streaming: true})

	a.wakeSession(s, "【小李 已完成】结果如下:42")

	if len(a.queuedTexts(s)) != 1 {
		t.Fatalf("无法注入时应排队(不能丢): %+v", a.queuedTexts(s))
	}
}

// TestWakeStartsNewTurnWhenIdle 守住空闲时开新一轮(不是注入)。
func TestWakeStartsNewTurnWhenIdle(t *testing.T) {
	a, eng := wakeInjectApp(t)
	s := a.SessionByID(10)
	a.Engine = &injectEngine{err: errInjectClosed} // 空闲时引擎也会拒绝注入

	a.wakeSession(s, "【小李 已完成】结果如下:42")

	if len(a.queuedTexts(s)) != 0 {
		t.Fatalf("空闲不该排队: %+v", a.queuedTexts(s))
	}
	// sendText 会追加一条用户消息。
	if len(s.Messages) < 2 {
		t.Fatalf("空闲时应开新一轮(追加消息),得到 %d 条", len(s.Messages))
	}
	_ = eng
}
