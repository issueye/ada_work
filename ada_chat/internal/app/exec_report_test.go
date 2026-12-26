package app

import (
	"strings"
	"testing"
	"time"
)

// 静默轮次:发送当刻有 ack,收尾有结构化报告;详细轮次不生成。
func TestQuietTurnAckAndReport(t *testing.T) {
	a := modesApp()
	a.normalizeSessionKinds()
	main := a.MainSession(1)
	main.ExecMode = ExecModeQuiet
	a.ActiveID = main.ID
	a.Draft = "修托盘退出"
	a.Send() // 无引擎:当场失败收尾,仍应有 ack+报告
	last := main.Messages[len(main.Messages)-1]
	if last.ExecMode != ExecModeQuiet || !strings.Contains(last.Ack, "收到") {
		t.Fatalf("静默应即时应答: %+v", last)
	}
	if last.Report == nil || len(last.Report.Unfinished) == 0 {
		t.Fatalf("静默失败也应有报告: %+v", last.Report)
	}
	if !strings.Contains(main.PendingPreamble, "静默执行") {
		t.Fatal("静默收尾要求应进 preamble")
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
