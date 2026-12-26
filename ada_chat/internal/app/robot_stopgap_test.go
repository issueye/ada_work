package app

import (
	"strings"
	"testing"
	"time"
)

// 网关(移动端)轮次 preamble 与桌面同口径:契约/验证/待注入都在,
// 发送失败回滚注入标记,待注入上下文放回下一轮。
func TestGatewayTurnPreambleAlignedAndRollback(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	main.ExecMode = ExecModeRobot
	main.PendingContext = []string{"【旁聊结论带回】用方案 B"}
	turn := a.BeginGatewayTurn(main.ID, "修托盘退出残留")
	if turn <= 0 {
		t.Fatal("网关轮次应建好")
	}
	for _, want := range []string{"机器人模式", "任务契约", "验证闭环", "方案 B"} {
		if !strings.Contains(main.PendingPreamble, want) {
			t.Fatalf("网关 preamble 缺 %q: %s", want, main.PendingPreamble)
		}
	}
	if pre := a.TakePreamble(main.ID); pre == "" || len(main.PendingContext) != 0 {
		t.Fatal("TakePreamble 应取走 preamble 并暂存待注入")
	}
	a.BotTurnFailed(1, turn, "移动端请求失败: 连接断")
	if len(main.PendingContext) != 1 || !strings.Contains(main.PendingContext[0], "方案 B") {
		t.Fatalf("发送失败待注入应放回: %+v", main.PendingContext)
	}
}

// 注入标记只在发送成功后落:暂存哈希确认前不算已注入,失败清暂存。
func TestInjectionMarkOnlyAfterSendSuccess(t *testing.T) {
	a := &App{memStaged: map[int]string{7: "hash1"}}
	s := &Session{ID: 7, PendingPreamble: "pre", PendingContext: []string{"结论"}}
	// 没取走就确认(停止太快):不落标记,待注入保留。
	a.confirmInjection(s)
	if _, ok := a.memInjected[7]; ok {
		t.Fatal("preamble 未取走不应落记忆注入标记")
	}
	if len(s.PendingContext) != 1 {
		t.Fatal("未取走的待注入应保留")
	}
	// 取走后成功:落标记,待注入丢弃。
	a.memStaged[7] = "hash1"
	a.TakePreamble(7)
	// TakePreamble 按 SessionByID 找会话,这里直接模拟取走状态。
	s.preambleTaken = true
	s.PendingContextTaken = s.PendingContext
	s.PendingContext = nil
	a.confirmInjection(s)
	if a.memInjected[7] != "hash1" || len(s.PendingContextTaken) != 0 {
		t.Fatalf("发送成功应落标记并丢弃待注入: injected=%v taken=%v", a.memInjected, s.PendingContextTaken)
	}
	// 取走后失败:清暂存,待注入放回。
	a.memStaged[7] = "hash2"
	s.preambleTaken = true
	s.PendingContextTaken = []string{"结论2"}
	a.rollbackInjection(s)
	if _, ok := a.memStaged[7]; ok || len(s.PendingContext) != 1 {
		t.Fatalf("发送失败应清暂存并放回待注入: staged=%v pending=%v", a.memStaged, s.PendingContext)
	}
}

// checkBrief:上一轮 plan 步不冒充本轮证据;evidence 无工具佐证
// 未核对;验证最后失败优先于 plan 自报,修复重跑通过才算完成。
func TestCheckBriefTurnPlanEvidenceAndValidationPriority(t *testing.T) {
	now := time.Now()
	brief := newTaskBrief("修托盘退出残留")
	// 上一轮完成步(旧时间戳)关联 A1/D1,本轮无工具:不应完成。
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "旧步", Status: "completed", Evidence: "go test 通过",
			BriefRefs: []string{"A1", "D1", "A2"}, UpdatedAt: now.Add(-time.Hour)},
	}}}
	m := &Message{Brief: brief, At: now, Text: "好了。"}
	r := buildExecReport(s, m, "")
	for _, ck := range r.Checks {
		if (ck.ID == "A1" || ck.ID == "D1" || ck.ID == "A2") && ck.Done {
			t.Fatalf("上一轮 plan 步不应核对本轮 %s: %+v", ck.ID, ck)
		}
	}
	// 本轮步 evidence 声称真机验过,无工具佐证:未核对不冒充。
	s.Todo.Steps = []TodoStep{
		{Content: "真机验", Status: "completed", Evidence: "真机实测通过",
			BriefRefs: []string{"A1"}, UpdatedAt: now},
	}
	r = buildExecReport(s, m, "")
	for _, ck := range r.Checks {
		if ck.ID == "A1" && (ck.Done || ck.State != "unverified") {
			t.Fatalf("无佐证 evidence 应未核对: %+v", ck)
		}
	}
	// 验证先过后挂:A2 未完成,即使 plan 步自报完成。
	s.Todo.Steps = []TodoStep{
		{Content: "跑验证", Status: "completed", Evidence: "go test 通过",
			BriefRefs: []string{"A2"}, UpdatedAt: now},
	}
	m.Tools = []*ToolCall{
		{Name: "run_shell", Args: `{"command":"go test ./..."}`, State: ToolDone, Result: "ok"},
		{Name: "run_shell", Args: `{"command":"go vet ./..."}`, State: ToolFailed, Result: "vet fail"},
	}
	r = buildExecReport(s, m, "")
	for _, ck := range r.Checks {
		if ck.ID == "A2" && (ck.Done || ck.State != "unfinished") {
			t.Fatalf("最后验证失败应优先: %+v", ck)
		}
	}
	if !strings.Contains(strings.Join(r.Risks, "\n"), "验证失败") {
		t.Fatalf("验证失败应进风险: %v", r.Risks)
	}
	// 修复重跑通过:A2 完成,风险不再报验证失败。
	m.Tools = append(m.Tools, &ToolCall{
		Name: "run_shell", Args: `{"command":"go vet ./..."}`, State: ToolDone, Result: "ok"})
	r = buildExecReport(s, m, "")
	for _, ck := range r.Checks {
		if ck.ID == "A2" && !ck.Done {
			t.Fatalf("重跑通过应完成: %+v", ck)
		}
	}
	if strings.Contains(strings.Join(r.Risks, "\n"), "验证失败") {
		t.Fatalf("重跑通过不应再报验证失败风险: %v", r.Risks)
	}
}

// 用量按轮快照+双计修正:总量含子任务,模型汇总主段扣子任务,
// 费用分段估算;收尾后迟到用量不改冻结快照。
func TestUsageSnapshotNoDoubleCount(t *testing.T) {
	a := &App{}
	a.Prefs.Providers = []Provider{{ID: "p", Models: []ModelSpec{
		{ID: "m1", PriceInputPerM: 1, PriceOutputPerM: 2, PriceCacheReadPerM: 0.1},
		{ID: "fast", PriceInputPerM: 2, PriceOutputPerM: 4},
	}}}
	m := &Message{Usage: &Usage{Model: "m1", InputTokens: 150, OutputTokens: 15, CacheRead: 80},
		Tools: []*ToolCall{{Name: "subagent", State: ToolDone,
			Details: `{"subagent":{"model":"fast","role":"Executor","usage":{"inputTokens":50,"outputTokens":5}}}`}}}
	lines := strings.Join(reportModelUsage(nil, m), ";")
	if !strings.Contains(lines, "m1：输入 100 · 输出 10") ||
		!strings.Contains(lines, "executor · fast：输入 50 · 输出 5") {
		t.Fatalf("模型汇总不应双计且 role 应归一: %s", lines)
	}
	line := a.TurnCostLine(m)
	if !strings.Contains(line, "输入 150") || !strings.Contains(line, "$0.0002") {
		t.Fatalf("分段费用估算不符: %s", line)
	}
	// 快照冻结:收尾后迟到的用量只更新会话最近用量,不改本轮。
	s := &Session{ID: 5, BotID: 1, Messages: []*Message{
		{ID: 6, Role: RoleAssistant, Streaming: true, ExecMode: ExecModeAgent}}}
	a.Bots = []*Bot{{ID: 1, Name: "b", Workspace: "/tmp"}}
	a.Sessions = []*Session{s}
	a.BotUsage(1, 6, Usage{Model: "m1", InputTokens: 100, OutputTokens: 10})
	a.BotTurnDone(1, 6, "好")
	a.BotUsage(1, 6, Usage{Model: "m1", InputTokens: 999, OutputTokens: 99})
	if s.Messages[0].Usage == nil || s.Messages[0].Usage.InputTokens != 100 {
		t.Fatalf("本轮快照应冻结: %+v", s.Messages[0].Usage)
	}
	if s.Usage.InputTokens != 999 {
		t.Fatal("会话最近用量应更新")
	}
}

// 模型名校验与 role 归一:新改的分工模型不在清单保存报错,
// 旧值未改不卡;role 大小写归一,非法明示。
func TestBotModelValidationAndRoleNormalize(t *testing.T) {
	if role, ok := NormalizeSubagentRole(" Planner "); !ok || role != "planner" {
		t.Fatalf("role 应归一: %q %v", role, ok)
	}
	if _, ok := NormalizeSubagentRole("reviewer"); ok {
		t.Fatal("非法 role 应报不合法")
	}
	a := &App{Bots: []*Bot{{ID: 1, Name: "b", Workspace: "/tmp", PlannerModel: "old-model"}}}
	a.Prefs.ActiveProvider = "p"
	a.Prefs.Providers = []Provider{{ID: "p", Models: []ModelSpec{{ID: "m1"}}}}
	patch := *a.Bots[0]
	patch.Description = "改介绍"
	if _, err := a.UpdateBot(1, patch); err != nil {
		t.Fatalf("旧分工模型未改不应卡编辑: %v", err)
	}
	patch.PlannerModel = "不存在的模型"
	if _, err := a.UpdateBot(1, patch); err == nil ||
		!strings.Contains(err.Error(), "规划/审查模型") {
		t.Fatalf("新改分工模型不在清单应报错: %v", err)
	}
	patch.PlannerModel = "m1"
	if _, err := a.UpdateBot(1, patch); err != nil {
		t.Fatalf("清单内分工模型应可保存: %v", err)
	}
	if _, err := a.newBot(Bot{Name: "x", Workspace: "/tmp", ExecutorModel: "nope"}); err == nil {
		t.Fatal("新建机器人执行模型不在清单应报错")
	}
}

// 任务会话钉 AGENT:机器人默认 robot 也不带偏;switch 模式记住。
func TestTaskSessionPinnedAgentAndCreateModeMemory(t *testing.T) {
	a := modesApp()
	a.Bots[0].DefaultExecMode = ExecModeRobot
	a.normalizeSessionKinds()
	task := a.SessionByID(30)
	if a.EffectiveExecMode(task) != ExecModeAgent || task.ExecMode != ExecModeAgent {
		t.Fatalf("任务会话应钉 AGENT: effective=%s stored=%s",
			a.EffectiveExecMode(task), task.ExecMode)
	}
	if err := a.SetCreateExecMode(ExecModeAgent); err != nil {
		t.Fatal(err)
	}
	if a.Prefs.CreateExecMode != ExecModeAgent {
		t.Fatal("switch 模式应记住")
	}
	if err := a.SetCreateExecMode("bogus"); err == nil {
		t.Fatal("非法模式应报错不静默改")
	}
	if a.Prefs.CreateExecMode != ExecModeAgent {
		t.Fatal("非法模式不应改掉已记住的选择")
	}
}
