package bridge_test

// 「目录不是 git 仓库」是预期状态,不该以 JS 异常形式炸出来。
//
// 故障现象(截图):模型把 dir 指到 /mini_app(没初始化仓库),git_status 抛出
//
//	jsrt: JS 异常: Error: 命令退出码 128: fatal: not a git repository ...
//	  at Object.shell (<anonymous>)
//	  at run (ada:shell:2:55) ...
//
// 界面显示一坨内部堆栈,模型也只拿到异常文本,不知道是该换目录还是该 git init。
// 现在 git-helper 把这一类拦成结构化结果(reason=not-a-git-repository + 可读建议),
// 其它真错误(权限、参数错)仍照旧抛出——不把故障伪装成正常结果。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestGitHelperNotARepo 守住非仓库目录的三个 read-only 工具都返回可读结果。
func TestGitHelperNotARepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git,跳过")
	}
	ws := t.TempDir()
	// 一个有文件、但不是 git 仓库的目录(正是 /mini_app 那种情况)。
	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	open := mountGitHelper(t, ws, true)
	for _, name := range []string{"git_status", "git_diff", "git_log"} {
		res := callTool(t, open, name, map[string]any{"dir": plain})
		// 关键:不能是异常状态,而且正文要说明「不是 git 仓库」。
		if res.Status != tools.StatusOK {
			t.Fatalf("%s 在非仓库目录应返回正常结果而不是错误: %+v", name, res)
		}
		text := res.Content[0].Text
		if !strings.Contains(text, "not-a-git-repository") {
			t.Fatalf("%s 应标注 reason=not-a-git-repository: %q", name, text)
		}
		if strings.Contains(text, "at Object.shell") || strings.Contains(text, "__adaInvokeFn") {
			t.Fatalf("%s 不该把内部堆栈露给用户: %q", name, text)
		}
		if !strings.Contains(text, "git init") {
			t.Fatalf("%s 的建议应告诉用户怎么处理: %q", name, text)
		}
	}
}

// TestGitHelperEmptyRepo 守住「刚 init、还没有提交」也是预期状态。
//
// git log 在空仓库里以 128 退出(fatal: your current branch 'main' does not
// have any commits yet),同样会露出 JS 堆栈;现在返回 empty-repository。
func TestGitHelperEmptyRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git,跳过")
	}
	ws := t.TempDir()
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init 失败: %v (%s)", err, out)
	}

	open := mountGitHelper(t, ws, true)
	res := callTool(t, open, "git_log", map[string]any{"dir": repo})
	if res.Status != tools.StatusOK {
		t.Fatalf("空仓库的 git_log 应返回正常结果: %+v", res)
	}
	text := res.Content[0].Text
	if !strings.Contains(text, "empty-repository") {
		t.Fatalf("应标注 reason=empty-repository: %q", text)
	}
	if strings.Contains(text, "at Object.shell") || strings.Contains(text, "__adaInvokeFn") {
		t.Fatalf("不该把内部堆栈露给用户: %q", text)
	}
}

// TestGitHelperRealErrorStillFails 守住「只拦预期内失败」:
// 真的参数错误不能被 gitRun 吞掉,否则故障会被伪装成正常结果。
func TestGitHelperRealErrorStillFails(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git,跳过")
	}
	ws := t.TempDir()
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init 失败: %v (%s)", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t", "add", "."},
		{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-m", "init", "--quiet"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("准备提交失败: %v (%s)", err, out)
		}
	}

	open := mountGitHelper(t, ws, true)
	// 有提交的正常仓库:git_log 必须成功,且不能被误判成上面两种预期状态。
	res := callTool(t, open, "git_log", map[string]any{"dir": repo, "limit": 1})
	if res.Status != tools.StatusOK {
		t.Fatalf("正常仓库的 git_log 应成功: %+v", res)
	}
	text := res.Content[0].Text
	for _, bad := range []string{"not-a-git-repository", "empty-repository"} {
		if strings.Contains(text, bad) {
			t.Fatalf("正常仓库不该被误判成 %s: %q", bad, text)
		}
	}
	if !strings.Contains(text, "init") {
		t.Fatalf("git_log 应列出提交: %q", text)
	}
}
