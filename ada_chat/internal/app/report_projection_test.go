package app

// 批 F 汇报投影：机器人轮次定性/待办/核对/验证/用量折叠行与
// 桌面同源；AGENT 异常才一条核对行、正常静默；轮次序号跳过
// 非轮次助手消息（存量收件箱无模式汇报不计数）。

import (
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

func TestTurnReportProjectionRobot(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员"}}}
	s := &Session{ID: 1, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot}
	digest := &Message{ID: 5, Role: RoleAssistant, Text: "存量无模式汇报"}
	m := &Message{
		ID: 9, Role: RoleAssistant, ExecMode: ExecModeRobot, Elapsed: 65 * time.Second,
		Report: &ExecReport{
			Qualifier: "改动 2 个文件", Conclusion: "已修复登录问题。",
			Todos: []string{"真机复测"},
			Checks: []BriefCheck{
				{ID: "D1", Text: "修登录", Done: true, State: "done", Evidence: "go test 通过"},
				{ID: "D2", Text: "补文档", State: "unverified"},
			},
			Changes:    []string{"a.go", "b.go"},
			Validation: []string{"run_shell go test ./...（通过）：ok"},
			Models:     []string{"model-x：输入 12000 · 输出 3000"},
			Cost:       "输入 12000 · 输出 3000 token · 缓存命中 50% · 未配单价",
		},
	}
	s.Messages = []*Message{
		{ID: 1, Role: RoleUser, Text: "修登录"},
		{ID: 2, Role: RoleAssistant, ExecMode: ExecModeRobot, Report: &ExecReport{Conclusion: "第一轮"}},
		digest,
		{ID: 6, Role: RoleUser, Text: "继续"},
		m,
	}
	p := a.TurnReportProjection(s, m)
	if p == nil {
		t.Fatal("机器人轮次应有投影")
	}
	if p.Turn != 1 {
		t.Fatalf("轮次序号应跳过存量无模式汇报消息: %d", p.Turn)
	}
	if p.Qualifier != "改动 2 个文件" || p.ElapsedMs != 65000 ||
		len(p.Todos) != 1 || p.Todos[0] != "真机复测" {
		t.Fatalf("定性/用时/待办不符: %+v", p)
	}
	if len(p.Folds) != 2 || p.Folds[0].Title != "契约核对" ||
		p.Folds[0].Tone != control.ReportToneAmber ||
		!strings.Contains(p.Folds[0].Summary, "1 项未核对") ||
		len(p.Folds[0].Lines) != 2 {
		t.Fatalf("契约核对折叠行不符: %+v", p.Folds)
	}
	if p.Folds[1].Title != "验证" || p.Folds[1].Tone != control.ReportToneMuted ||
		!strings.Contains(p.Folds[1].Summary, "通过") {
		t.Fatalf("验证折叠行不符: %+v", p.Folds[1])
	}
	if !strings.Contains(p.Usage, "model-x") || !strings.Contains(p.Usage, "12k") ||
		!strings.Contains(p.Usage, "未配单价") {
		t.Fatalf("用量一行不符: %q", p.Usage)
	}
	// 会话级投影按轮次升序、无汇报轮次不占位。
	all := a.SessionReportProjections(s)
	if len(all) != 2 || all[0].Turn != 0 || all[1].Turn != 1 {
		t.Fatalf("会话投影不符: %+v", all)
	}
	// 生成中/无汇报不下发，不伪造。
	m.Streaming = true
	if a.TurnReportProjection(s, m) != nil {
		t.Fatal("生成中不应下发投影")
	}
}

func TestTurnReportProjectionAgentCheck(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员"}}}
	s := &Session{ID: 1, BotID: 1, Kind: SessionKindSide, ExecMode: ExecModeAgent}
	normal := &Message{ID: 2, Role: RoleAssistant, ExecMode: ExecModeAgent, Text: "答复"}
	s.Messages = []*Message{{ID: 1, Role: RoleUser, Text: "问"}, normal}
	if p := a.TurnReportProjection(s, normal); p != nil {
		t.Fatalf("AGENT 正常轮次应静默: %+v", p)
	}
	// 有写入无验证 → 一条核对折叠行（与桌面轻核对同判定）。
	anomaly := &Message{
		ID: 4, Role: RoleAssistant, ExecMode: ExecModeAgent, Text: "改完了",
		Tools: []*ToolCall{{ID: "t1", Name: "write_file", State: ToolDone,
			Args: `{"path":"a.go","content":"x"}`}},
	}
	s.Messages = append(s.Messages, &Message{ID: 3, Role: RoleUser, Text: "改"}, anomaly)
	p := a.TurnReportProjection(s, anomaly)
	if p == nil || len(p.Folds) != 1 || p.Folds[0].Title != "核对" ||
		p.Folds[0].Tone != control.ReportToneAmber ||
		!strings.Contains(p.Folds[0].Summary, "有写入无验证") || p.Turn != 1 {
		t.Fatalf("AGENT 异常核对投影不符: %+v", p)
	}
}
