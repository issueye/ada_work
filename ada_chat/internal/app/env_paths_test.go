package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// envFixture 在临时目录里创建一个当前平台能被 LookPath 认到的可执行文件。
func envFixture(t *testing.T, dir, command string) string {
	t.Helper()
	name := command
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("创建可执行文件夹具失败: %v", err)
	}
	return path
}

// TestDetectEnvPathsUsesLookPathAndKeepsCandidateOrder 守住检测：
// 只收真实存在的文件、转成绝对路径，并按候选顺序返回，不把失效项塞进结果。
func TestDetectEnvPathsUsesLookPathAndKeepsCandidateOrder(t *testing.T) {
	dir := t.TempDir()
	node := envFixture(t, dir, "node")
	gitDir := filepath.Join(dir, "git")
	pwshDir := filepath.Join(dir, "pwsh")
	for _, d := range []string{gitDir, pwshDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := envFixture(t, gitDir, "git")
	pwsh := envFixture(t, pwshDir, "pwsh")
	missing := filepath.Join(dir, "missing-node")
	lookPath := func(command string) (string, error) {
		switch command {
		case "pwsh":
			return pwsh, nil
		case "node":
			return node, nil
		case "npm":
			return missing, nil
		case "git":
			return git, nil
		case "python":
			return dir, nil // 目录而不是可执行文件，应被忽略
		default:
			return "", exec.ErrNotFound
		}
	}
	got := detectEnvPaths(lookPath)
	if len(got) != 3 {
		t.Fatalf("应检测到 3 个可用命令，实际 %+v", got)
	}
	wantCommands := []string{"pwsh", "node", "git"}
	for i, want := range wantCommands {
		if got[i].Command != want {
			t.Fatalf("第 %d 项命令应为 %s，实际 %+v", i, want, got)
		}
		if !filepath.IsAbs(got[i].Path) {
			t.Fatalf("检测结果必须为绝对路径: %+v", got[i])
		}
	}
	if _, err := os.Stat(got[0].Path); err != nil {
		t.Fatalf("检测结果指向了不存在的文件: %v", err)
	}
}

// TestDetectEnvPathsNoResultIsEmpty 避免页面把 nil 和「没检测到」混淆成错误。
func TestDetectEnvPathsNoResultIsEmpty(t *testing.T) {
	got := detectEnvPaths(func(string) (string, error) { return "", errors.New("not found") })
	if len(got) != 0 {
		t.Fatalf("没有找到命令时应返回空结果: %+v", got)
	}
}

// TestValidateEnvPaths 守住保存前的清洗与拒绝矩阵：空行忽略、去空白，
// 不存在/目录/相对路径/命令名与文件名不一致/重名都明确报错。
func TestValidateEnvPaths(t *testing.T) {
	dir := t.TempDir()
	node := envFixture(t, dir, "node")
	gitDir := filepath.Join(dir, "git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	git := envFixture(t, gitDir, "git")

	got, err := ValidateEnvPaths([]EnvPath{
		{},
		{Command: " node ", Path: " " + node + " "},
	})
	if err != nil {
		t.Fatalf("合法环境项不应报错: %v", err)
	}
	if len(got) != 1 || got[0].Command != "node" || got[0].Path != filepath.Clean(node) {
		t.Fatalf("环境项未清洗: %+v", got)
	}

	tests := []struct {
		name string
		rows []EnvPath
		want string
	}{
		{"缺少命令名", []EnvPath{{Path: node}}, "缺少命令名"},
		{"缺少路径", []EnvPath{{Command: "node"}}, "缺少绝对路径"},
		{"命令名非法", []EnvPath{{Command: "../node", Path: node}}, "只能包含"},
		{"相对路径", []EnvPath{{Command: "node", Path: "node"}}, "必须是绝对路径"},
		{"文件不存在", []EnvPath{{Command: "node", Path: filepath.Join(dir, "gone")}}, "路径不可用"},
		{"路径是目录", []EnvPath{{Command: "node", Path: dir}}, "路径不可用"},
		{"命令名与文件名不一致", []EnvPath{{Command: "node", Path: git}}, "不一致"},
		{"重名", []EnvPath{{Command: "node", Path: node}, {Command: "node", Path: node}}, "重复"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ValidateEnvPaths(tt.rows); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("应报包含 %q 的错误，实际 %v", tt.want, err)
			}
		})
	}
}

// TestEnvPathDirsDedupesAndSkipsStaleEntries 守住 PATH 注入目录：同目录只来一次，
// 未安装/被移动的旧配置跳过，保留用户配置顺序。
func TestEnvPathDirsDedupesAndSkipsStaleEntries(t *testing.T) {
	dir := t.TempDir()
	nodeDir := filepath.Join(dir, "nodejs")
	gitDir := filepath.Join(dir, "git")
	for _, d := range []string{nodeDir, gitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	node := envFixture(t, nodeDir, "node")
	npm := envFixture(t, nodeDir, "npm")
	git := envFixture(t, gitDir, "git")
	got := EnvPathDirs([]EnvPath{
		{Command: "node", Path: node},
		{Command: "npm", Path: npm},
		{Command: "git", Path: git},
		{Command: "python", Path: filepath.Join(dir, "missing")},
		{Command: "relative", Path: "node"},
	})
	want := []string{nodeDir, gitDir}
	if len(got) != len(want) {
		t.Fatalf("环境目录应为 %v，实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个环境目录应为 %q，实际 %q", i, want[i], got[i])
		}
	}
}
