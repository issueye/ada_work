package app

import (
	"strings"
	"testing"
)

// 赵云评审 9:压缩后任务图不丢节点——Compact.Original 展开
// 合并,已完成节点保留、下游依赖不悬空、未声明 U 标号与
// 轮次标号不漂移;through 指向被压缩的旧轮也能合并。
func TestSessionTaskGraphAfterCompact(t *testing.T) {
	turn1 := &Message{ID: 11, Role: RoleAssistant, Tools: []*ToolCall{
		{Name: "subagent", State: ToolDone, Args: `{"description":"调研","taskId":"T1"}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"没声明"}`},
	}}
	turn2 := &Message{ID: 22, Role: RoleAssistant, Streaming: true, Tools: []*ToolCall{
		{Name: "subagent", State: ToolRunning, Args: `{"description":"汇合","taskId":"T2","dependsOn":["T1"]}`},
		{Name: "subagent", State: ToolDone, Args: `{"description":"也未声明"}`},
	}}
	before := &Session{ID: 1, Messages: []*Message{
		{ID: 10, Role: RoleUser, Text: "做"}, turn1,
		{ID: 21, Role: RoleUser, Text: "继续"}, turn2,
	}}
	want := SessionTaskGraph(before)
	// 压缩后:[摘要卡(Original=turn1 一段), turn2]。
	card := &Message{ID: 30, Role: RoleAssistant, Text: "摘要",
		Compact: &CompactInfo{State: CompactDone, Original: []*Message{
			{ID: 10, Role: RoleUser, Text: "做"}, turn1,
		}}}
	after := &Session{ID: 1, Messages: []*Message{card, {ID: 21, Role: RoleUser, Text: "继续"}, turn2}}
	got := SessionTaskGraph(after)
	if len(got) != len(want) {
		t.Fatalf("压缩后节点不应丢: before=%+v after=%+v", want, got)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].State != want[i].State ||
			got[i].TurnSeq != want[i].TurnSeq {
			t.Fatalf("压缩后节点/标号漂移: want %+v got %+v", want[i], got[i])
		}
	}
	if p := strings.Join(SessionTaskGraphProblems(after, turn2), ";"); strings.Contains(p, "未声明的 T1") {
		t.Fatalf("压缩后下游依赖不应悬空: %s", p)
	}
	// through 指向被压缩进 Original 的旧轮:只合并到该轮。
	if got := SessionTaskGraphThrough(after, turn1); len(got) != 2 {
		t.Fatalf("through 被压缩旧轮应合并 2 节点: %+v", got)
	}
}

// 赵云评审 9:已结束轮次的 running 节点回退为中断待续派,
// 不永久运行中;调度建议要求续派而非勿重复派;依赖它的
// 下游等依赖,依赖失败仍 blocked。
func TestTaskGraphInterruptedAfterTurnEnds(t *testing.T) {
	m := &Message{ID: 5, Role: RoleAssistant, Tools: []*ToolCall{
		{Name: "subagent", State: ToolRunning, Args: `{"description":"实现","taskId":"T1"}`},
		{Name: "subagent", State: ToolRunning, Args: `{"description":"汇合","taskId":"T2","dependsOn":["T1"]}`},
	}}
	nodes := TaskGraph(m)
	if nodes[0].State != "interrupted" || nodes[1].State != "waiting" {
		t.Fatalf("结束轮 running 应中断、下游等依赖: %+v", nodes)
	}
	advice := TaskGraphAdvice(nodes)
	if !strings.Contains(advice, "已中断待续派") || strings.Contains(advice, "运行中勿重复派") {
		t.Fatalf("建议应要求续派而非等待: %s", advice)
	}
	if lines := strings.Join(TaskGraphLines(nodes), "\n"); !strings.Contains(lines, "已中断待续派") {
		t.Fatalf("图行应明示中断: %s", lines)
	}
	s := &Session{Messages: []*Message{m}}
	if p := strings.Join(SessionTaskGraphProblems(s, m), ";"); !strings.Contains(p, "中断待续派") {
		t.Fatalf("中断应进本轮风险: %s", p)
	}
	// 同一工具卡在生成中仍是 running。
	m.Streaming = true
	if nodes := TaskGraph(m); nodes[0].State != "running" {
		t.Fatalf("生成中应 running: %+v", nodes)
	}
}

// 赵云评审 9:预算注入带轮次——目标轮已结束、下一轮正在
// 生成时,迟到注入拒绝,不串到下一轮,过程行也不挂错轮。
func TestInsertContextForTurnNoCrossTurn(t *testing.T) {
	eng := &budgetEngine{}
	old := &Message{ID: 3, Role: RoleAssistant}
	next := &Message{ID: 5, Role: RoleAssistant, Streaming: true}
	s := &Session{ID: 7, BotID: 1, Messages: []*Message{old, {ID: 4, Role: RoleUser}, next}}
	a := &App{Bots: []*Bot{{ID: 1, Name: "b", TurnTokenBudget: 1000}},
		Sessions: []*Session{s}, Engine: eng}
	if err := a.InsertContextForTurn(7, 3, "【预算100%】迟到", "预算", "budget:7:3:100:1000"); err == nil {
		t.Fatal("已结束轮次注入应拒绝")
	}
	if len(eng.texts) != 0 || len(next.Parts) != 0 {
		t.Fatalf("迟到注入不应串到下一轮: inject=%v parts=%+v", eng.texts, next.Parts)
	}
	// 目标轮仍 streaming 但其后已有新 assistant 轮:同样拒绝。
	old.Streaming = true
	if err := a.InsertContextForTurn(7, 3, "x", "预算", "budget:7:3:80:1000"); err == nil {
		t.Fatal("非最新轮注入应拒绝")
	}
	// 当前轮注入正常,过程行挂本轮。
	if err := a.InsertContextForTurn(7, 5, "【预算80%】提示", "预算", "budget:7:5:80:1000"); err != nil {
		t.Fatal(err)
	}
	if len(eng.texts) != 1 || len(next.Parts) != 1 || next.Parts[0].Text != "预算" {
		t.Fatalf("当前轮注入应落本轮: inject=%v parts=%+v", eng.texts, next.Parts)
	}
}
