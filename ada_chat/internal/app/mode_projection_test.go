package app

import (
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/bus"
)

// TestModeProjectionRobotMainWithBrief 守住机器人主会话投影:
// execMode/kind/brief 齐全,brief 限长截断且条目 id 保真。
func TestModeProjectionRobotMainWithBrief(t *testing.T) {
	long := strings.Repeat("长", 300)
	brief := &TaskBrief{
		Goal: long, Kind: "change",
		Deliverables: []BriefItem{{ID: "D1", Text: long}},
		Acceptance:   []BriefItem{{ID: "A1", Text: "测试全绿"}},
		Boundaries:   []string{"只改投影面"},
	}
	for i := 0; i < 12; i++ {
		brief.Acceptance = append(brief.Acceptance, BriefItem{ID: "Ax", Text: "条目"})
	}
	s := &Session{ID: 5, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{{ID: 100, Role: RoleAssistant, ExecMode: ExecModeRobot, Brief: brief}}}
	a := &App{Bots: []*Bot{{ID: 1}}, Sessions: []*Session{s}}

	p := a.SessionModeProjection(s)
	if p.ExecMode != ExecModeRobot || p.Kind != SessionKindMain {
		t.Fatalf("会话投影模式/类型不符: %+v", p)
	}
	if p.Brief == nil || p.Brief.Kind != "change" {
		t.Fatalf("brief 投影缺失: %+v", p.Brief)
	}
	if n := len([]rune(p.Brief.Goal)); n > 201 {
		t.Fatalf("goal 未限长: %d rune", n)
	}
	// 条目文本限长 200（与 brief_amend 上限同数，评审中 8）。
	if len(p.Brief.Deliverables) != 1 || p.Brief.Deliverables[0].ID != "D1" ||
		len([]rune(p.Brief.Deliverables[0].Text)) > 201 {
		t.Fatalf("交付条目投影不符: %+v", p.Brief.Deliverables)
	}
	// 批 G：投影条目上限与契约每段上限同为 16，修订新增不被截掉。
	if len(p.Brief.Acceptance) != 13 {
		t.Fatalf("验收条目投影不符: %d", len(p.Brief.Acceptance))
	}

	turn := a.TurnModeProjection(5, 100)
	if turn.ExecMode != ExecModeRobot || turn.Brief == nil || turn.Brief.Goal != p.Brief.Goal {
		t.Fatalf("轮次投影不符: %+v", turn)
	}
}

// TestModeProjectionAgentSideNoBrief 守住 AGENT 旁聊投影:模式/类型
// 如实,无契约 brief 为 nil 不伪造;任务会话 kind=task 且钉 agent。
func TestModeProjectionAgentSideNoBrief(t *testing.T) {
	side := &Session{ID: 6, BotID: 1, Kind: SessionKindSide, ExecMode: ExecModeAgent,
		Messages: []*Message{{ID: 101, Role: RoleAssistant, ExecMode: ExecModeAgent}}}
	task := &Session{ID: 7, BotID: 1, TaskID: 3}
	a := &App{Bots: []*Bot{{ID: 1, DefaultExecMode: ExecModeRobot}},
		Sessions: []*Session{side, task}}

	p := a.SessionModeProjection(side)
	if p.ExecMode != ExecModeAgent || p.Kind != SessionKindSide || p.Brief != nil {
		t.Fatalf("AGENT 旁聊投影不符: %+v brief=%+v", p, p.Brief)
	}
	tp := a.SessionModeProjection(task)
	if tp.Kind != SessionKindTask || tp.ExecMode != ExecModeAgent || tp.Brief != nil {
		t.Fatalf("任务会话投影不符: %+v", tp)
	}
	if got := a.TurnModeProjection(404, 1); got.ExecMode != "" || got.Brief != nil {
		t.Fatalf("不存在的会话投影应为零值: %+v", got)
	}
	if BriefInfoOf(nil) != nil {
		t.Fatal("nil 契约投影应为 nil")
	}
}

// TestBusTurnModeAttrs 守住 turn-start/turn-end attrs 带模式投影:
// 机器人轮带 briefKind 分类但不广播契约目标 briefGoal,AGENT 轮
// 只有 execMode/kind,且 where 过滤能按 execMode 分流。
func TestBusTurnModeAttrs(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	robot := &Session{ID: 5, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{{ID: 100, Role: RoleAssistant, Streaming: true,
			ExecMode: ExecModeRobot,
			Brief:    &TaskBrief{Goal: "修托盘退出", Kind: "change"}}}}
	agent := &Session{ID: 6, BotID: 1, Kind: SessionKindSide, ExecMode: ExecModeAgent,
		Messages: []*Message{{ID: 101, Role: RoleAssistant, Streaming: true, ExecMode: ExecModeAgent}}}
	a := newBusApp([]*Bot{{ID: 1, Name: "A", State: BotRunning}}, []*Session{robot, agent})

	if _, err := a.BusSubscribe(1, 5, "sys/bot/1/turn-start", bus.ModePull, 0,
		map[string]string{"execMode": "robot"}, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusSubscribe(1, 5, "sys/bot/1/turn-end", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	a.publishTurnStart(1, 5, 100)
	a.publishTurnStart(1, 6, 101) // AGENT 轮应被 where 过滤掉
	a.BotTurnDone(1, 100, "完成")
	a.BotTurnDone(1, 101, "答复")

	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	var starts, ends []map[string]string
	for _, m := range res.Messages {
		switch m.Topic {
		case "sys/bot/1/turn-start":
			starts = append(starts, m.Attrs)
		case "sys/bot/1/turn-end":
			ends = append(ends, m.Attrs)
		}
	}
	if len(starts) != 1 {
		t.Fatalf("where execMode=robot 应只收到机器人 turn-start: %+v", starts)
	}
	if starts[0]["kind"] != "main" || starts[0]["briefKind"] != "change" {
		t.Fatalf("turn-start 模式 attrs 不符: %+v", starts[0])
	}
	if _, leaked := starts[0]["briefGoal"]; leaked {
		t.Fatalf("契约目标不应进总线广播 attrs: %+v", starts[0])
	}
	if len(ends) != 2 {
		t.Fatalf("应收到两条 turn-end: %+v", ends)
	}
	bySession := map[string]map[string]string{}
	for _, e := range ends {
		bySession[e["sessionId"]] = e
	}
	if e := bySession["5"]; e["execMode"] != "robot" || e["briefKind"] != "change" {
		t.Fatalf("机器人 turn-end attrs 不符: %+v", e)
	}
	if _, leaked := bySession["5"]["briefGoal"]; leaked {
		t.Fatalf("契约目标不应进总线广播 attrs: %+v", bySession["5"])
	}
	if e := bySession["6"]; e["execMode"] != "agent" || e["kind"] != "side" ||
		e["briefKind"] != "" {
		t.Fatalf("AGENT turn-end 不应带 brief attrs: %+v", e)
	}
}
