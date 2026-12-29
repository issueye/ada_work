package app

// 赵云复核残余批3 回归:降级警告 dismiss 不可绕、文本层
// 异步假成功(apply 队列/BotStarting 初始化失败)入口恢复、
// 抽屉互斥真运行判定与同步报错/超时收尾、二次压缩与分支
// 克隆保任务图节点。

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 1:「知道了」只摘横幅,警告转存——继续文本仍带先核对现状
// 且不再给关闭按钮;手动下一轮 preamble 同样带警告,真完成
// 后才清。
func TestDismissDegradedWarningNotBypassable(t *testing.T) {
	a, s, m := continueTestApp(t)
	eng := &captureEngine{}
	a.Engine = eng
	a.DismissContinue(10, 3)
	if m.Recovery != nil || m.ContinueWarning == "" {
		t.Fatalf("dismiss 应摘横幅转存警告: recovery=%+v warning=%q", m.Recovery, m.ContinueWarning)
	}
	plan := a.ContinuePlanFor(s, m)
	if !plan.Degraded || plan.DismissLabel != "" ||
		!strings.Contains(plan.Text, "先核对现状") ||
		!strings.Contains(plan.Detail, "先核对现状") {
		t.Fatalf("dismiss 后继续仍须带核对且不可再关: %+v", plan)
	}
	// 再 dismiss 空操作,警告不被第二次绕过。
	a.DismissContinue(10, 3)
	if m.ContinueWarning == "" {
		t.Fatal("警告不应被重复 dismiss 清掉")
	}
	// 手动普通继续:preamble 带先核对现状。
	if err := a.sendText(s, "继续", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.PendingPreamble, "先核对现状") {
		t.Fatalf("手动下一轮 preamble 应带降级警告: %q", s.PendingPreamble)
	}
	newTurn := s.Messages[len(s.Messages)-1].ID
	a.BotTurnDone(1, newTurn, "已核对并完成")
	if m.ContinueWarning != "" {
		t.Fatal("一轮真完成后警告应清除")
	}
}

// 1b:可恢复提示点「不恢复」同样转存警告,普通继续带核对。
func TestDismissRecoverableWarningNotBypassable(t *testing.T) {
	a, s, m := continueTestApp(t)
	a.Engine = &captureEngine{}
	m.Recovery = &RunRecovery{State: "recoverable", UnknownWrite: true}
	a.DismissContinue(10, 3)
	plan := a.ContinuePlanFor(s, m)
	if !plan.Degraded || !strings.Contains(plan.Text, "先核对现状") ||
		!strings.Contains(plan.Reason, "不恢复") {
		t.Fatalf("不恢复后继续应带核对警告: %+v", plan)
	}
}

// 2a:真实窗口异步 apply 下同步派发失败回滚立即生效,失败轮
// 不留下来 supersede 旧入口。
func TestExecuteContinueDispatchFailAsyncApply(t *testing.T) {
	a, s, m := continueTestApp(t)
	a.Engine = &failSendEngine{}
	var queued []func()
	a.SetDispatch(func(fn func()) { queued = append(queued, fn) })
	if err := a.ExecuteContinue(10, 3); err == nil {
		t.Fatal("派发失败应明示返回")
	}
	if len(s.Messages) != 1 || m.Recovery == nil || m.ContinueConsumed {
		t.Fatalf("异步 apply 下回滚应立即生效: msgs=%d recovery=%+v consumed=%v",
			len(s.Messages), m.Recovery, m.ContinueConsumed)
	}
	for _, fn := range queued {
		fn()
	}
	if len(s.Messages) != 1 {
		t.Fatalf("迟到 apply 不应复活失败轮: msgs=%d", len(s.Messages))
	}
	if plan := a.ContinuePlanFor(s, m); !plan.Degraded || plan.Label == "" {
		t.Fatalf("入口应保留可重试: %+v", plan)
	}
}

// 2b:BotStarting 异步初始化失败在摘提示消费之后才报——
// 入口恢复、失败轮回滚;重试有真进展后才确认消费。
func TestExecuteContinueAsyncInitFailRestoresEntry(t *testing.T) {
	a, s, m := continueTestApp(t)
	eng := &captureEngine{}
	a.Engine = eng
	a.Bots[0].State = BotStarting
	if err := a.ExecuteContinue(10, 3); err != nil {
		t.Fatal(err)
	}
	if m.Recovery != nil || !m.ContinueConsumed || len(s.Messages) != 3 {
		t.Fatalf("派发后应先摘提示防重复点击: msgs=%d", len(s.Messages))
	}
	newTurn := s.Messages[2].ID
	a.BotTurnFailed(1, newTurn, "RPC 尚未就绪: 进程已退出")
	if len(s.Messages) != 1 || m.Recovery == nil || m.ContinueConsumed {
		t.Fatalf("异步初始化失败应恢复入口并回滚失败轮: msgs=%d recovery=%+v consumed=%v",
			len(s.Messages), m.Recovery, m.ContinueConsumed)
	}
	if plan := a.ContinuePlanFor(s, m); !plan.Degraded || plan.Label == "" {
		t.Fatalf("恢复后入口应可重试: %+v", plan)
	}
	// 修复后重试:首个增量确认消费,之后失败不再恢复旧入口。
	a.Bots[0].State = BotRunning
	if err := a.ExecuteContinue(10, 3); err != nil {
		t.Fatal(err)
	}
	newTurn = s.Messages[len(s.Messages)-1].ID
	a.BotDelta(1, newTurn, "已核对现状,继续")
	if len(a.pendingContinue) != 0 || m.Recovery != nil || !m.ContinueConsumed {
		t.Fatal("真进展应确认消费入口")
	}
	a.BotTurnFailed(1, newTurn, "模型失败")
	if m.Recovery != nil || !m.ContinueConsumed {
		t.Fatal("确认后失败不应恢复旧入口")
	}
}

// 2c:断点恢复异步初始化失败同样恢复 checkpoint 入口,
// recovered 事件等真进展才落。
func TestRecoverRunAsyncInitFailRestoresCheckpoint(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	_, s, turn := runTestApp(t)
	a2 := New()
	s2 := a2.SessionByID(s.ID)
	m2 := s2.Messages[1]
	a2.Engine = &captureEngine{}
	if err := a2.RecoverRun(s.ID, turn); err != nil {
		t.Fatal(err)
	}
	if m2.Recovery != nil || !m2.ContinueConsumed {
		t.Fatal("派发后应先摘提示防重复点击")
	}
	if st, _ := a2.RunStateFor(s.ID, turn); st.Status == RunRecovered {
		t.Fatal("真进展前不应落 recovered 事件")
	}
	newTurn := s2.Messages[len(s2.Messages)-1].ID
	a2.BotTurnFailed(1, newTurn, "RPC 尚未就绪: 进程已退出")
	if m2.Recovery == nil || m2.ContinueConsumed {
		t.Fatalf("异步失败应恢复 checkpoint 入口: %+v consumed=%v", m2.Recovery, m2.ContinueConsumed)
	}
	if plan := a2.ContinuePlanFor(s2, m2); plan.Kind != ContinueRecover {
		t.Fatalf("恢复后应仍可一键恢复: %+v", plan)
	}
	// 重试并有真进展:确认消费,recovered 事件落盘。
	if err := a2.RecoverRun(s.ID, turn); err != nil {
		t.Fatal(err)
	}
	newTurn = s2.Messages[len(s2.Messages)-1].ID
	a2.BotDelta(1, newTurn, "从断点继续")
	if st, _ := a2.RunStateFor(s.ID, turn); st.Status != RunRecovered {
		t.Fatalf("真进展后应落 recovered: %+v", st)
	}
	if m2.Recovery != nil || !m2.ContinueConsumed {
		t.Fatal("确认后入口应消费")
	}
}

type syncFailSubagentEngine struct{ fakeSubagentEngine }

func (e *syncFailSubagentEngine) ContinueSubagent(*Bot, string, string, func(string, error)) error {
	return errors.New("进程还没有运行")
}

type silentSubagentEngine struct{ fakeSubagentEngine }

func (e *silentSubagentEngine) ContinueSubagent(*Bot, string, string, func(string, error)) error {
	return nil // 永不回调
}

func drawerCardApp(eng BotEngine) (*App, *Session, *Message, *ToolCall) {
	card := &ToolCall{ID: "tool-1", Name: "subagent", State: ToolFailed,
		Args:    `{"agent":"explore","description":"安全护栏","taskId":"T1"}`,
		Result:  "[error] explore",
		Details: `{"subagent":{"childSessionId":"child-9","status":"error","transcript":[]}}`}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Report: &ExecReport{Unfinished: []string{"子任务未完成"}},
		Tools:  []*ToolCall{card}}
	s := &Session{ID: 7, BotID: 1, ExecMode: ExecModeRobot, Messages: []*Message{m}}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员"}}, Sessions: []*Session{s}}
	return a, s, m, card
}

// 3a:引擎同步报错无回调——卡片回滚不永久 running,继续不挡。
func TestDrawerSyncErrorRollsBackCard(t *testing.T) {
	a, s, m, card := drawerCardApp(&syncFailSubagentEngine{})
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查"); err == nil {
		t.Fatal("同步报错应明示返回")
	}
	if card.State != ToolFailed || card.LiveSubagent ||
		strings.Contains(card.Details, "继续查") {
		t.Fatalf("同步报错应回滚卡片: state=%v live=%v details=%s", card.State, card.LiveSubagent, card.Details)
	}
	if plan := a.ContinuePlanFor(s, m); plan.Kind == ContinueBlocked {
		t.Fatalf("同步报错后继续不应被挡: %+v", plan)
	}
}

// 3b:无回调超时收尾——卡片转 failed 可再发,不永久 running。
func TestDrawerNoCallbackTimeoutFinalizes(t *testing.T) {
	old := subagentContinueTimeout
	subagentContinueTimeout = 200 * time.Millisecond
	defer func() { subagentContinueTimeout = old }()
	a, _, _, card := drawerCardApp(&silentSubagentEngine{})
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查"); err != nil {
		t.Fatal(err)
	}
	if card.State != ToolRunning || !card.LiveSubagent {
		t.Fatalf("续聊中应真运行: state=%v live=%v", card.State, card.LiveSubagent)
	}
	deadline := time.Now().Add(5 * time.Second)
	for (card.State == ToolRunning || !strings.Contains(card.Details, "超时")) &&
		time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if card.State != ToolFailed || card.LiveSubagent ||
		!strings.Contains(card.Details, "超时") {
		t.Fatalf("无回调超时应收尾 failed: state=%v live=%v details=%s", card.State, card.LiveSubagent, card.Details)
	}
}

// 3c:永久 running 残留(重启后)抽屉可再发;真运行任务图认
// running 勿重复派,不误判 interrupted 建议续派致并发。
func TestDrawerStaleRunningAndGraphLive(t *testing.T) {
	a, s, m, card := drawerCardApp(&fakeSubagentEngine{})
	card.State = ToolRunning // 落盘残留,无 LiveSubagent
	if nodes := SessionTaskGraph(s); len(nodes) != 1 || nodes[0].State != "interrupted" {
		t.Fatalf("残留 running 应判中断: %+v", nodes)
	}
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查"); err != nil {
		t.Fatalf("残留 running 不应永久拒绝续聊: %v", err)
	}
	// 真运行:任务图 running + 建议勿重复派。
	card.State, card.LiveSubagent = ToolRunning, true
	nodes := SessionTaskGraph(s)
	if len(nodes) != 1 || nodes[0].State != "running" {
		t.Fatalf("抽屉真运行应判 running: %+v", nodes)
	}
	if advice := TaskGraphAdvice(nodes); !strings.Contains(advice, "运行中勿重复派") ||
		strings.Contains(advice, "已中断待续派") {
		t.Fatalf("真运行建议应勿重复派: %s", advice)
	}
	m.Report.Unfinished = []string{"子任务未完成"}
	// 批 4 互斥整删：续聊真运行不挡主轮继续入口，并发靠
	// per-child 串行队列+消费时寻址。
	if plan := a.ContinuePlanFor(s, m); plan.Kind == ContinueBlocked || plan.Label == "" {
		t.Fatalf("真运行不应挡主轮继续: %+v", plan)
	}
}

func graphTurn(id int, taskID, depends string) *Message {
	args := `{"description":"节点` + taskID + `","taskId":"` + taskID + `"`
	if depends != "" {
		args += `,"dependsOn":["` + depends + `"]`
	}
	args += `}`
	return &Message{ID: id, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Tools: []*ToolCall{{ID: "tool-" + taskID, Name: "subagent",
			State: ToolDone, Args: args,
			Details: `{"subagent":{"childSessionId":"child-` + taskID + `","status":"ok"}}`}}}
}

// 4:二次压缩剥旧 Original 后任务图节点不丢;分支克隆剥
// Original 同样保节点。
func TestSecondCompactAndBranchKeepGraphNodes(t *testing.T) {
	a := New()
	a.Bots = []*Bot{{ID: 1, Name: "程序员", State: BotRunning}}
	a.nextID = 100
	oldCard := &Message{ID: 10, Role: RoleAssistant, Text: "此前摘要",
		Compact: &CompactInfo{State: CompactDone,
			Original: []*Message{graphTurn(1, "T1", ""), graphTurn(2, "T2", "T1")}}}
	kept := []*Message{
		{ID: 11, Role: RoleUser, Text: "继续"},
		graphTurn(12, "T3", "T2"),
	}
	s := &Session{ID: 7, BotID: 1, ExecMode: ExecModeRobot,
		Messages: append([]*Message{oldCard}, kept...)}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	if nodes := SessionTaskGraph(s); len(nodes) != 3 {
		t.Fatalf("压缩前应 3 节点: %+v", nodes)
	}
	// 分支克隆:Original 剥掉,骨架保 T1/T2,顶层保 T3。
	ns, err := a.BranchSession(7)
	if err != nil {
		t.Fatal(err)
	}
	if nodes := SessionTaskGraph(ns); len(nodes) != 3 {
		t.Fatalf("分支克隆后节点不应丢: %+v", nodes)
	}
	for _, msg := range ns.Messages {
		if msg.Compact != nil && len(msg.Compact.Original) > 0 {
			t.Fatal("分支不应带来源 Original")
		}
	}
	// 二次压缩:旧卡进新快照且 Original 被剥,图仍 3 节点。
	summary := &Message{ID: 20, Role: RoleAssistant, Text: "新摘要",
		Compact: &CompactInfo{State: CompactRunning,
			OlderIDs: []int{10, 11}, KeptIDs: []int{12}}}
	s.Messages = append(s.Messages, summary)
	if !a.applyCompact(s, summary) {
		t.Fatal("二次压缩应成功")
	}
	if len(oldCard.Compact.Original) != 0 || len(oldCard.Compact.GraphSkeleton) == 0 {
		t.Fatalf("旧卡应剥原文留骨架: original=%d skeleton=%d",
			len(oldCard.Compact.Original), len(oldCard.Compact.GraphSkeleton))
	}
	nodes := SessionTaskGraph(s)
	if len(nodes) != 3 || nodes[0].ID != "T1" || nodes[2].ID != "T3" {
		t.Fatalf("二次压缩后节点不应丢: %+v", nodes)
	}
	if p := strings.Join(SessionTaskGraphProblems(s, nil), ";"); strings.Contains(p, "未声明") {
		t.Fatalf("二次压缩后依赖不应悬空: %s", p)
	}
}
