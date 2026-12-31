package app

// 批 D 统一继续：解析器自动选层（断点恢复 > 继续未完成 >
// 失败子会话续派 > 不可恢复降级明示），执行分发与草稿保护，
// 弹窗续聊成功后重建汇报。

import (
	"path/filepath"
	"strings"
	"testing"
)

func failedSubagentCard(id, label string) *ToolCall {
	return &ToolCall{Name: "subagent", State: ToolFailed,
		Args:    `{"agent":"explore","description":"` + label + `"}`,
		Details: `{"subagent":{"childSessionId":"` + id + `","status":"error"}}`}
}

func TestContinuePlanPriority(t *testing.T) {
	a := &App{}
	// 1. 可恢复断点压过未完成与失败子任务。
	m := &Message{ID: 3, ExecMode: ExecModeRobot,
		Recovery: &RunRecovery{State: "recoverable", PlanDone: 1, PlanTotal: 2, WritesDone: 1},
		Report:   &ExecReport{Unfinished: []string{"写修复"}},
		Tools:    []*ToolCall{failedSubagentCard("child-1", "安全护栏")}}
	plan := a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueRecover || plan.Label != "一键恢复" || plan.DismissLabel != "不恢复" ||
		!strings.Contains(plan.Detail, "计划 1/2") ||
		!strings.Contains(plan.Detail, "1 笔写入已完成，恢复时跳过不重复") {
		t.Fatalf("断点恢复应优先: %+v", plan)
	}
	// 2. 无断点时继续未完成，失败子任务续派并进文本与副文案。
	m.Recovery = nil
	plan = a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueUnfinished || plan.Label != "继续未完成" ||
		!strings.Contains(plan.Text, "childSessionId=child-1") ||
		!strings.Contains(plan.Detail, "新开一轮") ||
		!strings.Contains(plan.Detail, "失败子任务续派同一子会话") || plan.Degraded {
		t.Fatalf("应选继续未完成: %+v", plan)
	}
	// 3. 无未完成只有失败子会话（AGENT 轮无汇报同口径）。
	m.Report = nil
	m.ExecMode = ExecModeAgent
	plan = a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueSubagents || plan.Label != "续派失败子任务" ||
		!strings.HasPrefix(plan.Text, "继续上一轮未完成") ||
		!strings.Contains(plan.Text, "childSessionId=child-1") ||
		!strings.Contains(plan.Detail, "续派 1 个失败子会话") {
		t.Fatalf("应选失败子会话续派: %+v", plan)
	}
	// 无 childSessionId 的失败子任务续派不了，不给假入口。
	m.Tools = []*ToolCall{{Name: "subagent", State: ToolFailed}}
	if plan := a.ContinuePlanFor(nil, m); plan.Kind != ContinueNone {
		t.Fatalf("无子会话 id 不应给续派入口: %+v", plan)
	}
	// 生成中/已完成轮次无继续入口。
	m.Tools = []*ToolCall{failedSubagentCard("child-1", "安全护栏")}
	m.Streaming = true
	if plan := a.ContinuePlanFor(nil, m); plan.Kind != ContinueNone {
		t.Fatalf("生成中不应给继续入口: %+v", plan)
	}
	m.Streaming = false
	m.Tools = nil
	if plan := a.ContinuePlanFor(nil, m); plan.Kind != ContinueNone {
		t.Fatalf("无未完成无失败子任务不应给继续入口: %+v", plan)
	}
}

func TestContinuePlanDegradedAndBlocked(t *testing.T) {
	a := &App{}
	reason := "工作目录不存在（/gone），恢复后也无法继续；会话与记录保留。"
	// 不可恢复 + 有未完成：降级继续，副文案明示原因与不跳过写入。
	m := &Message{ID: 3, ExecMode: ExecModeRobot,
		Recovery: &RunRecovery{State: "unrecoverable", Reason: reason},
		Report:   &ExecReport{Unfinished: []string{"写修复"}}}
	plan := a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueUnfinished || !plan.Degraded || plan.Reason != reason ||
		plan.DismissLabel != "知道了" ||
		!strings.Contains(plan.Detail, "断点不可恢复："+reason) ||
		!strings.Contains(plan.Detail, "降级为新开一轮") ||
		!strings.Contains(plan.Detail, "不按断点跳过已完成写入") {
		t.Fatalf("不可恢复应降级明示: %+v", plan)
	}
	// 降级警告必须进发给模型的文本（评审高 6）：不可恢复原因
	// 与先核对现状要求模型也要知道，首句仍是继续未完成
	// （inheritBrief 认首句沿用契约）。
	if !strings.HasPrefix(plan.Text, "继续上一轮未完成") ||
		!strings.Contains(plan.Text, "【断点不可恢复】"+reason) ||
		!strings.Contains(plan.Text, "不按断点跳过已完成写入") ||
		!strings.Contains(plan.Text, "先核对现状") {
		t.Fatalf("降级文本应带不可恢复原因与核对要求: %q", plan.Text)
	}
	// 不可恢复 + 只有失败子会话：同样降级续派。
	m.Report = nil
	m.Tools = []*ToolCall{failedSubagentCard("child-2", "工程化")}
	plan = a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueSubagents || !plan.Degraded ||
		!strings.Contains(plan.Detail, "降级为新开一轮") {
		t.Fatalf("不可恢复应降级续派: %+v", plan)
	}
	// 不可恢复且无降级内容：只明示原因，无主按钮。
	m.Tools = nil
	plan = a.ContinuePlanFor(nil, m)
	if plan.Kind != ContinueBlocked || plan.Label != "" || plan.Text != "" ||
		plan.DismissLabel != "知道了" ||
		!strings.Contains(plan.Detail, "本轮无法一键恢复："+reason) {
		t.Fatalf("不可恢复无降级应只明示: %+v", plan)
	}
}

func TestExecuteContinueDegradedAndDraftGuard(t *testing.T) {
	eng := &captureEngine{}
	a := New()
	a.Engine = eng
	a.Bots = []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Recovery: &RunRecovery{State: "unrecoverable", Reason: "日志损坏"},
		Report:   &ExecReport{Unfinished: []string{"写修复"}}}
	s := &Session{ID: 10, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{m}}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	a.nextID = 100
	// 草稿未清空：拒绝且不覆盖、不发送、提示不摘。
	a.Draft = "我先写点别的"
	if err := a.ExecuteContinue(10, 3); err == nil ||
		!strings.Contains(err.Error(), "草稿") {
		t.Fatalf("有草稿应拒绝继续: %v", err)
	}
	if a.Draft != "我先写点别的" || len(eng.sent) != 0 || m.Recovery == nil {
		t.Fatalf("拒绝时不应覆盖草稿/发送/摘提示: draft=%q sent=%v", a.Draft, eng.sent)
	}
	// 清空草稿后降级执行：发继续文本、摘不可恢复提示。
	a.Draft = ""
	if err := a.ExecuteContinue(10, 3); err != nil {
		t.Fatal(err)
	}
	if len(eng.sent) != 1 || !strings.Contains(eng.sent[0], "继续上一轮未完成") ||
		!strings.Contains(eng.sent[0], "写修复") {
		t.Fatalf("降级应发出继续未完成文本: %v", eng.sent)
	}
	if m.Recovery != nil {
		t.Fatal("降级执行后应摘掉不可恢复提示")
	}
}

// 弹窗续聊成功后重建汇报：子任务未完成消失、已收集结论更新、
// 插件段与成本冻结值保留；全部收敛后统一继续入口消失。
func TestContinueSubagentRebuildsReport(t *testing.T) {
	// 隔离状态文件:续聊完成条目待消费时 persist 不能写进
	// 全进程共享沙箱,否则下一个 New() 恢复出未汇报条目
	// 并 idle 开消费轮污染其会话(批 3 消费轮真开轮)。
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	eng := &fakeSubagentEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员"}}}
	a.Prefs.HomeRoot = t.TempDir()
	card := &ToolCall{ID: "tool-1", Name: "subagent", State: ToolFailed,
		Args:    `{"agent":"explore","description":"安全护栏"}`,
		Result:  "[error] explore\n【阶段结论】/healthz 未鉴权",
		Details: `{"subagent":{"childSessionId":"child-9","agent":"explore","status":"error","transcript":[]}}`}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot, Failed: true,
		Text:  "（机器人没有回答：保护机制触发）",
		Tools: []*ToolCall{card}}
	m.Report = buildExecReport(nil, m, "保护机制触发: ELIMIT")
	m.Report.Extra = []ReportSection{{PluginID: "export-tool", Title: "导出明细", Lines: []string{"共 3 个文件"}}}
	m.Report.Cost = "输入 1000 · 未配单价"
	if !strings.Contains(strings.Join(m.Report.Unfinished, "\n"), "子任务未完成") {
		t.Fatalf("重建前汇报应有子任务未完成: %+v", m.Report.Unfinished)
	}
	s := &Session{ID: 7, BotID: 1, ExecMode: ExecModeRobot, Messages: []*Message{m}}
	a.Sessions = []*Session{s}
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查 healthz"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(m.Report.Unfinished, "\n")
	if strings.Contains(joined, "子任务未完成") {
		t.Fatalf("续聊成功后汇报不应再报子任务未完成: %+v", m.Report.Unfinished)
	}
	// 原失败人话句保持同一口径，不被重建改写成泛化句。
	if !strings.Contains(joined, "子任务连续失败触发保护") {
		t.Fatalf("重建应保留原失败人话口径: %+v", m.Report.Unfinished)
	}
	if !strings.Contains(m.Report.Conclusion, "续聊结论") ||
		strings.Contains(m.Report.Conclusion, "【续聊】") {
		t.Fatalf("已收集结论应更新为续聊结论且不带机器标记: %q", m.Report.Conclusion)
	}
	if len(m.Report.Extra) != 1 || m.Report.Cost != "输入 1000 · 未配单价" {
		t.Fatalf("插件段与成本冻结值应保留: %+v", m.Report)
	}
	// 失败人话句仍在未完成里，继续入口仍是继续未完成层；
	// 汇报收敛（去掉失败句）后入口消失，不留假按钮。
	if plan := a.ContinuePlanFor(s, m); plan.Kind != ContinueUnfinished {
		t.Fatalf("仍有未完成时应继续未完成层: %+v", plan)
	}
	m.Report.Unfinished = nil
	if plan := a.ContinuePlanFor(s, m); plan.Kind != ContinueNone {
		t.Fatalf("汇报收敛后继续入口应消失: %+v", plan)
	}
}

// 旧轮次入口 superseded/consumed 后永不复活，旧目标不与
// 最新一轮矛盾重复派发。
func TestContinuePlanSuperseded(t *testing.T) {
	eng := &captureEngine{}
	a := New()
	a.Engine = eng
	a.Bots = []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Report: &ExecReport{Unfinished: []string{"写修复"}}}
	s := &Session{ID: 10, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{m}}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	a.nextID = 100
	// 后续消息出现（用户已推进新一轮）：旧入口 superseded 失效，
	// 执行同样拒绝，不按旧目标重复派发。
	s.Messages = append(s.Messages, &Message{ID: 4, Role: RoleUser, Text: "先做别的"})
	if plan := a.ContinuePlanFor(s, m); plan.Kind != ContinueNone {
		t.Fatalf("已有后续轮次旧入口应失效: %+v", plan)
	}
	if err := a.ExecuteContinue(10, 3); err == nil {
		t.Fatal("superseded 入口执行应拒绝")
	}
	if len(eng.sent) != 0 {
		t.Fatalf("superseded 不应发送: %v", eng.sent)
	}
	// consumed 标记：即使没有后续消息（s 为 nil 的旧口径）也不复活。
	s.Messages = s.Messages[:1]
	m.ContinueConsumed = true
	if plan := a.ContinuePlanFor(s, m); plan.Kind != ContinueNone {
		t.Fatalf("consumed 入口不应复活: %+v", plan)
	}
	if plan := a.ContinuePlanFor(nil, m); plan.Kind != ContinueNone {
		t.Fatalf("consumed 入口 nil 会话也不应复活: %+v", plan)
	}
}

// 卡顿修复批2 守卫:整帧预计算 superseded 标记与逐条
// ContinuePlanFor 同口径(含消费轮/无模式汇报不取代)。
func TestContinueSupersededFlagsMatchesPerMessage(t *testing.T) {
	unfinished := func(id int) *Message {
		return &Message{
			ID: id, Role: RoleAssistant, ExecMode: ExecModeRobot,
			Report: &ExecReport{Unfinished: []string{"未完成项"}},
		}
	}
	sess := &Session{ID: 1, Messages: []*Message{
		unfinished(1),
		{ID: 2, Role: RoleAssistant},                    // 无模式汇报不取代
		{ID: 3, Role: RoleAssistant, ConsumeTurn: true}, // 消费轮不取代
		unfinished(4),
		{ID: 5, Role: RoleUser, Text: "新一轮"}, // 真推进
		unfinished(6),
	}}
	a := &App{}
	flags := ContinueSupersededFlags(sess)
	if len(flags) != len(sess.Messages) {
		t.Fatalf("标记数不符: %d", len(flags))
	}
	for i, m := range sess.Messages {
		want := a.ContinuePlanFor(sess, m)
		got := a.ContinuePlanForSuperseded(sess, m, flags[i])
		if got.Kind != want.Kind || got.Label != want.Label {
			t.Fatalf("消息 %d 继续层不符: got=%+v want=%+v", m.ID, got, want)
		}
	}
	if flags[0] != true || flags[3] != true || flags[5] != false {
		t.Fatalf("superseded 标记不符: %v", flags)
	}
	if ContinueSupersededFlags(nil) != nil {
		t.Fatal("nil 会话应返回 nil")
	}
}
