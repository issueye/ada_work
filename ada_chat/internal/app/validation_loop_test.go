package app

import (
	"encoding/json"
	"strings"
	"testing"

	sharedvalidation "github.com/issueye/ada_go_v2/platform/validation"
)

// TestDiscoveryTemplatesHostClassified 止漂移(下沉批C):
// validation-guide 发现能发出的每条模板(platform/validation
// Templates 单一清单,根形态与 cd 子模块形态)必须被宿主
// 判定认作验证且模块归属对得上——发现发了宿主不认的命令,
// 模型跑了也判未验证。agent 侧严格分类另有同清单对账。
func TestDiscoveryTemplatesHostClassified(t *testing.T) {
	for _, tpl := range sharedvalidation.Templates {
		for _, tc := range []struct{ cmd, module string }{
			{tpl, "."},
			{sharedvalidation.Command{Command: tpl, Dir: "ada_chat"}.Line(), "ada_chat"},
		} {
			args, _ := json.Marshal(map[string]string{"command": tc.cmd})
			c := &ToolCall{Name: "run_shell", State: ToolDone,
				Args: string(args), Result: "ok"}
			if _, ok := classifyValidation(c); !ok {
				t.Errorf("发现模板不被宿主判定认作验证: %s", tc.cmd)
			}
			if got := validationModule(c); got != tc.module {
				t.Errorf("发现模板模块归属不对: %s -> %q, want %q", tc.cmd, got, tc.module)
			}
		}
	}
}

func TestReportWritesWithoutValidationRisk(t *testing.T) {
	m := &Message{ExecMode: ExecModeRobot, Text: "改完了。",
		Tools: []*ToolCall{{Name: "edit_file", State: ToolDone,
			Args: `{"path":"a.go","old":"x","new":"y"}`}}}
	r := buildExecReport(nil, m, "")
	found := false
	for _, risk := range r.Risks {
		if strings.Contains(risk, "无验证记录") {
			found = true
		}
	}
	if !found {
		t.Fatalf("有写入无验证应明示风险: %+v", r)
	}
	m.Tools = append(m.Tools, &ToolCall{Name: "run_shell", State: ToolDone,
		Args: `{"command":"go test ./..."}`, Result: "ok"})
	r = buildExecReport(nil, m, "")
	for _, risk := range r.Risks {
		if strings.Contains(risk, "无验证记录") {
			t.Fatalf("有验证不应再报无验证: %+v", r.Risks)
		}
	}
	if len(r.Validation) == 0 || !strings.Contains(r.Validation[0], "go test") {
		t.Fatalf("验证段应引用真实命令: %+v", r.Validation)
	}
}

// 识别认验证脚本白名单(批 B+评审修复):check/build 算验证,
// deploy 等运行/发布脚本不算(见 review_high_fixes_test)。
func TestValidationRecognizesNpmRunAnyScript(t *testing.T) {
	for _, cmd := range []string{"npm run check", "cd web && npm run build", "npm --prefix web run lint"} {
		c := &ToolCall{Name: "run_shell", State: ToolDone,
			Args: `{"command":"` + cmd + `"}`, Result: "ok"}
		if !isValidationTool(c) {
			t.Fatalf("应识别为验证: %s", cmd)
		}
	}
	if got := validationModule(&ToolCall{Name: "run_shell",
		Args: `{"command":"cd web && npm run build"}`}); got != "web" {
		t.Fatalf("cd 前缀模块不对: %q", got)
	}
	if got := validationModule(&ToolCall{Name: "run_shell",
		Args: `{"command":"npm --prefix web run lint"}`}); got != "web" {
		t.Fatalf("--prefix 模块不对: %q", got)
	}
	if got := validationModule(&ToolCall{Name: "run_shell",
		Args: `{"command":"go test ./...","cwd":"ada_go"}`}); got != "ada_go" {
		t.Fatalf("cwd 参数模块不对: %q", got)
	}
	if got := validationModule(&ToolCall{Name: "run_shell",
		Args: `{"command":"go test ./..."}`}); got != "." {
		t.Fatalf("无目录应归根模块: %q", got)
	}
}

// 验证结局按模块记录(批 B):一模块失败不被另一模块通过覆盖;
// 同模块重跑通过清本模块失败;契约验证条目据此判定。
func TestValidationOutcomePerModule(t *testing.T) {
	brief := &TaskBrief{Goal: "多模块改动", Kind: "change",
		Deliverables: []BriefItem{{ID: "D2", Text: "验证结果（真实命令与结果）", Kind: BriefItemValidation}}}
	shell := func(cmd string, state ToolState) *ToolCall {
		return &ToolCall{Name: "run_shell", State: state,
			Args: `{"command":"` + cmd + `"}`, Result: "out"}
	}
	// ada_go 失败后 ada_chat 通过:失败不被覆盖,契约未完成+风险明示。
	m := &Message{ExecMode: ExecModeRobot, Text: "改完了。", Brief: brief,
		Tools: []*ToolCall{
			{Name: "edit_file", State: ToolDone, Args: `{"path":"ada_go/a.go","old":"x","new":"y"}`},
			shell("cd ada_go && go test ./...", ToolFailed),
			shell("cd ada_chat && go test ./...", ToolDone),
		}}
	r := buildExecReport(nil, m, "")
	if len(r.Checks) != 1 || r.Checks[0].State != "unfinished" ||
		!strings.Contains(r.Checks[0].Evidence, "ada_go") {
		t.Fatalf("一模块失败不应被另一模块通过覆盖: %+v", r.Checks)
	}
	found := false
	for _, risk := range r.Risks {
		if strings.Contains(risk, "验证失败") && strings.Contains(risk, "ada_go") {
			found = true
		}
	}
	if !found {
		t.Fatalf("风险应明示失败模块: %v", r.Risks)
	}
	// 同模块重跑通过:清本模块失败,契约完成,证据带两模块。
	m.Tools = append(m.Tools, shell("cd ada_go && go test ./...", ToolDone))
	r = buildExecReport(nil, m, "")
	if len(r.Checks) != 1 || !r.Checks[0].Done ||
		!strings.Contains(r.Checks[0].Evidence, "ada_go") ||
		!strings.Contains(r.Checks[0].Evidence, "ada_chat") {
		t.Fatalf("同模块重跑通过应清失败且证据分模块: %+v", r.Checks)
	}
	for _, risk := range r.Risks {
		if strings.Contains(risk, "验证失败") {
			t.Fatalf("全模块通过后不应留验证失败风险: %v", r.Risks)
		}
	}
	// 根模块通过同样不清子模块失败。
	m2 := &Message{ExecMode: ExecModeRobot, Text: "改完了。", Brief: brief,
		Tools: []*ToolCall{
			shell("cd web && npm run build", ToolFailed),
			shell("go test ./...", ToolDone),
		}}
	r = buildExecReport(nil, m2, "")
	if len(r.Checks) != 1 || r.Checks[0].State != "unfinished" {
		t.Fatalf("根模块通过不应清子模块失败: %+v", r.Checks)
	}
}
