package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 赵云复核残余批2-1:非执行参数不算验证——只打印版本/帮助、
// 只收集/列举用例、把用例全过滤掉的调用没有真跑,通过不清
// 失败、不算覆盖;真跑的同类命令照常识别。
func TestValidationNonExecutingArgs(t *testing.T) {
	nonExecuting := []string{
		"tsc --version", "tsc -v", "tsc --help", "tsc --init",
		"tsc --showConfig", "npx tsc --version",
		"eslint --version", "eslint --print-config src/a.ts",
		"jest --version", "jest --listTests", "jest -t '^$'",
		"vitest --version", "vitest list", "vitest watch",
		"pytest --collect-only", "pytest --collectonly",
		"pytest --setup-only", "pytest --fixtures", "pytest --markers",
		"pytest --version", "pytest -V", "python -m pytest --collect-only",
		"go test -list .", "go test -list TestX ./...",
		"go test -run '^$' ./...", "go test -run=^$ ./...",
		"go test -run '' ./...", "go test -skip '.*' ./...",
		"go test -n ./...", "go vet --help", "go test -h",
		"go build -n ./...", "go test -exec echo ./...",
		"cargo test -- --list", "cargo test --no-run",
		"cargo test --help", "make --dry-run test", "make -n test",
		"make -q test", "make test --version",
		"npm run test -- --help", "npm --version", "npm run test -- --watch",
		"ada check --help",
	}
	for _, cmd := range nonExecuting {
		if vc, ok := classifyValidation(shellTool(cmd, ToolDone)); ok {
			t.Fatalf("非执行参数不应算验证: %s -> %+v", cmd, vc)
		}
		if isValidationTool(shellTool(cmd, ToolDone)) {
			t.Fatalf("非执行参数不应进验证段: %s", cmd)
		}
	}
	executing := []string{
		"tsc --noEmit", "eslint src/", "jest src/a.test.ts",
		"vitest run", "pytest -q", "pytest -k test_login -q",
		"go test -run TestLogin ./...", "go test -run '^$' -bench . ./...",
		"go test -v ./...", "go vet ./...", "cargo test -v",
		"make test", "npm run test", "npm run test -- --runInBand",
		"ada check",
	}
	for _, cmd := range executing {
		vc, ok := classifyValidation(shellTool(cmd, ToolDone))
		if !ok || !vc.TrustedPass {
			t.Fatalf("真验证应识别为可信: %s -> %+v ok=%v", cmd, vc, ok)
		}
	}
	// 非执行通过不清先前失败、不覆盖改动。
	m := &Message{Tools: []*ToolCall{
		{Name: "edit_file", State: ToolDone, Args: `{"path":"ada_chat/a.go","old":"x","new":"y"}`},
		shellTool("cd ada_chat && go test ./...", ToolFailed),
		shellTool("cd ada_chat && go test -list .", ToolDone),
		shellTool("tsc --version", ToolDone),
	}}
	if out := turnValidationOutcomes(m); len(out.Failed) != 1 || len(out.Passed) != 0 {
		t.Fatalf("非执行通过不应清失败: %+v", out)
	}
}

// 赵云复核残余批2-2:覆盖按目标包/模块判定——根目录跑
// ./ada_go/... 不覆盖 ada_chat 改动,窄包通过不清宽失败,
// 无包参数只覆盖当前包直属文件。
func TestValidationCoverageByTargetScope(t *testing.T) {
	edit := func(path string) *ToolCall {
		return &ToolCall{Name: "edit_file", State: ToolDone,
			Args: `{"path":"` + path + `","old":"x","new":"y"}`}
	}
	// 根目标包只覆盖目标模块。
	m := &Message{Tools: []*ToolCall{
		edit("ada_chat/internal/app/x.go"),
		shellTool("go test ./ada_go/...", ToolDone),
	}}
	if u := uncoveredWriteFiles(m); len(u) != 1 {
		t.Fatalf("根 go test ./ada_go/... 不应覆盖 ada_chat 改动: %v", u)
	}
	m.Tools = append(m.Tools, shellTool("go test ./ada_chat/...", ToolDone))
	if u := uncoveredWriteFiles(m); len(u) != 0 {
		t.Fatalf("根 go test ./ada_chat/... 应覆盖 ada_chat 改动: %v", u)
	}
	// 单包目标只覆盖该包直属文件,不覆盖子包/同模块其它包。
	m2 := &Message{Tools: []*ToolCall{
		edit("ada_chat/internal/app/x.go"),
		edit("ada_chat/internal/ui/y.go"),
		shellTool("cd ada_chat && go test ./internal/app", ToolDone),
	}}
	if u := uncoveredWriteFiles(m2); len(u) != 1 || !strings.Contains(u[0], "ui") {
		t.Fatalf("单包验证只应覆盖该包: %v", u)
	}
	// 无包参数只跑当前包:模块根文件覆盖,子包文件不覆盖。
	m3 := &Message{Tools: []*ToolCall{
		edit("ada_chat/main.go"),
		edit("ada_chat/internal/app/x.go"),
		shellTool("cd ada_chat && go test", ToolDone),
	}}
	if u := uncoveredWriteFiles(m3); len(u) != 1 || !strings.Contains(u[0], "internal") {
		t.Fatalf("无包参数只应覆盖当前包直属文件: %v", u)
	}
	// 窄通过不清宽失败;宽通过清窄失败。
	m4 := &Message{Tools: []*ToolCall{
		shellTool("cd ada_chat && go test ./...", ToolFailed),
		shellTool("cd ada_chat && go test ./internal/app", ToolDone),
	}}
	if out := turnValidationOutcomes(m4); len(out.Failed) != 1 {
		t.Fatalf("窄通过不应清宽失败: %+v", out)
	}
	m4.Tools = append(m4.Tools, shellTool("cd ada_chat && go test ./...", ToolDone))
	if out := turnValidationOutcomes(m4); len(out.Failed) != 0 {
		t.Fatalf("宽通过应清宽失败: %+v", out)
	}
	// 段内目录参数归属:go -C / make -C / cargo --manifest-path
	// 从根跑也只覆盖目标模块,不归根覆盖全仓。
	for _, cmd := range []string{
		"go -C ada_chat test ./...",
		"make -C ada_chat test",
		"cargo test --manifest-path ada_chat/Cargo.toml",
		"npm --prefix web run test",
		"call npm --prefix web run test",
	} {
		vc, ok := classifyValidation(shellTool(cmd, ToolDone))
		if !ok || len(vc.Entries) != 1 || !vc.Entries[0].KnownDir {
			t.Fatalf("段内目录参数应归属目标模块: %s -> %+v", cmd, vc)
		}
		if vc.Entries[0].Module == "." {
			t.Fatalf("段内目录参数不应归根: %s", cmd)
		}
	}
	// pytest 路径参数只覆盖该路径;无参数覆盖模块。
	m5 := &Message{Tools: []*ToolCall{
		edit("tests/test_a.py"),
		edit("src/app.py"),
		shellTool("python -m pytest tests/ -q", ToolDone),
	}}
	if u := uncoveredWriteFiles(m5); len(u) != 1 || u[0] != "src/app.py" {
		t.Fatalf("pytest 路径参数只应覆盖该路径: %v", u)
	}
	// cargo -p 包名范围未知:通过不算覆盖、不记通过。
	m6 := &Message{Tools: []*ToolCall{
		edit("crates/a/src/lib.rs"),
		shellTool("cargo test -p crate-a", ToolDone),
	}}
	if u := uncoveredWriteFiles(m6); len(u) != 1 {
		t.Fatalf("cargo -p 范围未知不应算覆盖: %v", u)
	}
	if out := turnValidationOutcomes(m6); len(out.Passed) != 0 || len(out.Untrusted) != 1 {
		t.Fatalf("cargo -p 通过应记未确认: %+v", out)
	}
}

// 赵云复核残余批2-3:绝对/相对后缀假等价——/tmp/ada_chat 或
// 另一 checkout 跑通不清本仓失败、不覆盖本仓改动;锚点内
// 绝对路径与相对写法同模块互清。
func TestValidationWorkspaceAnchor(t *testing.T) {
	// 锚点外通过不清本仓失败(有锚点)。
	m := &Message{Tools: []*ToolCall{
		shellTool("cd ada_chat && go test ./...", ToolFailed),
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"go test ./...","cwd":"/tmp/ada_chat"}`, Result: "ok"},
	}}
	if out := turnValidationOutcomesIn(m, "/repo"); len(out.Failed) != 1 {
		t.Fatalf("/tmp/ada_chat 通过不应清本仓失败: %+v", out)
	}
	// 无锚点时绝对通过同样不清相对失败(后缀等价已删)。
	if out := turnValidationOutcomes(m); len(out.Failed) != 1 {
		t.Fatalf("无锚点绝对通过不应清相对失败: %+v", out)
	}
	// 锚点内绝对通过清相对失败。
	m.Tools[1] = &ToolCall{Name: "run_shell", State: ToolDone,
		Args: `{"command":"go test ./...","cwd":"/repo/ada_chat"}`, Result: "ok"}
	if out := turnValidationOutcomesIn(m, "/repo"); len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("锚点内绝对通过应清相对失败: %+v", out)
	}
	// 锚点外验证不覆盖本仓改动;锚点内绝对文件被相对作用域覆盖。
	m2 := &Message{Tools: []*ToolCall{
		{Name: "edit_file", State: ToolDone, Args: `{"path":"ada_chat/a.go","old":"x","new":"y"}`},
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"go test ./...","cwd":"/tmp/ada_chat"}`, Result: "ok"},
	}}
	if u := uncoveredWriteFilesIn(m2, "/repo"); len(u) != 1 {
		t.Fatalf("锚点外验证不应覆盖本仓改动: %v", u)
	}
	m3 := &Message{Tools: []*ToolCall{
		{Name: "edit_file", State: ToolDone, Args: `{"path":"/repo/ada_chat/a.go","old":"x","new":"y"}`},
		shellTool("cd ada_chat && go test ./...", ToolDone),
	}}
	if u := uncoveredWriteFilesIn(m3, "/repo"); len(u) != 0 {
		t.Fatalf("锚点内绝对文件应被相对作用域覆盖: %v", u)
	}
	// cd ../other/ada_chat 逃出根:不与本仓 ada_chat 等价。
	m4 := &Message{Tools: []*ToolCall{
		shellTool("cd ada_chat && go test ./...", ToolFailed),
		shellTool("cd ../other/ada_chat && go test ./...", ToolDone),
	}}
	if out := turnValidationOutcomesIn(m4, "/repo"); len(out.Failed) != 1 {
		t.Fatalf("逃出根的同名目录通过不应清本仓失败: %+v", out)
	}
}

// 赵云复核残余批2-4:复合命令归属逐段跟踪——pushd/popd/
// 子shell/call/中段 cd 都认到真实目录,不归根覆盖全仓;
// 归属不确定(source/变量目录/cd 无参)记未知,通过不算覆盖。
func TestValidationCompoundAttribution(t *testing.T) {
	cases := []struct{ cmd, want string }{
		{"pushd ada_chat && go test ./...", "ada_chat"},
		{"pushd ada_chat && go test ./... && popd && go vet ./...", "ada_chat"},
		{"(cd ada_chat && go test ./...)", "ada_chat"},
		{"call npm --prefix web run test", "web"},
		{"echo hi && cd ada_chat && go test ./...", "ada_chat"},
		{"cd ada_chat && echo hi && cd ../ada_go && go test ./...", "ada_go"},
		{"cd ada_chat && go test ./... && cd ../ada_go && go vet ./...", "ada_chat"},
	}
	for _, tc := range cases {
		if got := validationModule(shellTool(tc.cmd, ToolDone)); got != tc.want {
			t.Fatalf("归属 %s: got %q want %q", tc.cmd, got, tc.want)
		}
	}
	// 多段验证各归其模块:ada_go 段失败不被 ada_chat 段通过清。
	m := &Message{Tools: []*ToolCall{
		shellTool("cd ada_chat && go test ./... && cd ../ada_go && go test ./...", ToolFailed),
		shellTool("cd ada_chat && go test ./...", ToolDone),
	}}
	if out := turnValidationOutcomes(m); len(out.Failed) != 1 {
		t.Fatalf("复合命令两模块失败应逐条保留: %+v", out)
	}
	m.Tools = append(m.Tools, shellTool("cd ada_go && go test ./...", ToolDone))
	if out := turnValidationOutcomes(m); len(out.Failed) != 0 {
		t.Fatalf("两模块都重跑通过应清全部失败: %+v", out)
	}
	// 子shell 内的 cd 不带回父 shell:后段根验证归根。
	vc, ok := classifyValidation(shellTool(
		"(cd ada_chat && go test ./...) && go vet ./...", ToolDone))
	if !ok || len(vc.Entries) != 2 ||
		vc.Entries[0].Module != "ada_chat" || vc.Entries[1].Module != "." {
		t.Fatalf("子shell 归属/恢复不对: %+v", vc.Entries)
	}
	// 归属不确定:通过记未确认、不覆盖改动。
	for _, cmd := range []string{
		"source scripts/env.sh && go test ./...",
		"cd $PROJECT_DIR && go test ./...",
		"cd && go test ./...",
		"cd - && go test ./...",
		"cd -P && go test ./...",
		"eval \"cd ada_chat\" && go test ./...",
	} {
		vc, ok := classifyValidation(shellTool(cmd, ToolDone))
		if !ok || len(vc.Entries) != 1 || vc.Entries[0].KnownDir {
			t.Fatalf("归属不确定应记未知: %s -> %+v", cmd, vc.Entries)
		}
		mm := &Message{Tools: []*ToolCall{
			{Name: "edit_file", State: ToolDone, Args: `{"path":"ada_chat/a.go","old":"x","new":"y"}`},
			shellTool(cmd, ToolDone),
		}}
		if u := uncoveredWriteFiles(mm); len(u) != 1 {
			t.Fatalf("归属不确定通过不应算覆盖: %s -> %v", cmd, u)
		}
		if out := turnValidationOutcomes(mm); len(out.Passed) != 0 || len(out.Untrusted) != 1 {
			t.Fatalf("归属不确定通过应记未确认: %s -> %+v", cmd, out)
		}
	}
	// cd "./-P" 是真目录 -P,不是切 HOME。
	if got := validationModule(shellTool(`cd "./-P" && go test ./...`, ToolDone)); got != "-P" {
		t.Fatalf("cd \"./-P\" 应归 -P 目录: %q", got)
	}
	// 后台执行完成不证明通过。
	if vc, ok := classifyValidation(shellTool("go test ./... &", ToolDone)); !ok || vc.TrustedPass {
		t.Fatalf("后台验证不应可信通过: %+v ok=%v", vc, ok)
	}
}

// 赵云复核残余批2-5:负号目录名生成的 cd 带 ./ 前缀,不切
// HOME 执行;发现侧照常纳入这类模块。
func TestValidationDashDirLine(t *testing.T) {
	for _, dir := range []string{"-P", "-L", "-", "--help"} {
		line := (ValidationCommand{Command: "go test ./...", Dir: dir}).Line()
		want := `cd "./` + dir + `" && go test ./...`
		if line != want {
			t.Fatalf("负号目录命令应带 ./ 前缀: got %q want %q", line, want)
		}
	}
	if line := (ValidationCommand{Command: "go test ./...", Dir: "ada_chat"}).Line(); line != `cd "ada_chat" && go test ./...` {
		t.Fatalf("普通目录命令不应变化: %q", line)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "-P"), 0o755); err != nil {
		t.Skipf("本机不允许 -P 目录名: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "-P", "go.mod"), []byte("module dashp\n"), 0o644)
	pre := validationPreamble(dir)
	if !strings.Contains(pre, `cd "./-P" && go test ./...`) {
		t.Fatalf("preamble 应带 ./-P 命令: %s", pre)
	}
	if strings.Contains(pre, `cd "-P"`) {
		t.Fatalf("preamble 不应出现切 HOME 的 cd \"-P\": %s", pre)
	}
}

// 赵云复核残余批2-6:指向工作区外的符号链接子目录不纳入
// 验证发现且 preamble 明示;指向工作区内的照常纳入。
func TestDiscoverValidationExternalSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "package.json"),
		[]byte(`{"scripts":{"test":"x"}}`), 0o644)
	inside := filepath.Join(dir, "realmod")
	os.MkdirAll(inside, 0o755)
	os.WriteFile(filepath.Join(inside, "go.mod"), []byte("module real\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "extmod")); err != nil {
		t.Skipf("本机不允许符号链接: %v", err)
	}
	if err := os.Symlink(inside, filepath.Join(dir, "linkmod")); err != nil {
		t.Skipf("本机不允许符号链接: %v", err)
	}
	var dirs []string
	for _, c := range DiscoverValidationCommands(dir) {
		dirs = append(dirs, c.Dir)
		if c.Dir == "extmod" {
			t.Fatalf("外部符号链接不应纳入发现: %v", c)
		}
	}
	foundLink := false
	for _, d := range dirs {
		if d == "linkmod" {
			foundLink = true
		}
	}
	if !foundLink {
		t.Fatalf("工作区内符号链接应照常纳入: %v", dirs)
	}
	pre := validationPreamble(dir)
	if !strings.Contains(pre, "extmod") || !strings.Contains(pre, "工作区外") ||
		!strings.Contains(pre, "未纳入") {
		t.Fatalf("preamble 应明示外部链接未纳入: %s", pre)
	}
	if strings.Contains(pre, `cd "extmod"`) {
		t.Fatalf("preamble 不应要求在外部链接里跑命令: %s", pre)
	}
}
