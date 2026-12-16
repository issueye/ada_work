package bot

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func envExeFixture(t *testing.T, dir, command string) string {
	t.Helper()
	name := command
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("创建环境路径夹具失败: %v", err)
	}
	return path
}

// TestBaseEnvPrependsConfiguredEnvPathDirs 守住「环境」设置真正进入 agent 进程：
// 配置的命令目录优先于机器人自己的 PATH 与系统 PATH，且重复目录只出现一次。
func TestBaseEnvPrependsConfiguredEnvPathDirs(t *testing.T) {
	dir := t.TempDir()
	nodeDir := filepath.Join(dir, "nodejs")
	gitDir := filepath.Join(dir, "git")
	for _, d := range []string{nodeDir, gitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	node := envExeFixture(t, nodeDir, "node")
	git := envExeFixture(t, gitDir, "git")
	customDir := filepath.Join(dir, "custom-bin")
	customPath := strings.Join([]string{customDir, nodeDir}, string(os.PathListSeparator))

	a := &app.App{Prefs: app.Prefs{EnvPaths: []app.EnvPath{
		{Command: "node", Path: node},
		{Command: "git", Path: git},
		{Command: "python", Path: filepath.Join(dir, "removed-python")},
	}}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	b := &app.Bot{
		Name: "路径测试", Workspace: t.TempDir(),
		Env: map[string]string{"PATH": customPath},
	}
	env := sup.baseEnv(b)
	got := envValue(env, "PATH")
	parts := filepath.SplitList(got)
	wantPrefix := []string{nodeDir, gitDir, customDir}
	if len(parts) < len(wantPrefix) {
		t.Fatalf("PATH 至少应包含配置目录与机器人原 PATH：%q", got)
	}
	for i, want := range wantPrefix {
		if parts[i] != want {
			t.Fatalf("PATH 第 %d 项应为 %q，实际 %v", i, want, parts)
		}
	}
	if count := countEnvPathPart(parts, nodeDir); count != 1 {
		t.Fatalf("同一目录不应在 PATH 重复（出现 %d 次）：%v", count, parts)
	}
	// Windows 的环境变量名不区分大小写：最终只能留一个 PATH，不能旧 Path 还在。
	n := 0
	for _, kv := range env {
		name, _, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(name, "PATH") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("最终环境应只有一个 PATH，实际 %d 个", n)
	}
}

// TestBaseEnvWithoutEnvPathsKeepsPath 守住默认行为：没配置任何环境项时不重写 PATH。
func TestBaseEnvWithoutEnvPathsKeepsPath(t *testing.T) {
	a := &app.App{Prefs: app.Prefs{}}
	sup, err := NewSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := envValueFold(os.Environ(), "PATH")
	after, ok := envValueFold(sup.baseEnv(&app.Bot{Name: "无环境项", Workspace: t.TempDir()}), "PATH")
	if !ok || after != before {
		t.Fatalf("未配置环境项时应保持 PATH 不变：before=%q after=%q", before, after)
	}
}

func countEnvPathPart(parts []string, want string) int {
	n := 0
	for _, part := range parts {
		if runtime.GOOS == "windows" && strings.EqualFold(part, want) {
			n++
		} else if runtime.GOOS != "windows" && part == want {
			n++
		}
	}
	return n
}
