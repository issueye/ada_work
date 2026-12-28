package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// 设计稿场景:只读轮结论一句话(剥「结论」标签、不带第二句)、
// 待办从正文抽成条目、定性未改文件、未核对不另写同源风险。
func TestBuildExecReportDedupReadOnly(t *testing.T) {
	m := &Message{
		Brief: &TaskBrief{Goal: "打个招呼",
			Deliverables: []BriefItem{{ID: "D1", Text: "确认上次任务状态", Kind: BriefItemCustom}},
			Acceptance:   []BriefItem{{ID: "A1", Text: "不改任何文件", Kind: BriefItemCustom}}},
		Text: "结论：已确认上次任务状态：ada_kaki 在 HEAD 24ff4a6，main 与 origin 同步、工作区干净；" +
			"本轮只读工作台记录，未改任何文件。第二句细节不应再进结论段。\n\n" +
			"契约核对：D1 已确认上次任务状态，A1 未改任何文件。\n\n" +
			"待办 GUI 实机验收 · 打 tag · 按钮失效回归未修\n\n" +
			"验证：读取工作台 4 文件。",
		Tools: []*ToolCall{
			{Name: "read_file", State: ToolDone, Args: `{"path":"plan.md"}`},
			{Name: "read_file", State: ToolDone, Args: `{"path":"progress.md"}`},
			{Name: "read_file", State: ToolDone, Args: `{"path":"deliverable.md"}`},
			{Name: "read_file", State: ToolDone, Args: `{"path":"notes.md"}`},
		},
	}
	r := buildExecReport(nil, m, "")
	if strings.HasPrefix(r.Conclusion, "结论") || strings.Contains(r.Conclusion, "第二句") ||
		!strings.Contains(r.Conclusion, "未改任何文件。") {
		t.Fatalf("结论应为剥标签的一句话: %q", r.Conclusion)
	}
	if r.Qualifier != "未改文件" || len(r.Changes) != 0 {
		t.Fatalf("只读轮定性应为未改文件: %q changes=%v", r.Qualifier, r.Changes)
	}
	if len(r.Todos) != 3 || r.Todos[0] != "GUI 实机验收" || r.Todos[2] != "按钮失效回归未修" {
		t.Fatalf("待办应抽成三项: %v", r.Todos)
	}
	unverified := 0
	for _, ck := range r.Checks {
		if ck.State == "unverified" {
			unverified++
		}
	}
	if unverified != 2 {
		t.Fatalf("无工具佐证应 2 项未核对: %+v", r.Checks)
	}
	if strings.Contains(strings.Join(r.Risks, "\n"), "未核对") {
		t.Fatalf("未核对不应与契约核对同源重复进风险: %v", r.Risks)
	}
	if len(r.Unfinished) != 0 {
		t.Fatalf("未核对不应进未完成: %v", r.Unfinished)
	}
}

// 有改动轮:定性带改动文件数;plan evidence 已进契约核对时,
// 验证段只留真实命令一份,不再重复存 plan 行。
func TestBuildExecReportDedupValidationEvidence(t *testing.T) {
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "修退出链路", Status: "completed",
			Evidence: "go test ./internal/ui/ 通过", BriefRefs: []string{"A1"}},
		{Content: "真机验", Status: "blocked"},
	}}}
	m := &Message{
		Brief: &TaskBrief{Goal: "修托盘退出",
			Acceptance: []BriefItem{{ID: "A1", Text: "跑验证", Kind: BriefItemValidation}}},
		Text: "## 结论\n托盘退出残留已修复，单测全绿。后续细节略。\n\n未完成：\n- 真机验\n- 打 tag",
		Tools: []*ToolCall{
			{Name: "edit_file", State: ToolDone, Args: `{"path":"internal/ui/tray.go","old":"a","new":"b"}`},
			{Name: "run_shell", State: ToolDone, Args: `{"command":"go test ./internal/ui/ -count=1"}`, Result: "ok"},
		},
	}
	r := buildExecReport(s, m, "")
	if r.Conclusion != "托盘退出残留已修复，单测全绿。" {
		t.Fatalf("结论应剥标题取首句: %q", r.Conclusion)
	}
	if r.Qualifier != "改动 1 个文件" {
		t.Fatalf("有改动定性不符: %q", r.Qualifier)
	}
	joined := strings.Join(r.Validation, "\n")
	if !strings.Contains(joined, "run_shell go test") {
		t.Fatalf("验证段应留真实命令: %v", r.Validation)
	}
	if strings.Contains(joined, "修退出链路：") {
		t.Fatalf("plan evidence 已进契约核对,验证段不应重复: %v", r.Validation)
	}
	// 待办:正文未完成段两项与宿主未完成(真机验阻塞)去重合并。
	if len(r.Todos) != 2 || !strings.Contains(strings.Join(r.Todos, "·"), "打 tag") {
		t.Fatalf("待办应去重合并为两项: %v", r.Todos)
	}
	if len(r.Checks) != 1 || !r.Checks[0].Done {
		t.Fatalf("宿主观察验证通过应核对完成: %+v", r.Checks)
	}
}

// 旧汇报 JSON 无 qualifier/todos 字段照常解码(界面推导兜底)。
func TestExecReportLegacyJSONCompat(t *testing.T) {
	var r ExecReport
	raw := []byte(`{"conclusion":"结论：已完成。","checks":[{"id":"A1","text":"验收","state":"unverified","evidence":"无关联 plan 证据，未核对"}],"unfinished":["真机验"],"risks":["1 项契约无可追溯证据，未核对"]}`)
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.Qualifier != "" || len(r.Todos) != 0 || len(r.Checks) != 1 {
		t.Fatalf("旧汇报应兼容解码: %+v", r)
	}
}
