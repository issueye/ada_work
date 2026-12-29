package ui

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
)

// TestSubagentProcessMappingAndCells 守任务弹窗过程纯
// 折算:transcript kind→注入/正文/思考/工具映射、状态/
// 用时/工具/产出格与用量格、费用口径、产出计数。
func TestSubagentProcessMappingAndCells(t *testing.T) {
	entries := []subagentTranscript{
		{Kind: "user", Text: "任务第一行\n任务第二行细节"},
		{Kind: "thinking", Text: "先想清楚再动手"},
		{Kind: "assistant", Text: "正文一段。"},
		{Kind: "tool", Name: "write_file", Status: "ok",
			Args: `{"path":"a.go","content":"package a"}`, Text: "已写入"},
		{Kind: "tool", Name: "edit_file", Status: "ok",
			Args: `{"path":"a.go","old":"x","new":"y"}`, Text: "已编辑"},
		{Kind: "tool", Name: "apply_patch", Status: "error",
			Args: `{"patch":"*** Add File: b.go\n+x"}`},
		{Kind: "info", Text: "（较早内容已压缩）"},
	}
	events := subagentProcessEvents(entries, nil)
	wantKinds := []int{procKindInject, procKindThink, procKindText,
		procKindTool, procKindTool, procKindTool, procKindInject}
	if len(events) != len(wantKinds) {
		t.Fatalf("事件数=%d want %d", len(events), len(wantKinds))
	}
	for i, want := range wantKinds {
		if events[i].Kind != want || events[i].Idx != i {
			t.Fatalf("事件 %d kind=%d idx=%d want kind=%d",
				i, events[i].Kind, events[i].Idx, want)
		}
	}
	if events[0].Text != "任务第一行" ||
		!strings.Contains(events[0].Detail, "任务第二行细节") {
		t.Fatalf("注入应压一行且全文可展开: %+v", events[0])
	}
	if events[1].Runes != 7 || events[1].Summary == "" {
		t.Fatalf("思考应带摘要与字数: %+v", events[1])
	}
	if events[3].Param != "a.go" ||
		!strings.Contains(events[3].Detail, "已写入") {
		t.Fatalf("工具应带主参数与结果明细: %+v", events[3])
	}
	if events[5].State != int(app.ToolFailed) {
		t.Fatalf("失败工具状态应为 ToolFailed: %+v", events[5])
	}

	v := SubagentView{
		Status: SubagentDone, Model: "m-fast",
		Elapsed: 14 * time.Second, ToolCalls: 3,
		Usage: SubagentUsage{InputTokens: 126900,
			OutputTokens: 1700, CacheRead: 119286},
	}
	meta := subagentMetaCells(v, entries)
	if meta[0].Value != "已完成" || !meta[0].HasDot ||
		meta[0].Dot != rowToneSuccess {
		t.Fatalf("状态格: %+v", meta[0])
	}
	if meta[1].Value != "14 秒" {
		t.Fatalf("用时格无思考数据不报占比: %+v", meta[1])
	}
	if meta[2].Value != "3 · 失败 1" {
		t.Fatalf("工具格: %+v", meta[2])
	}
	// write+edit 同一 a.go 去重为 1,失败的 apply_patch 不计。
	if meta[3].Value != "1 个文件" {
		t.Fatalf("产出格: %+v", meta[3])
	}
	usage := subagentUsageCells(v)
	if usage[0].Value != "m-fast" || usage[1].Value != "126.9k" ||
		usage[2].Value != "1.7k" || usage[3].Value != "94%" {
		t.Fatalf("用量 2×2: %+v", usage)
	}
	noPrice := func(string, int, int, int) (float64, bool) {
		return 0, false
	}
	if got := subagentUsageFeeNote(v, noPrice); got != "未配模型单价，不估费用" {
		t.Fatalf("未配单价费用行: %q", got)
	}
	priced := func(string, int, int, int) (float64, bool) {
		return 0.12345, true
	}
	if got := subagentUsageFeeNote(v, priced); !strings.Contains(got, "费用约 $0.1235") {
		t.Fatalf("配单价费用行: %q", got)
	}
	if got := subagentUsageFeeNote(SubagentView{}, priced); got != "暂无用量记录，不估费用" {
		t.Fatalf("无用量费用行: %q", got)
	}
}
