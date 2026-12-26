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
