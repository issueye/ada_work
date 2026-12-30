package app

import (
	"strings"
	"testing"
	"time"
)

// compactEngine 记录发送与 ForgetSession，验证压缩后 agent 会话作废。
type compactEngine struct {
	sent      []string
	forgotten []int
	canceled  []int
}

func (e *compactEngine) Start(*Bot) error { return nil }
func (e *compactEngine) Stop(int) error   { return nil }
func (e *compactEngine) Send(_ *Bot, _ int, text string, _ int) error {
	e.sent = append(e.sent, text)
	return nil
}
func (e *compactEngine) Cancel(_ int, turn int) error {
	e.canceled = append(e.canceled, turn)
	return nil
}
func (e *compactEngine) Approve(int, string, bool, string) error { return nil }
func (e *compactEngine) Close() error                            { return nil }
func (e *compactEngine) ForgetSession(sessionID int) {
	e.forgotten = append(e.forgotten, sessionID)
}

// compactFixture 是 4 轮对话的主会话：较早 2 轮应被压缩，最近 2 轮保留。
func compactFixture(t *testing.T) (*App, *Session, *compactEngine) {
	t.Helper()
	now := time.Now()
	eng := &compactEngine{}
	s := &Session{
		ID: 1, BotID: 1, Title: "分析 ada_kaki", Kind: SessionKindMain,
		ExecMode: ExecModeRobot, Updated: now, RPCSessionID: "rpc-old",
		Usage: &Usage{InputTokens: 900000},
		Todo: &Todo{Steps: []TodoStep{
			{Content: "迁移 mygo", Status: "completed", Evidence: "go test 全绿", BriefRefs: []string{"A1"}},
			{Content: "真机验证", Status: "in_progress", Acceptance: "Windows 实测通过", BriefRefs: []string{"A2"}},
		}},
		Messages: []*Message{
			{ID: 2, Role: RoleUser, Text: "升级 mygo 到 beta.16", At: now},
			{ID: 3, Role: RoleAssistant, Text: "已升级", At: now,
				Brief:  &TaskBrief{Goal: "升级 mygo", Acceptance: []BriefItem{{ID: "A1", Text: "测试全绿"}, {ID: "A2", Text: "真机通过"}}},
				Report: &ExecReport{Conclusion: "mygo 迁移完成", Unfinished: []string{"真机验"}}},
			{ID: 4, Role: RoleUser, Text: "修缓存命中率", At: now},
			{ID: 5, Role: RoleAssistant, Text: "占位符盐已持久化", At: now},
			{ID: 6, Role: RoleUser, Text: "最近问题甲", At: now},
			{ID: 7, Role: RoleAssistant, Text: "最近回答甲", At: now},
			{ID: 8, Role: RoleUser, Text: "最近问题乙", At: now},
			{ID: 9, Role: RoleAssistant, Text: "最近回答乙", At: now},
		},
	}
	a := &App{
		nextID:   100,
		Engine:   eng,
		Bots:     []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}},
		ActiveID: 1,
		Sessions: []*Session{s},
	}
	activateMailbox(t, a)
	a.enqueueMainNote(s, MailboxEnvelope{Kind: MailboxSystemNotice},
		"旁聊带回：用方案 B")
	return a, s, eng
}

// 摘要是当前会话压缩：不新开旁聊，生成成功前原文不动，成功后
// 摘要+最近消息，plan/契约状态/待消费批不丢，agent 会话作废重建。
func TestRunCompactCommandCurrentSession(t *testing.T) {
	a, s, eng := compactFixture(t)
	card, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Sessions) != 1 || a.ActiveID != 1 {
		t.Fatalf("不应新开会话：sessions=%d active=%d", len(a.Sessions), a.ActiveID)
	}
	if card.Compact == nil || card.Compact.State != CompactRunning ||
		card.Compact.OriginalCount != 4 || card.Compact.KeptCount != 4 {
		t.Fatalf("摘要卡状态不对：%+v", card.Compact)
	}
	if len(s.Messages) != 9 || s.Messages[0].Text != "升级 mygo 到 beta.16" {
		t.Fatalf("生成成功前原文应不动：msgs=%d", len(s.Messages))
	}
	if len(eng.sent) != 1 {
		t.Fatalf("应发一轮摘要请求：%v", eng.sent)
	}
	for _, want := range []string{"压缩当前会话", "升级 mygo 到 beta.16", "mygo 迁移完成",
		"真机验", "不要调用工具", "plan(1/2)", "真机验证", "A2", "任务契约"} {
		if !strings.Contains(eng.sent[0], want) {
			t.Fatalf("摘要请求应含 %q，实际：%q", want, eng.sent[0])
		}
	}
	if strings.Contains(eng.sent[0], "最近问题甲") {
		t.Fatalf("最近保留段不应进摘要请求：%q", eng.sent[0])
	}
	if notes := pendingMainNoteTexts(a, s); len(notes) != 1 {
		t.Fatalf("待消费批不应被摘要轮 claim 吃掉：%v", notes)
	}

	a.BotTurnDone(1, card.ID, "目标：升级 mygo。进展：迁移完成、缓存已修。未完成：真机验。")
	if len(s.Messages) != 5 || s.Messages[0] != card || card.Compact.State != CompactDone {
		t.Fatalf("压缩后应为摘要+最近 4 条：msgs=%d state=%v", len(s.Messages), card.Compact.State)
	}
	if s.Messages[1].Text != "最近问题甲" || s.Messages[4].Text != "最近回答乙" {
		t.Fatalf("最近消息应保留原文：%q / %q", s.Messages[1].Text, s.Messages[4].Text)
	}
	if len(card.Compact.Original) != 4 || card.Compact.Original[0].Text != "升级 mygo 到 beta.16" {
		t.Fatalf("原文快照应可查看/撤销：%+v", card.Compact.Original)
	}
	if s.Todo == nil || len(s.Todo.Steps) != 2 || len(pendingMainNoteTexts(a, s)) != 1 {
		t.Fatalf("plan/待消费批不应丢：todo=%+v notes=%v", s.Todo, pendingMainNoteTexts(a, s))
	}
	if s.RPCSessionID != "" || s.Usage != nil || !s.PreserveTodoOnRebuild {
		t.Fatalf("agent 会话应作废且保 plan 重建：rpc=%q usage=%v preserve=%v",
			s.RPCSessionID, s.Usage, s.PreserveTodoOnRebuild)
	}
	if len(eng.forgotten) != 1 || eng.forgotten[0] != 1 {
		t.Fatalf("引擎应丢掉旧 agent 会话绑定：%v", eng.forgotten)
	}
	// 重建时 ClearAgentDerived 保 plan、清标记。
	a.ClearAgentDerived(1)
	if s.Todo == nil || s.PreserveTodoOnRebuild {
		t.Fatalf("重建应保 plan 并消费标记：todo=%v preserve=%v", s.Todo, s.PreserveTodoOnRebuild)
	}
	// 下一轮 HistoryPrompt 以摘要+最近消息续接，不带较早原文。
	s.Messages = append(s.Messages, &Message{ID: 50, Role: RoleUser, Text: "继续"})
	hist := a.HistoryPrompt(1)
	for _, want := range []string{"此前对话摘要", "目标：升级 mygo", "最近问题甲", "最近回答乙"} {
		if !strings.Contains(hist, want) {
			t.Fatalf("续接上下文应含 %q，实际：%q", want, hist)
		}
	}
	if strings.Contains(hist, "占位符盐已持久化") {
		t.Fatalf("续接上下文不应再带较早原文：%q", hist)
	}
}

// 撤销压缩恢复原文，压缩后新增消息不丢；再次压缩只留最近一次快照。
func TestUndoCompactRestoresOriginal(t *testing.T) {
	a, s, eng := compactFixture(t)
	card, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	a.BotTurnDone(1, card.ID, "摘要正文")
	s.Messages = append(s.Messages,
		&Message{ID: 60, Role: RoleUser, Text: "压缩后新问题"},
		&Message{ID: 61, Role: RoleAssistant, Text: "压缩后新回答"})
	if err := a.UndoCompact(1, card.ID); err != nil {
		t.Fatal(err)
	}
	if len(s.Messages) != 10 || s.Messages[0].Text != "升级 mygo 到 beta.16" ||
		s.Messages[9].Text != "压缩后新回答" {
		t.Fatalf("撤销应恢复原文且保留新消息：msgs=%d", len(s.Messages))
	}
	for _, m := range s.Messages {
		if m.Compact != nil {
			t.Fatalf("撤销后不应留摘要卡：%+v", m.Compact)
		}
	}
	if len(eng.forgotten) != 2 {
		t.Fatalf("撤销也应作废 agent 会话重建：%v", eng.forgotten)
	}
	if err := a.UndoCompact(1, card.ID); err == nil {
		t.Fatal("重复撤销应报错")
	}
}

// 失败/空摘要/取消都不丢原文；失败卡可原地重试，排队消息不被取消吞掉。
func TestCompactFailureKeepsOriginal(t *testing.T) {
	a, s, eng := compactFixture(t)
	card, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	a.BotTurnFailed(1, card.ID, "上游 500")
	if len(s.Messages) != 9 || card.Compact.State != CompactFailed ||
		s.Messages[0].Text != "升级 mygo 到 beta.16" || s.RPCSessionID != "rpc-old" {
		t.Fatalf("失败应原文不动：msgs=%d state=%v rpc=%q", len(s.Messages), card.Compact.State, s.RPCSessionID)
	}
	if len(eng.forgotten) != 0 {
		t.Fatalf("失败不应作废 agent 会话：%v", eng.forgotten)
	}
	// 重试：旧失败卡摘掉，新卡生成；空摘要同样失败保原文。
	card2, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Messages) != 9 {
		t.Fatalf("重试应摘掉旧失败卡：msgs=%d", len(s.Messages))
	}
	a.BotTurnDone(1, card2.ID, "  ")
	if card2.Compact.State != CompactFailed || len(s.Messages) != 9 ||
		s.Messages[0].Text != "升级 mygo 到 beta.16" {
		t.Fatalf("空摘要应失败保原文：state=%v msgs=%d", card2.Compact.State, len(s.Messages))
	}
	// 取消：排队消息照常发出，不随停止被丢。
	seedQueued(a, s, "排队的问题")
	card3, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	if !a.StopTurn() {
		t.Fatal("应能停止摘要生成")
	}
	if card3.Compact.State != CompactFailed || !strings.Contains(card3.Compact.Error, "取消") {
		t.Fatalf("取消应标失败卡：%+v", card3.Compact)
	}
	joined := strings.Join(eng.sent, "\n")
	if !strings.Contains(joined, "排队的问题") {
		t.Fatalf("排队消息应在取消后发出：%v", eng.sent)
	}
	if s.Messages[0].Text != "升级 mygo 到 beta.16" {
		t.Fatal("取消后原文应仍在")
	}
}

// 前置校验：不存在/太少/生成中/托管任务都报错且不留卡、不建会话。
func TestRunCompactCommandGuards(t *testing.T) {
	a, s, _ := compactFixture(t)
	if _, err := a.RunCompactCommand(999); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	s.Messages = s.Messages[:4]
	if _, err := a.RunCompactCommand(1); err == nil {
		t.Fatal("消息太少应明示不压缩")
	}
	if len(s.Messages) != 4 || len(a.Sessions) != 1 {
		t.Fatalf("校验失败不应留卡/建会话：msgs=%d sessions=%d", len(s.Messages), len(a.Sessions))
	}

	a2, s2, _ := compactFixture(t)
	s2.Messages = append(s2.Messages, &Message{ID: 70, Role: RoleAssistant, Streaming: true})
	if _, err := a2.RunCompactCommand(1); err == nil {
		t.Fatal("生成中应报错")
	}
	s2.Messages = s2.Messages[:8]
	s2.TaskID = 7
	if _, err := a2.RunCompactCommand(1); err == nil {
		t.Fatal("托管任务会话应报错")
	}
}

// 压缩闭环(记忆批 A):手动摘要、撤销、agent 侧自动压缩上报三条
// 路径都必须清记忆注入哈希——早期注入的记忆块已被折叠/重建续接
// 不含它,下一轮 preamble 要整块重注入,不能因内容未变跳过。
func TestCompactClearsMemoryInjection(t *testing.T) {
	a, s, _ := compactFixture(t)
	a.memInjected = map[int]string{s.ID: "hash-before"}
	a.memStaged = map[int]string{s.ID: "hash-staged"}
	card, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	a.BotTurnDone(1, card.ID, "摘要正文")
	if _, ok := a.memInjected[s.ID]; ok {
		t.Fatal("手动摘要成功后应清记忆注入哈希,下一轮重注入三块")
	}
	if _, ok := a.memStaged[s.ID]; ok {
		t.Fatal("手动摘要成功后应清注入暂存")
	}
	// 撤销同样清:重建续接的 HistoryPrompt 不含早期记忆块。
	a.memInjected[s.ID] = "hash-again"
	if err := a.UndoCompact(1, card.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.memInjected[s.ID]; ok {
		t.Fatal("撤销压缩后应清记忆注入哈希")
	}
	// agent 侧自动压缩上报:按 bot+turn 定位会话清哈希。
	a.memInjected[s.ID] = "hash-auto"
	turn := s.Messages[len(s.Messages)-1].ID
	a.NoteCompaction(1, turn)
	if _, ok := a.memInjected[s.ID]; ok {
		t.Fatal("自动压缩上报后应清记忆注入哈希")
	}
	// 定位不到会话的上报安静忽略,不误清别的会话。
	a.memInjected[s.ID] = "hash-keep"
	a.NoteCompaction(1, 99999)
	if a.memInjected[s.ID] != "hash-keep" {
		t.Fatal("无效上报不应误清注入哈希")
	}
}

// 压缩后旧对话重现回归:锚在被压缩段的已消费发送气泡随
// 原文折叠(Folded),不因锚点成孤儿在尾部重现;待投递
// 不折叠仍可见;保留段/新消息气泡不受影响;撤销恢复。
func TestCompactFoldsConsumedUserSent(t *testing.T) {
	a, s, _ := compactFixture(t)
	now := time.Now()
	s.UserSent = appUserSentForCompact(now)
	card, err := a.RunCompactCommand(1)
	if err != nil {
		t.Fatal(err)
	}
	a.BotTurnDone(1, card.ID, "摘要正文")
	byText := map[string]UserSentRecord{}
	for _, rec := range s.UserSent {
		byText[rec.Text] = rec
	}
	if !byText["旧插话"].Folded {
		t.Fatalf("被压缩段已消费气泡应折叠: %+v", byText["旧插话"])
	}
	if byText["旧排队"].Folded {
		t.Fatalf("被压缩段待投递气泡不应折叠: %+v", byText["旧排队"])
	}
	if byText["保留段插话"].Folded || byText["无锚点新消息"].Folded {
		t.Fatalf("保留段/新消息气泡不应折叠: %+v", s.UserSent)
	}
	if got := CompactedAssistantTurns(s); got != 2 {
		t.Fatalf("压缩折叠轮数应为 2(轮次编号基数): %d", got)
	}
	if err := a.UndoCompact(1, card.ID); err != nil {
		t.Fatal(err)
	}
	for _, rec := range s.UserSent {
		if rec.Folded {
			t.Fatalf("撤销压缩应恢复折叠气泡: %+v", rec)
		}
	}
	if got := CompactedAssistantTurns(s); got != 0 {
		t.Fatalf("撤销后折叠轮数应归零: %d", got)
	}
}

func appUserSentForCompact(now time.Time) []UserSentRecord {
	return []UserSentRecord{
		{ID: 90, Text: "旧插话", At: now, AnchorTurnID: 3, Route: "已插话当前轮"},
		{ID: 91, Text: "旧排队", At: now, AnchorTurnID: 5, Route: "排队中"},
		{ID: 92, Text: "保留段插话", At: now, AnchorTurnID: 7, Route: "已插话当前轮"},
		{ID: 93, Text: "无锚点新消息", At: now, AnchorTurnID: 0, Route: "排队中"},
	}
}
