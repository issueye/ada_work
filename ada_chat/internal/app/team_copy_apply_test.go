package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hasPath(list []string, want string) bool {
	for _, p := range list {
		if p == want {
			return true
		}
	}
	return false
}

// TestCopyApplyUnreadableCopyIsConflict 守住「副本读不出来不等于成员删了文件」。
// 副本文件被换成同名目录(路径还在,但读不出内容)时,源目录里没改过的文件不能被删。
func TestCopyApplyUnreadableCopyIsConflict(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyFile := filepath.Join(task.CopyPath, "src", "login.tsx")
	if err := os.Remove(copyFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(copyFile, 0o755); err != nil {
		t.Fatal(err)
	}

	finishCopyTask(t, a, task, "已修复")

	src := filepath.Join(ws, "src", "login.tsx")
	if got, rerr := os.ReadFile(src); rerr != nil || string(got) != "old" {
		t.Fatalf("副本读不出时源文件被动了: 内容 %q, 错误 %v", got, rerr)
	}
	if task.MergeStatus != TeamMergeConflict || !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("应按冲突处理: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
	if !strings.Contains(task.Error, "读不出来") {
		t.Fatalf("应说明原因: %q", task.Error)
	}
	if _, serr := os.Stat(task.CopyPath); serr != nil {
		t.Fatalf("冲突时应保留副本: %v", serr)
	}
}

// 源文件读不出来时不知道用户有没有改过它:不能覆盖。
func TestCopyApplyUnreadableSourceIsConflict(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "src", "login.tsx"), []byte("member"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 用户把源文件换成了一个目录。
	src := filepath.Join(ws, "src", "login.tsx")
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}

	finishCopyTask(t, a, task, "已修复")

	if info, serr := os.Stat(src); serr != nil || !info.IsDir() {
		t.Fatalf("源那个位置应仍是目录, 不能被文件覆盖: %v", serr)
	}
	if task.MergeStatus != TeamMergeConflict || !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("应按冲突处理: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
}

// 用户在任务期间删掉了源文件、成员又改了它:不替用户把文件恢复回来。
func TestCopyApplySourceDeletedIsConflict(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "src", "login.tsx"), []byte("member"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(ws, "src", "login.tsx")
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}

	finishCopyTask(t, a, task, "已修复")

	if _, serr := os.Stat(src); !os.IsNotExist(serr) {
		t.Fatalf("被用户删掉的源文件不应被恢复: %v", serr)
	}
	if task.MergeStatus != TeamMergeConflict || !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("应按冲突处理: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
}

// 已经应用过的路径(源与副本一致)直接跳过:这是同一份副本可以重新应用的前提。
// 覆盖修改、新增、删除三种情况。
func TestCopyApplySkipsAlreadyApplied(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		t.Helper()
		for _, root := range []string{task.CopyPath, ws} {
			path := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 修改与新增:副本和源都已经是改后的内容,相当于上次应用到这里。
	put("src/login.tsx", "new")
	put("src/added.ts", "added")
	// 删除:两边都已经没有 README.md。
	for _, root := range []string{task.CopyPath, ws} {
		if err := os.Remove(filepath.Join(root, "README.md")); err != nil {
			t.Fatal(err)
		}
	}

	finishCopyTask(t, a, task, "完成")

	if task.MergeStatus != TeamMergeApplied || len(task.Conflicts) != 0 {
		t.Fatalf("已应用的路径不应报冲突: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "new" {
		t.Fatalf("源文件内容不对: %q", got)
	}
}

// 两边都删了同一个文件:结果一致,不算冲突。
func TestCopyApplyBothDeletedIsConsistent(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "删文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{task.CopyPath, ws} {
		if err := os.Remove(filepath.Join(root, "src", "login.tsx")); err != nil {
			t.Fatal(err)
		}
	}

	finishCopyTask(t, a, task, "完成")

	if task.MergeStatus != TeamMergeApplied || len(task.Conflicts) != 0 {
		t.Fatalf("两边都删了应视为一致: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
}

// 副本目录已经不在时再应用:不能把「副本里什么都没有」当成「成员删光了所有文件」。
func TestCopyApplyWithoutCopyDirKeepsSource(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(task.CopyPath); err != nil {
		t.Fatal(err)
	}

	finishCopyTask(t, a, task, "已修复")

	if got, rerr := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); rerr != nil || string(got) != "old" {
		t.Fatalf("副本目录不在时源文件被动了: 内容 %q, 错误 %v", got, rerr)
	}
	if task.MergeStatus != TeamMergeConflict || !strings.Contains(task.Error, "任务副本已不存在") {
		t.Fatalf("应说明副本不在: merge=%q error=%q", task.MergeStatus, task.Error)
	}
}

// fileStateOf 只把「确实不存在」算缺失。
func TestFileStateOf(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, hash := fileStateOf(file); st != fileOK || hash == "" {
		t.Fatalf("普通文件: %v %q", st, hash)
	}
	if st, _ := fileStateOf(filepath.Join(dir, "nope")); st != fileMissing {
		t.Fatalf("不存在的路径: %v", st)
	}
	if st, _ := fileStateOf(dir); st != fileUnreadable {
		t.Fatalf("目录: %v", st)
	}
	// 父目录不存在同样算缺失,而不是读不出。
	if st, _ := fileStateOf(filepath.Join(dir, "nope", "a.txt")); st != fileMissing {
		t.Fatalf("父目录不存在的路径: %v", st)
	}
}
