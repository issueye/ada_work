package app

import (
	"strings"
	"testing"
)

// 批 4:第三方工具声明 write/validation tag 后进汇报改动/验证段,
// 不再靠写死工具名+关键词猜;未声明不猜,声明为准(声明了 tag 的
// 工具即使名字像内置写入/验证工具也不按名字进段)。
func TestExecReportToolTags(t *testing.T) {
	m := &Message{ExecMode: ExecModeRobot, Text: "做完了。", Tools: []*ToolCall{
		{Name: "acme_apply", Tags: []string{"write"}, Args: `{"path":"src/acme.go"}`, State: ToolDone},
		{Name: "acme_verify", Tags: []string{"validation"}, Args: `{"command":"acme verify --all"}`, State: ToolDone, Result: "all green"},
		// 未声明的第三方工具:名字带 test 也不猜进验证段。
		{Name: "acme_test_thing", Args: `{"path":"src/other.go"}`, State: ToolDone},
		// 声明为准:声明 validation 的 edit_* 不进改动段。
		{Name: "edit_check", Tags: []string{"validation"}, Args: `{"path":"src/nope.go"}`, State: ToolFailed, Result: "boom"},
	}}
	r := buildExecReport(nil, m, "")
	if !strings.Contains(strings.Join(r.Changes, "\n"), "src/acme.go") {
		t.Fatalf("声明 write 的第三方工具应进改动段: %+v", r.Changes)
	}
	if strings.Contains(strings.Join(r.Changes, "\n"), "nope.go") ||
		strings.Contains(strings.Join(r.Changes, "\n"), "other.go") {
		t.Fatalf("声明为准/未声明不猜,改动段不应含 nope/other: %+v", r.Changes)
	}
	joined := strings.Join(r.Validation, "\n")
	if !strings.Contains(joined, "acme_verify") || strings.Contains(joined, "acme_test_thing") {
		t.Fatalf("声明 validation 应进验证段、未声明不猜: %+v", r.Validation)
	}
	// 自报验证标来源:未声明来源明示,不冒充宿主核对。
	if !strings.Contains(joined, "插件自报") || !strings.Contains(joined, "未经宿主核对") {
		t.Fatalf("自报验证应标来源: %+v", r.Validation)
	}
	// 最后一次验证失败(edit_check)应进风险,不被先前通过掩盖。
	if !strings.Contains(strings.Join(r.Risks, "\n"), "验证失败") {
		t.Fatalf("声明 validation 的失败应进风险: %+v", r.Risks)
	}
	// 内置默认兜底仍在:未声明 tag 的 edit_file/run_shell 照旧。
	m2 := &Message{ExecMode: ExecModeRobot, Text: "好。", Tools: []*ToolCall{
		{Name: "edit_file", Args: `{"path":"a.go"}`, State: ToolDone},
		{Name: "run_shell", Args: `{"command":"go test ./..."}`, State: ToolDone, Result: "ok"},
	}}
	r2 := buildExecReport(nil, m2, "")
	if len(r2.Changes) == 0 || len(r2.Validation) == 0 {
		t.Fatalf("内置默认名单兜底失效: %+v", r2)
	}
}

// 批 4:契约核对认结构化 Kind 不认文案——改措辞的条目照常核对,
// 文案含「测试」但 Kind=custom 的条目不靠子串冒充验证完成;
// 旧数据无 Kind 时按精确模板推导。
func TestCheckBriefKindNotText(t *testing.T) {
	brief := &TaskBrief{Goal: "x", Deliverables: []BriefItem{
		{ID: "D1", Text: "把改动写到磁盘上(新措辞)", Kind: BriefItemChange},
		{ID: "D2", Text: "跑一遍检查(新措辞)", Kind: BriefItemValidation},
	}, Acceptance: []BriefItem{
		{ID: "A1", Text: "测试覆盖要够", Kind: BriefItemCustom},
		{ID: "A2", Text: "相关测试/vet 通过"}, // 旧数据:精确模板推导 validation
	}}
	m := &Message{ExecMode: ExecModeRobot, Text: "好。", Brief: brief, Tools: []*ToolCall{
		{Name: "acme_apply", Tags: []string{"write"}, Args: `{"path":"a.go"}`, State: ToolDone},
		{Name: "acme_verify", Tags: []string{"validation"}, State: ToolDone, Result: "ok"},
	}}
	r := buildExecReport(nil, m, "")
	byID := map[string]BriefCheck{}
	for _, ck := range r.Checks {
		byID[ck.ID] = ck
	}
	// D1 改动客观完成;D2/A2 验证条目只有插件自报 validation,
	// 不单独判完成(评审修复),且无验证风险不被自报抑制。
	if !byID["D1"].Done {
		t.Fatalf("Kind 判定应完成 D1: %+v", r.Checks)
	}
	if byID["D2"].Done || byID["A2"].Done {
		t.Fatalf("自报 validation 不应判验证条目完成: %+v", r.Checks)
	}
	if !strings.Contains(strings.Join(r.Risks, "\n"), "无验证记录") {
		t.Fatalf("自报验证不应抑制无验证风险: %+v", r.Risks)
	}
	if byID["A1"].Done {
		t.Fatalf("custom 条目不应靠文案子串冒充完成: %+v", byID["A1"])
	}
	// 宿主观察验证(内置 shell 已知命令)通过后 D2/A2 才完成。
	m.Tools = append(m.Tools, &ToolCall{Name: "run_shell",
		Args: `{"command":"go test ./..."}`, State: ToolDone, Result: "ok"})
	r = buildExecReport(nil, m, "")
	byID = map[string]BriefCheck{}
	for _, ck := range r.Checks {
		byID[ck.ID] = ck
	}
	if !byID["D2"].Done || !byID["A2"].Done {
		t.Fatalf("宿主观察验证通过应完成 D2/A2: %+v", r.Checks)
	}
	// newTaskBrief 模板条目都带 Kind。
	for _, it := range newTaskBrief("修托盘退出并跑测试").items() {
		if it.Kind == "" {
			t.Fatalf("模板条目缺 Kind: %+v", it)
		}
	}
}

// 批 4:subagent 阶段结论优先读结构化 Details,文本标记只兜底旧记录。
func TestSubagentStageConclusionStructuredFirst(t *testing.T) {
	structured := &ToolCall{Name: "subagent", State: ToolFailed,
		Result:  "[error] explore · 120 步\n【阶段结论】旧文本标记结论 (ELIMIT: x)",
		Details: `{"subagent":{"childSessionId":"c1","stageConclusion":"结构化结论:已确认根因","limited":true}}`}
	if got := subagentStageConclusion(structured); got != "结构化结论:已确认根因" {
		t.Fatalf("应优先结构化阶段结论,得到 %q", got)
	}
	legacy := &ToolCall{Name: "subagent", State: ToolFailed,
		Result: "[error] explore · 120 步\n【阶段结论】旧记录结论"}
	if got := subagentStageConclusion(legacy); got != "旧记录结论" {
		t.Fatalf("旧记录应走文本清洗兜底,得到 %q", got)
	}
}
