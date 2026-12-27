package app

// 赵云静态评审高 severity 2-5 回归:brief_amend supersede 继承
// Kind 自证、子目录名注入验证命令、非验证命令伪造宿主验证、
// 验证折叠去重成无验证记录。逐项守住修复口径。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shellTool(cmd string, state ToolState) *ToolCall {
	return &ToolCall{Name: "run_shell", State: state,
		Args: `{"command":` + shellCmdJSON(cmd) + `}`, Result: "out"}
}

func shellCmdJSON(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func writeTool(path string) *ToolCall {
	return &ToolCall{Name: "edit_file", State: ToolDone,
		Args: `{"path":"` + path + `","old":"x","new":"y"}`}
}

// 2: supersede 任意类别都降 custom,新文案不能靠汇报段落/无关
// 验证/改动自证完成;recordBriefAmendment 重放同口径。
func TestBriefAmendSupersedeDowngradesKind(t *testing.T) {
	for _, tc := range []struct{ section, id string }{
		{"acceptance", "A3"},  // disclosure
		{"acceptance", "A2"},  // validation
		{"deliverable", "D1"}, // change
		{"deliverable", "D2"}, // validation
	} {
		b := newTaskBrief("修托盘退出")
		rec, err := applyBriefAmendment(b, BriefAmendment{
			Section: tc.section, Text: "随便写点什么就算完成",
			Supersedes: tc.id, Reason: "改口径", RunID: 7,
		})
		if err != nil {
			t.Fatalf("supersede %s 应成功: %v", tc.id, err)
		}
		it := b.briefItemByID(rec.ID)
		if it == nil || it.Kind != BriefItemCustom {
			t.Fatalf("supersede %s 新条目应降 custom: %+v", tc.id, it)
		}
		// 有改动+验证通过+结论,新条目仍未核对(无 plan 证据)。
		m := &Message{ID: 7, ExecMode: ExecModeRobot, Text: "做完了，结论在此。", Brief: b,
			Tools: []*ToolCall{writeTool("a.go"), shellTool("go test ./...", ToolDone)}}
		r := buildExecReport(nil, m, "")
		for _, ck := range r.Checks {
			if ck.ID == rec.ID && ck.Done {
				t.Fatalf("supersede %s 新条目不应自证完成: %+v", tc.id, ck)
			}
		}
	}
	// conclusion 类同样降 custom。
	b := newTaskBrief("分析一下为什么慢")
	if b.Deliverables[0].Kind != BriefItemConclusion {
		t.Fatalf("前置: D1 应为 conclusion: %+v", b.Deliverables)
	}
	rec, err := applyBriefAmendment(b, BriefAmendment{
		Section: "deliverable", Text: "随便答一句", Supersedes: "D1",
		Reason: "改口径", RunID: 7,
	})
	if err != nil || b.briefItemByID(rec.ID).Kind != BriefItemCustom {
		t.Fatalf("conclusion supersede 应降 custom: rec=%+v err=%v", rec, err)
	}
	// 重放路径不复活继承类别。
	b2 := newTaskBrief("修托盘退出")
	recordBriefAmendment(b2, BriefAmendment{
		ID: "A4", Section: "acceptance", Text: "随便写点什么",
		Supersedes: "A3", Reason: "改口径", RunID: 7,
	})
	if it := b2.briefItemByID("A4"); it == nil || it.Kind != BriefItemCustom {
		t.Fatalf("重放 supersede 应降 custom: %+v", it)
	}
	// 降 custom 后带 plan 证据+宿主验证佐证仍可核对完成。
	now := time.Now()
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "跑受影响包验证", Status: "completed",
			Evidence: "go test ./... 通过", BriefRefs: []string{"A4"},
			UpdatedAt: now},
	}}}
	b3 := newTaskBrief("修托盘退出")
	if _, err := applyBriefAmendment(b3, BriefAmendment{
		Section: "acceptance", Text: "受影响包测试通过", Supersedes: "A2",
		Reason: "收窄范围", RunID: 7,
	}); err != nil {
		t.Fatal(err)
	}
	m := &Message{ID: 7, At: now.Add(-time.Minute), ExecMode: ExecModeRobot,
		Text: "做完了。", Brief: b3,
		Tools: []*ToolCall{writeTool("a.go"), shellTool("go test ./...", ToolDone)}}
	r := buildExecReport(s, m, "")
	found := false
	for _, ck := range r.Checks {
		if ck.ID == "A4" {
			found = true
			if !ck.Done {
				t.Fatalf("plan 证据+宿主验证应核对完成: %+v", ck)
			}
		}
	}
	if !found {
		t.Fatalf("缺 A4 核对行: %+v", r.Checks)
	}
}

// 3: 子目录名注入——空格/& 名引用后是字面量,换行/展开字符名
// 不发现命令,preamble 不被注入行。
func TestValidationDirNameInjection(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Skipf("本机文件系统不允许目录名 %q: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(p, "go.mod"), []byte("module x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("my mod & evil")
	mk("bad\nname")
	mk("$(evil)")
	mk("100%PATH%")
	got := DiscoverValidationCommands(dir)
	for _, c := range got {
		line := c.Line()
		if strings.Contains(line, "\n") || strings.Contains(line, "$(evil)") ||
			strings.Contains(line, "%PATH%") {
			t.Fatalf("危险目录名不应进命令: %q", line)
		}
	}
	joined := ""
	for _, c := range got {
		joined += c.Line() + ";"
	}
	if !strings.Contains(joined, `cd "my mod & evil" && go test ./...`) {
		t.Fatalf("含空格/& 的目录名应双引号引用: %q", joined)
	}
	pre := validationPreamble(dir)
	if strings.Contains(pre, "bad\nname") || strings.Contains(pre, "$(evil)") {
		t.Fatalf("preamble 不应被目录名注入: %q", pre)
	}
	// 引用的 cd 前缀模块识别仍对得上。
	if mod := validationModule(shellTool(`cd "my mod & evil" && go test ./...`, ToolDone)); mod != "my mod & evil" {
		t.Fatalf("引用 cd 模块识别不对: %q", mod)
	}
}

// 4a: 识别——子串伪造不算验证,结构化真命令算,掩盖退出码
// 完成不算通过。
func TestValidationRecognitionStructured(t *testing.T) {
	notValidation := []string{
		`echo "go test ./..."`,
		`echo go test`,
		"npm run deploy",
		"npm run start",
		"npm run test:watch",
		"git commit -m 'go test passed'",
		"# go test ./...",
		"cat go_test.go",
		"ls && echo pytest",
	}
	for _, cmd := range notValidation {
		if isValidationTool(shellTool(cmd, ToolDone)) {
			t.Fatalf("不应识别为验证: %s", cmd)
		}
	}
	// 参数其它字段/Details 含验证词不算命令。
	c := &ToolCall{Name: "run_shell", State: ToolDone,
		Args: `{"command":"echo hi","note":"go test"}`, Details: "go test"}
	if isValidationTool(c) {
		t.Fatal("非 command 字段的验证词不应算验证")
	}
	isValidation := []string{
		"go test ./...",
		"cd ada_chat && go vet ./...",
		`cd "my mod" && go test ./...`,
		"npm run test",
		"npm run lint:check",
		"npm --prefix web run build",
		"python -m pytest -q",
		"cargo test",
		"make test",
		"GOFLAGS=-count=1 go test ./...",
		"go test ./... 2>&1",
		"go vet ./... && go test ./...",
	}
	for _, cmd := range isValidation {
		vc, ok := classifyValidation(shellTool(cmd, ToolDone))
		if !ok || !vc.TrustedPass {
			t.Fatalf("应识别为可信验证: %s -> %+v ok=%v", cmd, vc, ok)
		}
	}
	masked := []string{
		"go test ./... || true",
		"go test ./...; echo done",
		"go test ./... | tail -5",
		"go test ./... || echo failed",
	}
	for _, cmd := range masked {
		vc, ok := classifyValidation(shellTool(cmd, ToolDone))
		if !ok || vc.TrustedPass {
			t.Fatalf("掩盖退出码不应可信通过: %s -> %+v ok=%v", cmd, vc, ok)
		}
	}
}

// 4b: 结局语义——异类/异模块/掩盖通过不清失败,写入前/异模块
// 通过不抑制无验证提醒。
func TestValidationOutcomeSemantics(t *testing.T) {
	msg := func(tools ...*ToolCall) *Message {
		return &Message{ExecMode: ExecModeRobot, Text: "做完了。", Tools: tools}
	}
	// 异类通过不清失败:vet 失败后 test 通过,失败仍在。
	out := turnValidationOutcomes(msg(
		shellTool("go vet ./...", ToolFailed),
		shellTool("go test ./...", ToolDone),
	))
	if len(out.Failed) != 1 || len(out.Passed) != 1 {
		t.Fatalf("异类通过不应清失败: %+v", out)
	}
	// 同类重跑通过清失败。
	out = turnValidationOutcomes(msg(
		shellTool("go vet ./...", ToolFailed),
		shellTool("go vet ./...", ToolDone),
	))
	if len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("同类重跑通过应清失败: %+v", out)
	}
	// || true 完成不清失败、不记通过。
	out = turnValidationOutcomes(msg(
		shellTool("go test ./...", ToolFailed),
		shellTool("go test ./... || true", ToolDone),
	))
	if len(out.Failed) != 1 || len(out.Passed) != 0 || len(out.Untrusted) != 1 {
		t.Fatalf("掩盖通过不应清失败: %+v", out)
	}
	// 写入前通过不覆盖写入:无验证风险仍报。
	r := buildExecReport(nil, msg(
		shellTool("go test ./...", ToolDone),
		writeTool("a.go"),
	), "")
	if !strings.Contains(strings.Join(r.Risks, "\n"), "无验证记录") {
		t.Fatalf("写入前验证不应抑制无验证风险: %v", r.Risks)
	}
	// 异模块通过不覆盖本模块写入。
	r = buildExecReport(nil, msg(
		writeTool("ada_go/a.go"),
		shellTool("cd ada_chat && go test ./...", ToolDone),
	), "")
	if !strings.Contains(strings.Join(r.Risks, "\n"), "无验证记录") {
		t.Fatalf("异模块通过不应抑制无验证风险: %v", r.Risks)
	}
	// 同模块写入后通过覆盖:无风险。
	r = buildExecReport(nil, msg(
		writeTool("ada_go/a.go"),
		shellTool("cd ada_go && go test ./...", ToolDone),
	), "")
	if strings.Contains(strings.Join(r.Risks, "\n"), "无验证记录") {
		t.Fatalf("同模块验证后不应报无验证: %v", r.Risks)
	}
	// npm run deploy + echo 伪造不抑制提醒(AGENT 轻核对同口径)。
	a := &App{}
	m := agentMsg(writeCard("a.go"),
		shellCard("npm run deploy", ToolDone),
		&ToolCall{Name: "run_shell", State: ToolDone,
			Args: `{"command":"echo \"go test\""}`})
	if got := a.AgentTurnCheck(nil, m); got == nil ||
		!strings.Contains(got.Summary, "有写入无验证") {
		t.Fatalf("伪造验证不应抑制轻核对: %+v", got)
	}
	// || true 不抑制提醒且明示掩盖。
	m = agentMsg(writeCard("a.go"), shellCard("go test ./... || true", ToolDone))
	got := a.AgentTurnCheck(nil, m)
	if got == nil || !strings.Contains(strings.Join(got.Lines, "\n"), "退出码被掩盖") {
		t.Fatalf("掩盖退出码应明示: %+v", got)
	}
}

// 5: 折叠去重不把有验证变无验证,失败不被风险抑制吞掉。
func TestValidationFoldDedupKeepsFacts(t *testing.T) {
	// 验证行与结论同源:去重后仍报通过,不报无验证记录。
	r := &ExecReport{
		Conclusion: "go test ./... 通过，改动完成。",
		Changes:    []string{"a.go"},
		Validation: []string{"run_shell go test ./...（通过）：ok"},
		Checks: []BriefCheck{{ID: "A2", Text: "相关测试/vet 通过", Done: true,
			State: "done", Evidence: "run_shell go test ./...（通过）：ok"}},
	}
	summary, tone, lines, shown := ValidationFold(r, &Message{})
	if !shown || strings.Contains(summary, "无验证记录") || tone == ReportToneAmber ||
		len(lines) == 0 {
		t.Fatalf("同源去重不应变无验证: %q tone=%d lines=%v", summary, tone, lines)
	}
	// 验证失败行与结论同源:折叠报失败,风险行不被抑制吞掉
	// (折叠已报失败时风险可去重,但二者至少一处明示失败)。
	r = &ExecReport{
		Conclusion: "go test ./... 失败，还没修好。",
		Changes:    []string{"a.go"},
		Validation: []string{"run_shell go test ./...（失败）：FAIL"},
		Risks:      []string{"验证失败：run_shell go test ./...（失败）：FAIL"},
	}
	summary, tone, lines, shown = ValidationFold(r, &Message{})
	if !shown || tone != ReportToneError || !strings.Contains(summary, "验证失败") ||
		len(lines) == 0 {
		t.Fatalf("失败折叠应明示: %q tone=%d lines=%v", summary, tone, lines)
	}
	// 折叠没报失败时(如旧汇报只有风险行),风险行保留。
	r2 := &ExecReport{
		Conclusion: "改动完成。",
		Changes:    []string{"a.go"},
		Risks:      []string{"验证失败：go test FAIL"},
	}
	riskLines := ReportRiskLines(r2, &Message{})
	if !strings.Contains(strings.Join(riskLines, "\n"), "验证失败") {
		t.Fatalf("折叠未报失败时风险行不应被抑制: %v", riskLines)
	}
	// 生成侧:验证行与结论同源去重后验证段不空。
	m := &Message{ExecMode: ExecModeRobot,
		Text:  "run_shell go test ./... 通过。",
		Tools: []*ToolCall{writeTool("a.go"), shellTool("go test ./...", ToolDone)}}
	rep := buildExecReport(nil, m, "")
	if len(rep.Validation) == 0 {
		t.Fatalf("生成去重不应删空验证段: %+v", rep)
	}
	summary, _, _, _ = ValidationFold(rep, m)
	if strings.Contains(summary, "无验证记录") {
		t.Fatalf("生成后折叠不应报无验证: %q rep=%+v", summary, rep)
	}
	// 掩盖退出码折叠明示未确认,不冒充通过。
	m = &Message{ExecMode: ExecModeRobot, Text: "做完了。",
		Tools: []*ToolCall{writeTool("a.go"),
			shellTool("go test ./... || true", ToolDone)}}
	rep = buildExecReport(nil, m, "")
	summary, tone, _, _ = ValidationFold(rep, m)
	if tone != ReportToneAmber || !strings.Contains(summary, "未确认") {
		t.Fatalf("掩盖退出码折叠应琥珀未确认: %q tone=%d rep=%+v", summary, tone, rep.Validation)
	}
}
