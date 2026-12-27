package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// 设计稿状态行:2 项未核对琥珀点、读取 4 文件无写入型任务。
func TestReportFoldSummariesDesign(t *testing.T) {
	r := &app.ExecReport{
		Conclusion: "已确认上次任务状态，本轮只读工作台记录，未改任何文件。",
		Qualifier:  "未改文件",
		Todos:      []string{"GUI 实机验收", "打 tag", "按钮失效回归未修"},
		Checks: []app.BriefCheck{
			{ID: "D1", Text: "确认状态", State: "unverified", Evidence: "无关联 plan 证据，未核对"},
			{ID: "A1", Text: "不改文件", State: "unverified", Evidence: "无关联 plan 证据，未核对"},
		},
	}
	summary, tone := checksFoldSummary(r)
	if summary != "2 项未核对 · 无工具佐证" || tone != reportToneAmber {
		t.Fatalf("未核对状态行不符: %q tone=%d", summary, tone)
	}
	m := &app.Message{Report: r, Tools: []*app.ToolCall{
		{Name: "read_file", State: app.ToolDone, Args: `{"path":"plan.md"}`},
		{Name: "read_file", State: app.ToolDone, Args: `{"path":"progress.md"}`},
		{Name: "read_file", State: app.ToolDone, Args: `{"path":"deliverable.md"}`},
		{Name: "read_file", State: app.ToolDone, Args: `{"path":"notes.md"}`},
		{Name: "read_file", State: app.ToolDone, Args: `{"path":"plan.md"}`},
	}}
	summary, tone, lines, show := validationFold(r, m)
	if !show || summary != "读取 4 文件 · 无写入型任务" || tone != reportToneMuted ||
		len(lines) != 5 {
		t.Fatalf("验证状态行不符: %q tone=%d lines=%v show=%v", summary, tone, lines, show)
	}
	if got := reportQualifierText(r); got != "未改文件" {
		t.Fatalf("定性不符: %q", got)
	}
	if got := reportTodos(r); len(got) != 3 {
		t.Fatalf("待办不符: %v", got)
	}
}

// 全核对/自报验证/有写入无验证三种状态行口径:自报不冒充已验证。
func TestReportFoldSummariesStates(t *testing.T) {
	r := &app.ExecReport{Checks: []app.BriefCheck{
		{ID: "D1", Done: true, State: "done"}, {ID: "A1", Done: true, State: "done"},
	}}
	if s, tone := checksFoldSummary(r); s != "2 项全部核对" || tone != reportToneMuted {
		t.Fatalf("全核对状态行不符: %q tone=%d", s, tone)
	}
	self := &app.ExecReport{Validation: []string{
		"check_all（通过）：ok（插件自报·来源 demo，未经宿主核对）",
	}}
	if s, tone, _, show := validationFold(self, &app.Message{}); !show ||
		s != "插件自报 · 未经宿主核对" || tone != reportToneAmber {
		t.Fatalf("自报验证状态行不符: %q tone=%d", s, tone)
	}
	wrote := &app.ExecReport{Changes: []string{"tray.go"}}
	if s, tone, _, show := validationFold(wrote, &app.Message{}); !show ||
		!strings.Contains(s, "无验证记录") || tone != reportToneAmber {
		t.Fatalf("有写入无验证状态行不符: %q tone=%d", s, tone)
	}
	failed := &app.ExecReport{Validation: []string{"run_shell go test ./...（失败）：FAIL"}}
	if s, tone, _, _ := validationFold(failed, &app.Message{}); s != "1 项验证失败 · go test ./..." ||
		tone != reportToneError {
		t.Fatalf("验证失败状态行不符: %q tone=%d", s, tone)
	}
	if _, _, _, show := validationFold(&app.ExecReport{}, &app.Message{}); show {
		t.Fatal("纯答复无工具无核对应不展示验证行")
	}
}

// 用量+成本合并一行:输入/输出同源只留一份,k 记法,未配单价明示。
func TestReportUsageLineMerged(t *testing.T) {
	r := &app.ExecReport{
		Models: []string{"deepseek-flash-1214：输入 100500 · 输出 1700 · 缓存读 51255"},
		Cost:   "输入 100500 · 输出 1700 token · 缓存命中 51%（读 51255） · 未配模型单价，不估费用（供应商→模型编辑可填单价）",
	}
	got := reportUsageLine(r)
	want := "deepseek-flash-1214 · 输入 100.5k / 输出 1.7k · 缓存命中 51% · 未配单价，不估费用"
	if got != want {
		t.Fatalf("用量行不符:\n got %q\nwant %q", got, want)
	}
	if strings.Count(got, "输入") != 1 {
		t.Fatalf("输入不应重复: %q", got)
	}
	priced := &app.ExecReport{
		Models: []string{"m1：输入 2000 · 输出 500"},
		Cost:   "输入 2000 · 输出 500 token · 缓存命中 0%（读 0） · 费用约 $0.0123（按配置单价估算）",
	}
	if got := reportUsageLine(priced); !strings.Contains(got, "费用约 $0.0123") ||
		!strings.Contains(got, "输入 2k / 输出 500") {
		t.Fatalf("已配单价用量行不符: %q", got)
	}
	if got := reportUsageLine(&app.ExecReport{}); got != "" {
		t.Fatalf("无用量不应展示: %q", got)
	}
}

// 旧汇报兼容:无 qualifier/todos 时推导定性、待办退回未完成,
// 结论剥标签,同源风险/验证行渲染去重,空风险不展示。
func TestReportLegacyCompatRender(t *testing.T) {
	r := &app.ExecReport{
		Conclusion: "结论：已确认上次任务状态，未改任何文件。",
		Checks: []app.BriefCheck{
			{ID: "A1", Text: "验收", State: "unverified", Evidence: "无关联 plan 证据，未核对"},
		},
		Validation: []string{"已确认上次任务状态，未改任何文件"},
		Unfinished: []string{"契约未完成 A1：真机验收", "打 tag"},
		Risks: []string{
			"1 项契约无可追溯证据，未核对（plan 步未关联 briefRefs 或无 evidence）",
			"无", "",
		},
	}
	if got := reportConclusionText(r); got != "已确认上次任务状态，未改任何文件。" {
		t.Fatalf("旧结论应剥标签: %q", got)
	}
	if got := reportQualifierText(r); got != "未改文件" {
		t.Fatalf("旧汇报定性推导不符: %q", got)
	}
	if got := reportTodos(r); len(got) != 2 || got[0] != "真机验收" {
		t.Fatalf("旧汇报待办应退回未完成去前缀: %v", got)
	}
	if got := reportValidationLines(r); len(got) != 0 {
		t.Fatalf("与结论同源的验证行应去重: %v", got)
	}
	if got := reportRiskLines(r, &app.Message{Report: r}); len(got) != 0 {
		t.Fatalf("同源/空风险不应展示: %v", got)
	}
	changed := &app.ExecReport{Changes: []string{"a.go", "b.go"}}
	if got := reportQualifierText(changed); got != "改动 2 个文件" {
		t.Fatalf("旧汇报有改动定性不符: %q", got)
	}
}

// 批C:契约核对行呈现验收/证据对照;验收与条目文案相同不重复。
func TestBriefCheckLinesAcceptanceEvidence(t *testing.T) {
	r := &app.ExecReport{Checks: []app.BriefCheck{
		{ID: "A1", Text: "改动覆盖目标", State: "done", Done: true,
			Acceptance: "退出后无残留进程", Evidence: "plan s1「修退出」证据：go test 通过"},
		{ID: "A2", Text: "相关测试/vet 通过", State: "done", Done: true,
			Acceptance: "相关测试/vet 通过", Evidence: "go vet 通过"},
	}}
	lines := briefCheckLines(r)
	if len(lines) != 2 ||
		!strings.Contains(lines[0], "｜验收：退出后无残留进程｜证据：plan s1") ||
		strings.Contains(lines[1], "验收：") || !strings.Contains(lines[1], "｜证据：go vet 通过") {
		t.Fatalf("验收/证据对照行不符: %v", lines)
	}
}
