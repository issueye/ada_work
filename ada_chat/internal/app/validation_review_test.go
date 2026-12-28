package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 赵云评审 11:模块键规范化——cwd+cd 叠加、绝对/相对
// 等价、npm --prefix 各种写法、./ 与 ../ 消解。
func TestValidationModuleNormalization(t *testing.T) {
	cases := []struct {
		args string
		want string
	}{
		{`{"command":"cd internal && go test ./...","cwd":"ada_chat"}`, "ada_chat/internal"},
		{`{"command":"cd a && cd b && go test ./..."}`, "a/b"},
		{`{"command":"cd ../ada_go && go test ./...","cwd":"ada_chat"}`, "ada_go"},
		{`{"command":"go test ./...","cwd":"./ada_chat/"}`, "ada_chat"},
		{`{"command":"go test ./...","cwd":"ada_chat/./internal/../"}`, "ada_chat"},
		{`{"command":"npm --prefix web run test"}`, "web"},
		{`{"command":"npm --prefix=web run test"}`, "web"},
		{`{"command":"npm --prefix sub run test","cwd":"web"}`, "web/sub"},
		{`{"command":"cd web && npm --prefix sub run test"}`, "web/sub"},
		{`{"command":"pnpm -C web run test"}`, "web"},
		{`{"command":"go test ./...","cwd":"C:\\repo\\ada_chat"}`, "C:/repo/ada_chat"},
		{`{"command":"cd /repo/ada_chat && go test ./...","cwd":"elsewhere"}`, "/repo/ada_chat"},
		{`{"command":"go test ./..."}`, "."},
	}
	for _, tc := range cases {
		got := validationModule(&ToolCall{Name: "run_shell", Args: tc.args})
		if got != tc.want {
			t.Fatalf("模块规范化 %s: got %q want %q", tc.args, got, tc.want)
		}
	}
	// 绝对/相对只在工作区锚点内等价(赵云复核残余批2):
	// 无锚点时后缀相同不算等价,/tmp/ada_chat 可能是另一
	// checkout;有锚点 /repo 时 /repo/ada_chat 与 ada_chat
	// 同模块,锚点外 /tmp/ada_chat 仍不等价。根不等价于子模块。
	if modulesEquivalent("/repo/ada_chat", "ada_chat") ||
		!modulesEquivalentIn("/repo/ada_chat", "ada_chat", "/repo") ||
		!modulesEquivalentIn("ada_chat/internal", "/repo/ada_chat/internal", "/repo") ||
		modulesEquivalentIn("/tmp/ada_chat", "ada_chat", "/repo") ||
		modulesEquivalentIn(".", "/repo/ada_chat", "/repo") ||
		modulesEquivalentIn("/repo/ada_chat", "ada_go", "/repo") ||
		modulesEquivalent("ada_chat", "ada_go") {
		t.Fatal("模块等价判定不对")
	}
	// 失败用锚点内绝对写法、重跑通过用相对写法:同一模块清失败。
	m := &Message{Tools: []*ToolCall{
		{Name: "run_shell", State: ToolFailed,
			Args: `{"command":"go test ./...","cwd":"/repo/ada_chat"}`, Result: "fail"},
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"cd ada_chat && go test ./..."}`, Result: "ok"},
	}}
	out := turnValidationOutcomesIn(m, "/repo")
	if len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("绝对/相对同模块重跑通过应清失败: %+v", out)
	}
	// cwd+cd 失败与 --prefix 通过同模块互清。
	m2 := &Message{Tools: []*ToolCall{
		{Name: "run_shell", State: ToolFailed,
			Args: `{"command":"cd sub && npm run test","cwd":"web"}`, Result: "fail"},
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"npm --prefix web/sub run test"}`, Result: "ok"},
	}}
	out = turnValidationOutcomes(m2)
	if len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("cwd+cd 与 --prefix 同模块应互清: %+v", out)
	}
}

// 赵云评审 11:发现上限明示不静默漏、符号链接子目录照扫。
func TestDiscoverValidationTruncationAndSymlink(t *testing.T) {
	dir := t.TempDir()
	// 70 个子目录,只有排序靠后的第 70 个有 go.mod:
	// 超 64 上限漏发现必须在 preamble 明示。
	for i := 0; i < 70; i++ {
		name := "mod" + strings.Repeat("x", 1) + itoaPad(i)
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if i == 69 {
			os.WriteFile(filepath.Join(dir, name, "go.mod"), []byte("module late\n"), 0o644)
		}
	}
	pre := validationPreamble(dir)
	if !strings.Contains(pre, "超出扫描上限") || !strings.Contains(pre, "6 个子目录") {
		t.Fatalf("超上限应明示漏发现数: %s", pre)
	}
	// 符号链接子目录照扫。
	dir2 := t.TempDir()
	real := filepath.Join(dir2, "realmod")
	os.MkdirAll(real, 0o755)
	os.WriteFile(filepath.Join(real, "go.mod"), []byte("module real\n"), 0o644)
	if err := os.Symlink(real, filepath.Join(dir2, "linkmod")); err != nil {
		t.Skipf("本机不允许符号链接: %v", err)
	}
	found := false
	for _, c := range DiscoverValidationCommands(dir2) {
		if c.Dir == "linkmod" {
			found = true
		}
	}
	if !found {
		t.Fatal("符号链接子目录应发现验证命令")
	}
}

func itoaPad(i int) string {
	s := itoa(i)
	if len(s) < 2 {
		s = "0" + s
	}
	return s
}

// 赵云评审 11:package.json/Makefile 大小与类型防护——
// 巨型/非普通文件不整读,明示未解析。
func TestMarkerFileGuards(t *testing.T) {
	dir := t.TempDir()
	// 超限 package.json:不解析、preamble 明示。
	big := `{"scripts":{"test":"x"},"pad":"` + strings.Repeat("a", packageJSONMaxBytes) + `"}`
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(big), 0o644)
	for _, c := range DiscoverValidationCommands(dir) {
		if strings.Contains(c.Command, "npm") {
			t.Fatalf("超限 package.json 不应解析出命令: %v", c)
		}
	}
	if pre := validationPreamble(dir); !strings.Contains(pre, "package.json") ||
		!strings.Contains(pre, "未发现 npm") {
		t.Fatalf("超限标记应明示未解析: %s", pre)
	}
	// package.json 是目录:不读、不崩。
	dir2 := t.TempDir()
	os.MkdirAll(filepath.Join(dir2, "package.json"), 0o755)
	os.MkdirAll(filepath.Join(dir2, "Makefile"), 0o755)
	_ = DiscoverValidationCommands(dir2)
	// Makefile 超限:不确认 test 目标且明示。
	dir3 := t.TempDir()
	os.WriteFile(filepath.Join(dir3, "Makefile"),
		[]byte("test:\n\techo hi\n#"+strings.Repeat("a", makefileMaxBytes)), 0o644)
	for _, c := range DiscoverValidationCommands(dir3) {
		if c.Command == "make test" {
			t.Fatal("超限 Makefile 不应确认 test 目标")
		}
	}
	if pre := validationPreamble(dir3); !strings.Contains(pre, "Makefile") {
		t.Fatalf("超限 Makefile 应明示: %s", pre)
	}
	// 正常大小仍发现。
	dir4 := t.TempDir()
	os.WriteFile(filepath.Join(dir4, "package.json"),
		[]byte(`{"scripts":{"test":"vitest"}}`), 0o644)
	os.WriteFile(filepath.Join(dir4, "Makefile"), []byte("test:\n\techo hi\n"), 0o644)
	joined := ""
	for _, c := range DiscoverValidationCommands(dir4) {
		joined += c.Command + ";"
	}
	if !strings.Contains(joined, "npm run test") || !strings.Contains(joined, "make test") {
		t.Fatalf("正常标记应发现: %s", joined)
	}
}
