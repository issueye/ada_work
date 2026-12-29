package app

// 主轮阻塞审计回归:子代理长跑/派发失败时主轮仍可立即
// 响应新消息(时序断言),派发失败不下场指令只注入一次,
// AGENT 模式口径不变。

import (
	"os"
	"strings"
	"testing"
	"time"
)

// 子代理后台长跑(卡片仍 running)时主轮已释放:用户新
// 消息立即发出新一轮,不等子代理完成、不被计划等待挂住。
func TestMainTurnRespondsWhileSubagentLongRunning(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a, sess, m := planWaitApp(t, eng)
	a.nextID = 100
	// 派发登记:释放指令注入;主轮随即收尾(先回复已派发)。
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"tool","name":"read_file","status":"ok"}`))
	a.BotTurnDone(1, 2, "已派发子代理后台分析,计划与完成会异步回送。")
	if m.Streaming || sess.Running() {
		t.Fatal("派发后主轮应已释放会话")
	}
	if m.Tools[0].State != ToolRunning {
		t.Fatal("子代理应仍在后台运行")
	}
	a.Draft = "另一个问题:帮我看看明天的日程"
	start := time.Now()
	a.Send()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("子代理长跑时新消息响应不应被挂住: %v", elapsed)
	}
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "明天的日程") {
		t.Fatalf("新消息应立即发出新一轮: sent=%v draft=%q queue=%v", eng.sent, a.Draft, a.queuedTexts(sess))
	}
}

// 派发失败不下场:机器人主轮 subagent 工具失败注入重试/
// 换档案/明示失败指令(每卡一次);AGENT 轮不注入。
func TestDispatchFailureInjectsNoTakeoverGuidance(t *testing.T) {
	eng := &fakeSteerEngine{}
	a, _, m := planWaitApp(t, eng)
	fail := ToolEvent{ID: "call-1", Name: "subagent", Status: "error",
		Text: "未知子代理档案: executor"}
	a.BotTool(1, 2, fail)
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "派发失败·不要下场") ||
		!strings.Contains(eng.turnInjected[0], "换档案重派") ||
		!strings.Contains(eng.turnInjected[0], "不要自己下场补位") {
		t.Fatalf("派发失败应注入不下场指令: %v", eng.turnInjected)
	}
	// 失败事件重复到达不重复注入。
	a.BotTool(1, 2, fail)
	if eng.turnInjectedCount() != 1 {
		t.Fatalf("同卡失败指令只注入一次: %v", eng.turnInjected)
	}
	if !m.Streaming {
		t.Fatal("不下场指令是软注入,不停轮")
	}
	// AGENT 轮:口径不变,不注入。
	eng2 := &fakeSteerEngine{}
	a2, _, m2 := planWaitApp(t, eng2)
	m2.ExecMode = ExecModeAgent
	a2.BotTool(1, 2, fail)
	if eng2.turnInjectedCount() != 0 {
		t.Fatalf("AGENT 轮派发失败不应注入不下场指令: %v", eng2.turnInjected)
	}
}

// 计划在派发轮生成中到达:步边界注入下一步并 ack;派发轮
// 收尾后不拼假汇报、不单独开消费轮。
func TestPlanArrivingDuringDispatchTurnDigestsAfterRelease(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a, sess, _ := planWaitApp(t, eng)
	a.nextID = 100
	a.NoteAsyncSubagentProgress(1, 2, planProgress(
		`{"kind":"assistant","text":"计划:先复现,再定位根因。"}`))
	if len(eng.injected) != 1 || !strings.Contains(eng.injected[0], "先复现,再定位根因") {
		t.Fatalf("计划应步边界注入派发轮下一步: %v", eng.injected)
	}
	a.BotTurnDone(1, 2, "已派发子代理后台定位,计划已同步。")
	if len(consumeMessages(sess)) != 0 {
		t.Fatal("计划已注入消费,不应再开消费轮或拼假汇报")
	}
}

// 验证长跑不挂主轮:机器人主轮启动后台验证即注入释放
// 指令;本轮先汇报(验证未回标未完成)结束,新消息立即
// 发出,不等验证完成。
func TestBackgroundValidationDoesNotBlockMainTurn(t *testing.T) {
	old := robotTurnBackgroundAfter
	robotTurnBackgroundAfter = time.Hour
	defer func() { robotTurnBackgroundAfter = old }()
	eng := &fakeSteerEngine{}
	a, sess, m := planWaitApp(t, eng)
	a.nextID = 100
	m.Brief = newTaskBrief("修一个 bug 并验证")
	a.BotTool(1, 2, ToolEvent{ID: "bg-1", Name: "background_run", Status: "ok",
		Args: `{"command":"go vet ./... && go test ./..."}`,
		Text: "已启动后台任务 job-1\n命令: go vet ./... && go test ./..."})
	if eng.turnInjectedCount() != 1 ||
		!strings.Contains(eng.turnInjected[0], "验证已后台·释放主轮") ||
		!strings.Contains(eng.turnInjected[0], "不要用 background_wait") {
		t.Fatalf("后台验证启动应注入释放指令: %v", eng.turnInjected)
	}
	a.BotTurnDone(1, 2, "已修复,验证在后台跑,结果回送后补报。")
	if m.Report == nil || !strings.Contains(strings.Join(m.Report.Unfinished, "\n"), "验证未回") {
		t.Fatalf("汇报应标验证未回未完成: %+v", m.Report)
	}
	a.Draft = "另一个问题:帮我看看明天的日程"
	start := time.Now()
	a.Send()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("验证长跑时新消息不应被挂住: %v", elapsed)
	}
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "明天的日程") {
		t.Fatalf("新消息应立即发出: sent=%v queue=%v", eng.sent, a.queuedTexts(sess))
	}
}

// 压缩轮不插话:摘要生成中再发只排队不注入摘要轮,chip
// 明示排队;压缩完成后排队消息自动发出。
func TestSendDuringCompactQueuesNotInjects(t *testing.T) {
	eng := &fakeSteerEngine{}
	a, sess, m := planWaitApp(t, eng)
	a.nextID = 100
	m.ExecMode = ExecModeAgent
	m.Compact = &CompactInfo{State: CompactRunning}
	a.Draft = "压缩完帮我看这个"
	if d, show := a.RouteFor(); !show || d.Kind != RouteQueue ||
		!strings.Contains(d.Reason, "压缩") {
		t.Fatalf("压缩中路由应明示排队: %+v show=%v", d, show)
	}
	a.Send()
	if eng.turnInjectedCount() != 0 || len(eng.injected) != 0 {
		t.Fatalf("压缩轮不应被注入插话: turn=%v session=%v", eng.turnInjected, eng.injected)
	}
	if len(a.queuedTexts(sess)) != 1 || a.Draft != "" {
		t.Fatalf("压缩中消息应排队: queue=%v draft=%q", a.queuedTexts(sess), a.Draft)
	}
	a.BotTurnDone(1, 2, "摘要:此前讨论了前端分析。")
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "压缩完帮我看这个") {
		t.Fatalf("压缩完成后排队消息应自动发出: sent=%v queue=%v", eng.sent, a.queuedTexts(sess))
	}
}

// 落盘合并异步写:真实窗口(dispatch 已设)时 persist 只
// 标脏合并,窗口内多次调用只写一次;SaveState 同步刷盘
// 立即落盘且不被旧异步快照覆盖。
func TestPersistCoalescesAndSaveStateFlushes(t *testing.T) {
	old := persistDebounce
	persistDebounce = 30 * time.Millisecond
	defer func() { persistDebounce = old }()
	a := &App{Bots: []*Bot{{ID: 1, Name: "落盘合并标记甲"}}, ActiveID: 1, nextID: 10}
	a.SetDispatch(func(fn func()) { fn() })
	for i := 0; i < 20; i++ {
		a.persist()
	}
	// 合并窗口内还没写盘:代际未推进。
	a.persistMu.Lock()
	gen := a.persistGen
	a.persistMu.Unlock()
	if gen != 0 {
		t.Fatalf("合并窗口内不应已写盘: gen=%d", gen)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.persistMu.Lock()
		written := a.persistWritten
		a.persistMu.Unlock()
		if written == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.persistMu.Lock()
	gen, written := a.persistGen, a.persistWritten
	a.persistMu.Unlock()
	if gen != 1 || written != 1 {
		t.Fatalf("20 次 persist 应合并成一次写盘: gen=%d written=%d", gen, written)
	}
	path, err := statePath()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "落盘合并标记甲") {
		t.Fatalf("合并写盘应落最新状态: %s", raw)
	}
	// SaveState 同步刷盘:立即落新值。
	a.Bots[0].Name = "落盘合并标记乙"
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "落盘合并标记乙") {
		t.Fatalf("SaveState 应同步刷盘: %s", raw)
	}
}

// 工作台汇报文件异步写:真实窗口时 appendWorkbenchDeliverable
// 不在调用线程写 deliverable/plan,快照最终落盘且去重。
func TestWorkbenchDeliverableAsyncWrite(t *testing.T) {
	a, bot := blocksApp(t)
	s := &Session{ID: 41, BotID: bot.ID, Kind: SessionKindMain, ExecMode: ExecModeRobot}
	a.Sessions = append(a.Sessions, s)
	brief := newTaskBrief("实现异步落盘并跑测试，验收：汇报不阻塞")
	dir := a.ensureTaskWorkbench(s, brief)
	if dir == "" {
		t.Fatal("应建工作台")
	}
	a.SetDispatch(func(fn func()) { fn() })
	m := &Message{ID: 99, Role: RoleAssistant, ExecMode: ExecModeRobot, Brief: brief,
		Report: &ExecReport{Conclusion: "已完成", Checks: []BriefCheck{
			{ID: "A1", Text: "汇报不阻塞", State: "done", Evidence: "测试绿"},
		}}}
	a.appendWorkbenchDeliverable(s, m)
	a.appendWorkbenchDeliverable(s, m)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(dir + "/deliverable.md")
		if strings.Contains(string(raw), "turn:99") {
			if strings.Count(string(raw), "turn:99") != 1 {
				t.Fatalf("异步写不应重复追加: %s", raw)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("异步 deliverable 应最终落盘")
}
