package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conflictTaskFixture 造一个已结束、带一个冲突文件的 copy 任务：
// 成员在副本改 src/login.tsx，用户同时改源同一文件。
func conflictTaskFixture(t *testing.T) (*App, *Team, *TeamTask, string) {
	t.Helper()
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "src", "login.tsx"), []byte("member"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "login.tsx"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "已修复")
	if task.MergeStatus != TeamMergeConflict || !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("前置条件应是冲突: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
	return a, tm, task, ws
}

func TestResolveConflictTakeCopy(t *testing.T) {
	a, tm, task, ws := conflictTaskFixture(t)
	result, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveCopy})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "member" {
		t.Fatalf("取副本应覆盖源，得到 %q", got)
	}
	if result.MergeStatus != TeamMergeApplied || len(result.Conflicts) != 0 {
		t.Fatalf("全部裁决后应 applied: %+v", result)
	}
	if task.ResolvedFiles["src/login.tsx"] != TeamResolveCopy {
		t.Fatalf("应记录裁决: %v", task.ResolvedFiles)
	}
	if _, err := os.Stat(task.CopyPath); !os.IsNotExist(err) {
		t.Fatalf("全部裁决后副本应清理: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "result.md"))
	if err != nil || !strings.Contains(string(body), "逐文件裁决") ||
		!strings.Contains(string(body), "src/login.tsx：取副本") ||
		!strings.Contains(string(body), "已修复") {
		t.Fatalf("result.md 应追加裁决记录且保留原结果: %v\n%s", err, body)
	}
}

func TestResolveConflictTakeSourceAndReapply(t *testing.T) {
	a, tm, task, ws := conflictTaskFixture(t)
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveSource}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "user" {
		t.Fatalf("取源不应动源文件，得到 %q", got)
	}
	if task.MergeStatus != TeamMergeApplied || len(task.Conflicts) != 0 {
		t.Fatalf("取源后应 applied 且无冲突: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
	if !hasPath(task.ChangedFiles, "src/login.tsx") {
		t.Fatalf("ChangedFiles 历史应保留: %v", task.ChangedFiles)
	}
	// 副本已清理，重新应用不能把已裁决的冲突报回来。
	a.applyTeamTaskCopy(tm, task)
	if len(task.Conflicts) != 0 || task.MergeStatus != TeamMergeApplied {
		t.Fatalf("重跑应用不应复报: merge=%q conflicts=%v", task.MergeStatus, task.Conflicts)
	}
}

func TestResolveSkipKeepsConflict(t *testing.T) {
	a, tm, task, _ := conflictTaskFixture(t)
	result, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveSkip})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 1 || task.MergeStatus != TeamMergeConflict {
		t.Fatalf("跳过应仍冲突: %+v merge=%q", result, task.MergeStatus)
	}
	if len(task.ResolvedFiles) != 0 {
		t.Fatalf("跳过不应记录裁决: %v", task.ResolvedFiles)
	}
	if _, err := os.Stat(task.CopyPath); err != nil {
		t.Fatalf("跳过应保留副本: %v", err)
	}
}

func TestResolveOutOfScopeBypassesWriteSet(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, []string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "README.md"), []byte("member readme"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if !hasPath(task.OutOfScope, "README.md") {
		t.Fatalf("写集外应记越界: %v", task.OutOfScope)
	}
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"README.md": TeamResolveCopy}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "README.md")); string(got) != "member readme" {
		t.Fatalf("显式裁决应绕过写集写回，得到 %q", got)
	}
	if len(task.OutOfScope) != 0 || task.MergeStatus != TeamMergeApplied {
		t.Fatalf("裁决后应无越界且 applied: merge=%q out=%v", task.MergeStatus, task.OutOfScope)
	}
}

func TestResolveValidationRejectsWholeBatch(t *testing.T) {
	a, tm, task, ws := conflictTaskFixture(t)
	// 未知路径 + 合法路径混批：整批拒绝，合法的那条也不能执行。
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{
		"src/login.tsx": TeamResolveCopy,
		"nope.txt":      TeamResolveCopy,
	}); err == nil || !strings.Contains(err.Error(), "nope.txt") {
		t.Fatalf("未知路径应整批报错列明: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "user" {
		t.Fatalf("整批拒绝时合法条目也不能执行，源变成 %q", got)
	}
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{
		"src/login.tsx": "merge",
	}); err == nil {
		t.Fatal("非法动作应报错")
	}
	// .ada 路径即使伪造进冲突清单也永不回写。
	task.Conflicts = append(task.Conflicts, ".ada/skills/x.md")
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{
		".ada/skills/x.md": TeamResolveCopy,
	}); err == nil || !strings.Contains(err.Error(), ".ada") {
		t.Fatalf(".ada 路径应拒绝: %v", err)
	}
	// 硬排除路径同理。
	task.Conflicts = append(task.Conflicts, "node_modules/pkg/index.js")
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{
		"node_modules/pkg/index.js": TeamResolveCopy,
	}); err == nil || !strings.Contains(err.Error(), "硬排除") {
		t.Fatalf("硬排除路径应拒绝: %v", err)
	}
}

func TestResolveDeletedInCopyTakeCopyDeletesSource(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "删文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(task.CopyPath, "src", "login.tsx")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "login.tsx"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "已删")
	if !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("删改冲突前置条件不成立: %v", task.Conflicts)
	}
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveCopy}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, "src", "login.tsx")); !os.IsNotExist(err) {
		t.Fatalf("取副本（已删）应删源文件: %v", err)
	}
}

func TestResolveUnreadableCopyNeverDeletesSource(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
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
	finishCopyTask(t, a, task, "完成")
	if !hasPath(task.Conflicts, "src/login.tsx") {
		t.Fatalf("读不出应冲突: %v", task.Conflicts)
	}
	result, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveCopy})
	if err == nil {
		t.Fatal("副本读不出取副本应报错")
	}
	if result == nil || len(result.Conflicts) != 1 {
		t.Fatalf("失败应带剩余现场: %+v", result)
	}
	if got, rerr := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); rerr != nil || string(got) != "old" {
		t.Fatalf("副本读不出绝不能删/动源: %q %v", got, rerr)
	}
	if len(task.ResolvedFiles) != 0 {
		t.Fatalf("失败不应记录裁决: %v", task.ResolvedFiles)
	}
}

func TestResolvePartialKeepsRemaining(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改两个文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"src/login.tsx", "README.md"} {
		if err := os.WriteFile(filepath.Join(task.CopyPath, filepath.FromSlash(rel)), []byte("member"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, filepath.FromSlash(rel)), []byte("user"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	finishCopyTask(t, a, task, "完成")
	if len(task.Conflicts) != 2 {
		t.Fatalf("应有两个冲突: %v", task.Conflicts)
	}
	result, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"README.md": TeamResolveSource})
	if err != nil {
		t.Fatal(err)
	}
	if result.MergeStatus != TeamMergeConflict || len(result.Conflicts) != 1 ||
		result.Conflicts[0] != "src/login.tsx" {
		t.Fatalf("部分裁决应保留剩余冲突: %+v", result)
	}
	if _, err := os.Stat(task.CopyPath); err != nil {
		t.Fatalf("还有剩余时副本应保留: %v", err)
	}
}

func TestResolveRunningTaskRejected(t *testing.T) {
	a, tm, leader, member, _ := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	task.Conflicts = []string{"src/login.tsx"}
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveCopy}); err == nil ||
		!strings.Contains(err.Error(), "还在执行") {
		t.Fatalf("运行中任务应拒绝裁决: %v", err)
	}
}

func TestResolvedFilesStateRoundTrip(t *testing.T) {
	a, tm, task, _ := conflictTaskFixture(t)
	if _, err := a.TeamTaskResolveFiles(tm.ID, task.ID, map[string]string{"src/login.tsx": TeamResolveSource}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	var back TeamTask
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.ResolvedFiles["src/login.tsx"] != TeamResolveSource {
		t.Fatalf("ResolvedFiles 应随状态落盘往返: %v", back.ResolvedFiles)
	}
	// 旧 state 没有该字段时零值兼容。
	var old TeamTask
	if err := json.Unmarshal([]byte(`{"id":1,"teamId":1,"botId":2,"title":"x","status":"done"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.ResolvedFiles != nil {
		t.Fatalf("旧状态应为 nil: %v", old.ResolvedFiles)
	}
}
