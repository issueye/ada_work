package bridge_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// mountGitHelper 挂载 git-helper + shell-local;allowHost 对应完全权限。
func mountGitHelper(t *testing.T, workspace string, allowHost bool) *tools.Registry {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-shell", nil)
	mountBuiltin(t, app, "shell-local", map[string]any{"workspace": workspace, "allowHost": allowHost})

	manifest, err := plugin.Load("../../plugins/tool/git-helper")
	if err != nil {
		t.Fatalf("读取 git-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 git-helper 失败: %v", err)
	}
	mount(t, app, p)

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return raw.(*tools.Registry)
}

// TestGitHelperHostDir 守住截图里的调用形状:只给一个宿主绝对 path 时,
// git_status 把它当仓库目录,而不是 git pathspec;完全权限下工作区外可执行。
func TestGitHelperHostDir(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("没有 git,跳过")
	}
	ws := t.TempDir()
	repo := t.TempDir()
	cmd := exec.Command(gitPath, "init", "--quiet", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init 失败: %v (%s)", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	open := mountGitHelper(t, ws, true)
	res := callTool(t, open, "git_status", map[string]any{"path": repo})
	if res.Status != tools.StatusOK {
		t.Fatalf("完全权限下工作区外 git_status 应成功: %+v", res)
	}
	if text := res.Content[0].Text; !strings.Contains(text, "##") && !strings.Contains(text, "a.txt") {
		t.Fatalf("git_status 输出不符: %q", text)
	}

	// dir 参数走同一套解析;path 仍作为 pathspec。
	res = callTool(t, open, "git_status", map[string]any{"dir": repo, "path": "a.txt"})
	if res.Status != tools.StatusOK {
		t.Fatalf("dir+path 的 git_status 应成功: %+v", res)
	}

	// 非完全权限:同一个仓库目录应被明确拒绝,而不是底层 git 报错。
	closed := mountGitHelper(t, ws, false)
	res = callTool(t, closed, "git_status", map[string]any{"path": repo})
	if res.Status == tools.StatusOK {
		t.Fatalf("工作区外 git 默认应拒绝: %+v", res)
	}
	if !strings.Contains(res.Content[0].Text, "不在工作区内") {
		t.Fatalf("拒绝原因应说明工作区边界: %s", res.Content[0].Text)
	}
}
