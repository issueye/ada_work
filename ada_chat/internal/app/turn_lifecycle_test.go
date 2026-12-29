package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/bus"
)

// lifecycleApp 是机器人模式主会话夹具:带主队列待消费 note,三条发送
// 路径(桌面/重新生成/网关)在同等条件下 preamble 应逐字一致。
func lifecycleApp(t *testing.T) (*App, *Session) {
	t.Helper()
	a := &App{
		Bots:   []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}},
		nextID: 100,
	}
	s := &Session{
		ID: 20, BotID: 1, Title: "主会话", Kind: SessionKindMain,
		ExecMode: ExecModeRobot, Updated: time.Now(),
	}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	activateMailbox(t, a)
	a.enqueueMainNote(s, MailboxEnvelope{Kind: MailboxSystemNotice}, "【旁聊结论带回】用方案 B")
	return a, s
}

// 注册表顺序即注入顺序;新增段必须显式登记在这里,防无意增删重排
// 让某条路径悄悄少一段 preamble。
func TestPreambleRegistryOrder(t *testing.T) {
	want := []string{"orch", "memory", "pending", "asyncSubagents", "continueWarning", "brief", "workbench", "validation", "modelRoles", "taskGraph", "budget"}
	got := preambleSectionNames()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("preamble 注册表顺序漂移: %v", got)
	}
}

// 桌面发送/重新生成/网关三条路径同题 preamble 逐字一致(续跑经
// sendTextWith 同一入口,FromRun 标注由 run_log 测试守),段顺序
// 为待消费批 → 契约 → 验证 → 任务图。
func TestPreambleParityAcrossSendPaths(t *testing.T) {
	const text = "修托盘退出残留"

	aDesktop, sDesktop := lifecycleApp(t)
	aDesktop.sendText(sDesktop, text, nil) // 无引擎当场失败,preamble 已拼好
	desktop := sDesktop.PendingPreamble

	aRegen, sRegen := lifecycleApp(t)
	sRegen.Messages = []*Message{
		{ID: 21, Role: RoleUser, Text: text},
		{ID: 22, Role: RoleAssistant, Text: "旧回复"},
	}
	aRegen.Regenerate(sRegen)
	regen := sRegen.PendingPreamble

	aGateway, sGateway := lifecycleApp(t)
	if turn := aGateway.BeginGatewayTurn(sGateway.ID, text); turn <= 0 {
		t.Fatal("网关轮次应建好")
	}
	gateway := sGateway.PendingPreamble

	// 记忆段随工作台落盘状态变化(首轮建目录后文案不同),不是路径
	// 分叉;从待消费段起逐字对比三条路径。
	suffix := func(a *App, pre string) string {
		i := strings.Index(pre, "【旁聊结论带回】")
		if i < 0 {
			return pre
		}
		// 工作台路径含各夹具隔离家目录，不是路径分叉。
		return strings.ReplaceAll(pre[i:], a.HomeRoot(), "<home>")
	}
	if desktop == "" || suffix(aDesktop, desktop) != suffix(aRegen, regen) ||
		suffix(aDesktop, desktop) != suffix(aGateway, gateway) {
		t.Fatalf("三条路径 preamble 应逐字一致:\n桌面:%q\n重新生成:%q\n网关:%q", desktop, regen, gateway)
	}
	order := []string{"方案 B", "机器人模式", "任务契约", "验证闭环", "子任务任务图"}
	last := -1
	for _, want := range order {
		i := strings.Index(desktop, want)
		if i < 0 || i < last {
			t.Fatalf("preamble 段顺序不对,缺 %q 或乱序: %s", want, desktop)
		}
		last = i
	}
	// 网关消息形状与桌面一致:用户消息在前、assistant 占位在后,id 递增。
	msgs := sGateway.Messages
	if len(msgs) != 2 || msgs[0].Role != RoleUser || msgs[1].Role != RoleAssistant || msgs[0].ID >= msgs[1].ID {
		t.Fatalf("网关消息形状应与桌面一致: %+v", msgs)
	}
	if msgs[1].Brief == nil || msgs[1].Ack == "" {
		t.Fatal("网关轮次应带契约与先回复兜底")
	}
}

// 网关轮次也要发 turn-start,与收尾的 turn-end 配对,不再是孤立
// 结束事件(重构前网关只有 turn-end)。
func TestGatewayTurnPublishesTurnStart(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", Workspace: t.TempDir(), State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot}},
	)
	if _, err := a.BusSubscribe(1, 5, "sys/bot/1/turn-start", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	turn := a.BeginGatewayTurn(5, "修托盘退出残留")
	if turn <= 0 {
		t.Fatal("网关轮次应建好")
	}
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 1 || res.Messages[0].Topic != "sys/bot/1/turn-start" {
		t.Fatalf("网关轮次应发一条 turn-start: %+v", res.Messages)
	}
}

// 摘要轮走统一生命周期但显式 SkipPreamble/钉 AGENT:不带契约、
// 待消费批原样留给下一轮真消息,收尾不吞它。
func TestCompactTurnExplicitSkipPreamble(t *testing.T) {
	a, s, eng := compactFixture(t)
	m, err := a.RunCompactCommand(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.PendingPreamble != "" || s.PendingHistory != "" {
		t.Fatalf("摘要轮不应带 preamble/历史: %q %q", s.PendingPreamble, s.PendingHistory)
	}
	if m.Brief != nil || m.ExecMode != ExecModeAgent || m.Compact == nil {
		t.Fatalf("摘要轮应钉 AGENT 且无契约: %+v", m)
	}
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "摘要") {
		t.Fatalf("摘要请求应经统一 dispatch 发出: %v", eng.sent)
	}
	a.BotTurnDone(1, m.ID, "摘要正文")
	if m.Compact.State != CompactDone {
		t.Fatalf("摘要应完成: %+v", m.Compact)
	}
	if notes := pendingMainNoteTexts(a, s); len(notes) != 1 || !strings.Contains(notes[0], "方案 B") {
		t.Fatalf("待消费批应留给下一轮: %v", notes)
	}
}

// TurnFinalizer 单点收尾:done 落注入标记+汇报+排空队列,failed
// 回滚注入+汇报,重复收尾幂等返回 false 不再改状态。
func TestTurnFinalizerDoneFailedIdempotent(t *testing.T) {
	// done:注入确认、汇报生成、队列排空开新一轮。
	a, s := lifecycleApp(t)
	eng := &compactEngine{}
	a.Engine = eng
	a.sendText(s, "修托盘退出残留", nil)
	turn := s.Messages[len(s.Messages)-1]
	if pre := a.TakePreamble(s.ID); pre == "" {
		t.Fatal("发送路径应取走 preamble")
	}
	seedQueued(a, s, "下一条")
	a.BotTurnDone(1, turn.ID, "修好了,测试全绿。")
	if turn.Streaming || turn.Report == nil {
		t.Fatalf("done 应收尾并生成汇报: %+v", turn)
	}
	if len(mainNoteTexts(a, s)) != 0 {
		t.Fatal("done 应确认注入并 ack 待消费批")
	}
	if len(eng.sent) != 2 {
		t.Fatalf("done 应排空队列发出下一条: %v", eng.sent)
	}
	if a.TurnFinalizer(s, turn, turnFinalizeOptions{Outcome: TurnDone, Final: "迟到"}) {
		t.Fatal("重复收尾应幂等返回 false")
	}
	if strings.Contains(turn.Text, "迟到") {
		t.Fatal("迟到收尾不应改已冻结正文")
	}

	// failed:注入回滚、汇报生成、失败标记与注记齐全。
	a2, s2 := lifecycleApp(t)
	a2.Engine = &compactEngine{}
	a2.sendText(s2, "修托盘退出残留", nil)
	turn2 := s2.Messages[len(s2.Messages)-1]
	_ = a2.TakePreamble(s2.ID)
	a2.BotTurnFailed(1, turn2.ID, "上游超时")
	if !turn2.Failed || turn2.Report == nil || !strings.Contains(turn2.Text, "上游超时") {
		t.Fatalf("failed 应标失败+汇报+注记: %+v", turn2)
	}
	if len(pendingMainNoteTexts(a2, s2)) != 1 {
		t.Fatalf("failed 应 release 待消费批下一轮重注入: %v", pendingMainNoteTexts(a2, s2))
	}
}

// 自身会话失败也要派等互斥的 shared 任务(重构前 failed 漏派,
// 排队任务会一直等到下一次别的事件,属收尾分叉)。
func TestTurnFailedDispatchesQueuedSharedTask(t *testing.T) {
	a, _, _, _ := sharedTaskFixture(t)
	own := &Session{
		ID: 50, BotID: 2, Title: "成员主会话", Kind: SessionKindMain,
		Messages: []*Message{
			{ID: 51, Role: RoleUser, Text: "先忙自己的"},
			{ID: 52, Role: RoleAssistant, Streaming: true, ExecMode: ExecModeAgent},
		},
	}
	a.Sessions = append(a.Sessions, own)
	task, err := a.BotTaskAssign(1, 2, "排队任务", "x", "", false, []string{"src/a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != BotTaskQueued {
		t.Fatalf("自身会话忙时 shared 任务应排队: %s", task.Status)
	}
	a.BotTurnFailed(2, 52, "上游超时")
	if task.Status != BotTaskRunning {
		t.Fatalf("自身会话失败收尾应派排队 shared 任务: %s", task.Status)
	}
}

// 停止收尾:普通停止清队列不排空、工具标失败、注入确认;摘要
// 停止不丢排队且照常排空。两条都经 TurnFinalizer 单点定义。
func TestTurnFinalizerStoppedVariants(t *testing.T) {
	a, s := lifecycleApp(t)
	a.Engine = &compactEngine{}
	a.ActiveID = s.ID
	a.sendText(s, "修托盘退出残留", nil)
	turn := s.Messages[len(s.Messages)-1]
	turn.Tools = []*ToolCall{{ID: "t1", Name: "run_shell", State: ToolRunning}}
	_ = a.TakePreamble(s.ID)
	seedQueued(a, s, "排队消息")
	if !a.StopTurn() {
		t.Fatal("应停掉当前轮")
	}
	if turn.Streaming || turn.Failed || !strings.Contains(turn.Text, "已停止生成") {
		t.Fatalf("停止收尾不对: %+v", turn)
	}
	if turn.Tools[0].State != ToolFailed {
		t.Fatal("停止应把运行中工具标失败")
	}
	if len(a.queuedTexts(s)) != 0 {
		t.Fatal("普通停止应清掉排队消息")
	}
	if len(mainNoteTexts(a, s)) != 0 {
		t.Fatal("停止时已取走的注入应确认并 ack")
	}
	if turn.Report == nil {
		t.Fatal("停止也应生成汇报,不零回答")
	}
}
