package app

import (
	"strings"
	"testing"
	"time"
)

// 机器人模式轮次:先回复兜底+AI 首段替换,收尾有汇报;AGENT 不生成。
func TestRobotTurnAckAndReport(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	main.ExecMode = ExecModeRobot
	a.ActiveID = main.ID
	a.Draft = "修托盘退出"
	a.Send() // 无引擎:当场失败收尾,仍应有 ack+报告
	last := main.Messages[len(main.Messages)-1]
	if last.ExecMode != ExecModeRobot || !strings.Contains(last.Ack, "收到") {
		t.Fatalf("机器人模式应有先回复兜底: %+v", last)
	}
	if last.Report == nil || len(last.Report.Unfinished) == 0 {
		t.Fatalf("机器人模式失败也应有汇报: %+v", last.Report)
	}
	if !strings.Contains(main.PendingPreamble, "机器人模式") {
		t.Fatal("机器人模式要求应进 preamble")
	}
}

func TestBuildExecReportSections(t *testing.T) {
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "改代码", Status: "completed", Evidence: "单测绿"},
		{Content: "真机验", Status: "blocked"},
	}}}
	m := &Message{Text: "已修复退出失效。\n\n细节略", Tools: []*ToolCall{
		{Name: "edit_file", Args: "tray.go", State: ToolDone},
		{Name: "run_shell", Args: "go test ./...", State: ToolDone},
	}}
	r := buildExecReport(s, m, "")
	if !strings.Contains(r.Conclusion, "已修复") || len(r.Changes) != 1 ||
		len(r.Validation) < 2 || len(r.Unfinished) != 1 {
		t.Fatalf("报告四段不符: %+v", r)
	}
	_ = time.Now
}

// AI 首段文本替换宿主兜底成为先回复;工具开始后不再改。
func TestCaptureRobotAckFromAI(t *testing.T) {
	m := &Message{ExecMode: ExecModeRobot, Ack: "宿主兜底", AckFallback: true,
		Text: "明白，我先定位托盘退出链路再修。\n\n后续正文"}
	captureRobotAck(m)
	if m.AckFallback || !strings.Contains(m.Ack, "定位托盘") {
		t.Fatalf("AI 首段应成为先回复: %+v", m)
	}
	m.Tools = []*ToolCall{{Name: "search_files"}}
	m.Text = "另一段"
	captureRobotAck(m)
	if !strings.Contains(m.Ack, "定位托盘") {
		t.Fatal("工具开始后先回复不应再变")
	}
}

// 子任务全失败/到限时汇报保底:已收集的阶段结论进结论段,
// 未完成子任务逐条明示,不零回答。
func TestBuildExecReportSubagentFailureFallback(t *testing.T) {
	m := &Message{
		Text: "（机器人没有回答：保护机制触发）",
		Tools: []*ToolCall{
			{Name: "subagent", Args: `{"agent":"explore","description":"安全护栏"}`, State: ToolFailed,
				Result: "[error] explore · 120 步\n【阶段结论】token 回落固定值,/healthz 未鉴权"},
			{Name: "subagent", Args: `{"agent":"investigate","description":"工程化"}`, State: ToolFailed,
				Result: "[error] investigate · 120 步\n【阶段结论】构建脚本无校验和"},
		},
	}
	r := buildExecReport(nil, m, "工具 subagent 连续 3 次同类失败")
	if !strings.Contains(r.Conclusion, "已收集") || !strings.Contains(r.Conclusion, "healthz") || !strings.Contains(r.Conclusion, "校验和") {
		t.Fatalf("汇报应含已收集阶段结论: %+v", r)
	}
	joined := strings.Join(r.Unfinished, "\n")
	if !strings.Contains(joined, "子任务未完成") || !strings.Contains(joined, "安全护栏") {
		t.Fatalf("未完成应明示子任务: %+v", r.Unfinished)
	}
}
