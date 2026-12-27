package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverValidationCommands(t *testing.T) {
	dir := t.TempDir()
	if got := DiscoverValidationCommands(dir); len(got) != 0 {
		t.Fatalf("空目录不应发现命令: %v", got)
	}
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "package.json"),
		[]byte(`{"scripts":{"test":"vitest","deploy":"rm -rf /","lint":"eslint ."}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\techo hi\ntest:\n\tgo test ./...\n"), 0o644)
	got := DiscoverValidationCommands(dir)
	var cmds []string
	for _, c := range got {
		cmds = append(cmds, c.Command)
		if strings.Contains(c.Command, "rm") || strings.Contains(c.Command, "deploy") {
			t.Fatalf("仓库脚本内容不得注入命令: %v", cmds)
		}
	}
	joined := strings.Join(cmds, ";")
	for _, want := range []string{"go vet ./...", "go test ./...", "npm run lint", "npm run test", "make test"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺 %q: %v", want, cmds)
		}
	}
	pre := validationPreamble(dir)
	if !strings.Contains(pre, "go test ./...") || !strings.Contains(pre, "observation") {
		t.Fatalf("preamble 应带命令与失败修复要求: %s", pre)
	}
	if p := validationPreamble(t.TempDir()); !strings.Contains(p, "无验证记录") {
		t.Fatalf("无命令时应要求明示: %s", p)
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

// 多模块发现(批 B):根+一层子目录,命令带工作目录;隐藏目录与
// node_modules 不扫,二层子目录不扫;preamble 带 cd 形式。
func TestDiscoverValidationCommandsMultiModule(t *testing.T) {
	dir := t.TempDir()
	mk := func(rel, name, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("ada_chat", "go.mod", "module chat\n")
	mk("ada_go", "go.mod", "module go\n")
	mk("web", "package.json", `{"scripts":{"check":"tsc","test":"vitest"}}`)
	mk(".hidden", "go.mod", "module hidden\n")
	mk("node_modules/pkg", "package.json", `{"scripts":{"test":"x"}}`)
	mk("ada_chat/nested", "go.mod", "module nested\n")

	got := DiscoverValidationCommands(dir)
	var lines []string
	byDir := map[string][]string{}
	for _, c := range got {
		lines = append(lines, c.Line())
		byDir[c.Dir] = append(byDir[c.Dir], c.Command)
		if strings.Contains(c.Line(), "hidden") || strings.Contains(c.Line(), "node_modules") ||
			strings.Contains(c.Line(), "nested") {
			t.Fatalf("不应扫隐藏/node_modules/二层目录: %v", lines)
		}
	}
	if len(byDir["ada_chat"]) != 2 || len(byDir["ada_go"]) != 2 {
		t.Fatalf("每 Go 模块应有 vet+test: %v", byDir)
	}
	// web 只认固定脚本名:test 进,check 不进发现(识别侧另认 npm run *)。
	if len(byDir["web"]) != 1 || byDir["web"][0] != "npm run test" {
		t.Fatalf("web 模块命令不对: %v", byDir["web"])
	}
	joined := strings.Join(lines, ";")
	for _, want := range []string{`cd "ada_chat" && go test ./...`, `cd "ada_go" && go vet ./...`, `cd "web" && npm run test`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("命令应带工作目录,缺 %q: %v", want, lines)
		}
	}
	pre := validationPreamble(dir)
	if !strings.Contains(pre, `cd "ada_chat" && go test ./...`) || !strings.Contains(pre, "各模块结局分别汇报") {
		t.Fatalf("preamble 应带多模块命令与分模块口径: %s", pre)
	}
	// 根模块命令不带 cd。
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module root\n"), 0o644)
	for _, c := range DiscoverValidationCommands(dir) {
		if c.Dir == "" && strings.HasPrefix(c.Line(), "cd ") {
			t.Fatalf("根模块不应带 cd: %q", c.Line())
		}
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
