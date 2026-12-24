package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// P0 副本优化：stat 预筛、并行复制、改动清单与 diff.patch。

func writeWSFile(t *testing.T, root, rel, body string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readDiffPatch(t *testing.T, a *App, tm *Team, task *TeamTask) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "diff.patch"))
	if err != nil {
		t.Fatalf("diff.patch 不存在: %v", err)
	}
	return string(body)
}

// 复制保留 mtime/执行位；应用时未改文件 stat 预筛命中、不哈希。
func TestCopyPreservesModeMtimeAndStatPrefilter(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	script := writeWSFile(t, ws, "run.sh", "#!/bin/sh\necho hi\n")
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(script, past, past); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(script, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyScript := filepath.Join(task.CopyPath, "run.sh")
	info, err := os.Stat(copyScript)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("副本 mtime 应保留源文件时间: %v != %v", info.ModTime(), past)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("副本脚本执行位丢了: %v", info.Mode())
	}
	if task.CopyFiles != 3 || task.CopyBytes <= 0 || task.CopyElapsed <= 0 {
		t.Fatalf("副本统计不对: files=%d bytes=%d elapsed=%v", task.CopyFiles, task.CopyBytes, task.CopyElapsed)
	}

	writeWSFile(t, task.CopyPath, "src/login.tsx", "new")
	teamCopyHashCalls.Store(0)
	finishCopyTask(t, a, task, "完成")

	// 只有被改的 login.tsx 需要哈希确认；README/run.sh 副本侧 stat 命中，
	// login.tsx 源侧 stat 命中，都不读文件。
	if got := teamCopyHashCalls.Load(); got != 1 {
		t.Fatalf("stat 预筛应只哈希 1 个文件，实际 %d", got)
	}
	if task.HashedFiles != 1 || task.ApplyElapsed <= 0 {
		t.Fatalf("应用统计不对: hashed=%d elapsed=%v", task.HashedFiles, task.ApplyElapsed)
	}
	if len(task.ChangedFiles) != 1 || task.ChangedFiles[0] != "src/login.tsx" {
		t.Fatalf("ChangedFiles 不对: %v", task.ChangedFiles)
	}
	if task.DiffStat != "+1 -1" {
		t.Fatalf("DiffStat 不对: %q", task.DiffStat)
	}
	diff := readDiffPatch(t, a, tm, task)
	for _, want := range []string{"# status: applied", "-old", "+new", "src/login.tsx (+1 -1)"} {
		if want == "src/login.tsx (+1 -1)" {
			if len(task.DiffFileStats) != 1 || task.DiffFileStats[0] != want {
				t.Fatalf("DiffFileStats 不对: %v", task.DiffFileStats)
			}
			continue
		}
		if !strings.Contains(diff, want) {
			t.Fatalf("diff.patch 缺 %q:\n%s", want, diff)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "new" {
		t.Fatalf("改动未应用: %q", got)
	}
}

// touch（只改 mtime、内容不变）不能误报改动：stat 不一致时哈希确认。
func TestCopyTouchDoesNotReportChange(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "只看看", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(task.CopyPath, "README.md"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(ws, "src", "login.tsx"), now, now); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if len(task.ChangedFiles) != 0 || task.MergeStatus != TeamMergeApplied {
		t.Fatalf("touch 不应报改动: changed=%v merge=%q", task.ChangedFiles, task.MergeStatus)
	}
	if task.DiffStat != "" {
		t.Fatalf("无改动不应有 DiffStat: %q", task.DiffStat)
	}
	if _, err := os.Stat(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "diff.patch")); !os.IsNotExist(err) {
		t.Fatalf("无改动不应生成 diff.patch: %v", err)
	}
}

// 同大小改动必须检出（size 相同、mtime 变了 → 哈希确认）。
func TestCopySameSizeChangeDetected(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyLogin := writeWSFile(t, task.CopyPath, "src/login.tsx", "new") // 与 "old" 同大小
	srcInfo, err := os.Stat(filepath.Join(ws, "src", "login.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	later := srcInfo.ModTime().Add(time.Second)
	if err := os.Chtimes(copyLogin, later, later); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "new" {
		t.Fatalf("同大小改动未应用: %q", got)
	}
}

// racy 文件（基线 mtime 不早于 manifest 创建时刻）即使 stat 完全一致也
// 强制哈希：同大小改动并把 mtime 还原成基线值，仍要检出。
func TestCopyRacyFileForcesHash(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	future := time.Now().Add(time.Hour).Truncate(time.Second)
	srcLogin := filepath.Join(ws, "src", "login.tsx")
	if err := os.Chtimes(srcLogin, future, future); err != nil {
		t.Fatal(err)
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyLogin := writeWSFile(t, task.CopyPath, "src/login.tsx", "new")
	if err := os.Chtimes(copyLogin, future, future); err != nil {
		t.Fatal(err)
	}
	teamCopyHashCalls.Store(0)
	finishCopyTask(t, a, task, "完成")
	if got, _ := os.ReadFile(srcLogin); string(got) != "new" {
		t.Fatalf("racy 文件的同大小改动未检出: %q", got)
	}
	// 副本侧与源侧的 racy 文件都要哈希，README 预筛命中。
	if got := teamCopyHashCalls.Load(); got != 2 {
		t.Fatalf("racy 应强制哈希 2 次（副本+源），实际 %d", got)
	}
}

// 旧 base.json（无 CreatedAtNs/ModTimeNs/Mode）兼容：退回全哈希，判定不变。
func TestCopyOldManifestFallsBackToFullHash(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	basePath := filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "base.json")
	raw, err := os.ReadFile(basePath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest teamCopyManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.CreatedAtNs = 0
	for rel, entry := range manifest.Files {
		entry.ModTimeNs = 0
		entry.Mode = 0
		manifest.Files[rel] = entry
	}
	body, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(basePath, body, 0o644); err != nil {
		t.Fatal(err)
	}

	writeWSFile(t, task.CopyPath, "src/login.tsx", "new")
	teamCopyHashCalls.Store(0)
	finishCopyTask(t, a, task, "完成")
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "new" {
		t.Fatalf("旧 manifest 下改动未应用: %q", got)
	}
	// 副本侧 2 个文件全哈希 + 源侧 login 哈希 = 3。
	if got := teamCopyHashCalls.Load(); got != 3 {
		t.Fatalf("旧 manifest 应全哈希 3 次，实际 %d", got)
	}
}

// 并行复制多文件：manifest 与副本内容都正确。
func TestCopyParallelManyFiles(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	for i := 0; i < 60; i++ {
		writeWSFile(t, ws, "pkg/"+string(rune('a'+i%6))+"/file"+itoa(i)+".txt",
			strings.Repeat("data", i+1))
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "大任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "base.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest teamCopyManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.CreatedAtNs == 0 {
		t.Fatal("manifest 应记录 CreatedAtNs")
	}
	if len(manifest.Files) != task.CopyFiles || task.CopyFiles < 60 {
		t.Fatalf("manifest 文件数不对: manifest=%d task=%d", len(manifest.Files), task.CopyFiles)
	}
	for rel, entry := range manifest.Files {
		if entry.Hash == "" || entry.ModTimeNs == 0 {
			t.Fatalf("条目缺哈希/mtime: %s %+v", rel, entry)
		}
		got, err := os.ReadFile(filepath.Join(task.CopyPath, filepath.FromSlash(rel)))
		if err != nil || int64(len(got)) != entry.Size {
			t.Fatalf("副本文件不对: %s err=%v size=%d want=%d", rel, err, len(got), entry.Size)
		}
	}
	finishCopyTask(t, a, task, "完成")
	if task.MergeStatus != TeamMergeApplied || len(task.ChangedFiles) != 0 {
		t.Fatalf("无改动任务状态不对: %+v", task)
	}
}

// diff.patch 覆盖修改/新增/删除/二进制/冲突标注，ChangedFiles 含全部。
func TestCopyDiffPatchContents(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	writeWSFile(t, ws, "conflict.txt", "base\n")
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "多处改动", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeWSFile(t, task.CopyPath, "src/login.tsx", "line1\nline2\n")
	writeWSFile(t, task.CopyPath, "added.txt", "hello\n")
	if err := os.Remove(filepath.Join(task.CopyPath, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "data.bin"), []byte{0, 1, 2, 0, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	writeWSFile(t, task.CopyPath, "conflict.txt", "member\n")
	writeWSFile(t, ws, "conflict.txt", "other\n")

	finishCopyTask(t, a, task, "完成")
	if task.MergeStatus != TeamMergeConflict {
		t.Fatalf("应有冲突: %+v", task)
	}
	for _, want := range []string{"added.txt", "conflict.txt", "data.bin", "README.md", "src/login.tsx"} {
		if !hasPath(task.ChangedFiles, want) {
			t.Fatalf("ChangedFiles 缺 %s: %v", want, task.ChangedFiles)
		}
	}
	diff := readDiffPatch(t, a, tm, task)
	for _, want := range []string{
		"# status: applied", "# status: conflict",
		"+hello", "-readme", "Binary files a/data.bin and b/data.bin differ",
		"--- /dev/null", "+++ /dev/null", "+line1", "-old",
	} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff.patch 缺 %q:\n%s", want, diff)
		}
	}
	// 冲突段是源 vs 副本两方对比。
	if !strings.Contains(diff, "-other") || !strings.Contains(diff, "+member") {
		t.Fatalf("冲突 diff 应为源 vs 副本:\n%s", diff)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "conflict.txt")); string(got) != "other\n" {
		t.Fatalf("冲突源文件被覆盖: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx")); string(got) != "line1\nline2\n" {
		t.Fatalf("无冲突的改动应已应用: %q", got)
	}
}

// 重命名识别：ChangedFiles 记一条 old -> new，diff 标注 rename，写回正确。
func TestCopyRenameDetection(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	writeWSFile(t, ws, "old-name.txt", "content\n")
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改名", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(task.CopyPath, "old-name.txt"),
		filepath.Join(task.CopyPath, "new-name.txt")); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if len(task.ChangedFiles) != 1 || task.ChangedFiles[0] != "old-name.txt -> new-name.txt" {
		t.Fatalf("重命名应记一条: %v", task.ChangedFiles)
	}
	if _, err := os.Stat(filepath.Join(ws, "old-name.txt")); !os.IsNotExist(err) {
		t.Fatalf("旧文件应已删除: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "new-name.txt")); string(got) != "content\n" {
		t.Fatalf("新文件内容不对: %q", got)
	}
	diff := readDiffPatch(t, a, tm, task)
	if !strings.Contains(diff, "rename from old-name.txt") ||
		!strings.Contains(diff, "rename to new-name.txt") {
		t.Fatalf("diff 应标注 rename:\n%s", diff)
	}
}

// 重跑应用幂等：冲突解决后重跑成功；新 diff 为空时不覆盖已有 diff.patch。
func TestCopyReapplyKeepsExistingDiff(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeWSFile(t, task.CopyPath, "src/login.tsx", "member")
	writeWSFile(t, ws, "src/login.tsx", "other")
	finishCopyTask(t, a, task, "完成")
	if task.MergeStatus != TeamMergeConflict {
		t.Fatalf("应先冲突: %+v", task)
	}
	before := readDiffPatch(t, a, tm, task)
	if before == "" || task.DiffStat == "" {
		t.Fatalf("冲突时应留 diff: stat=%q", task.DiffStat)
	}
	// 用户手动采用成员版本解决冲突，再重跑应用：源与副本已一致。
	writeWSFile(t, ws, "src/login.tsx", "member")
	a.applyTeamTaskCopy(tm, task)
	if task.MergeStatus != TeamMergeApplied || len(task.Conflicts) != 0 {
		t.Fatalf("重跑应成功: %+v", task)
	}
	if after := readDiffPatch(t, a, tm, task); after != before {
		t.Fatalf("新 diff 为空不应覆盖旧 diff.patch:\n旧:\n%s\n新:\n%s", before, after)
	}
	if task.DiffStat == "" {
		t.Fatal("保留旧 diff 时 DiffStat 不应被清空")
	}
	if _, err := os.Stat(task.CopyPath); !os.IsNotExist(err) {
		t.Fatalf("重跑成功后副本应清理: %v", err)
	}
}

// 应用写回保留副本文件的权限位（成员 chmod +x 后源文件也带执行位）。
func TestCopyApplyPreservesMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无执行位")
	}
	a, tm, leader, member, ws := copyTaskFixture(t)
	writeWSFile(t, ws, "run.sh", "echo old\n")
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改脚本", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyScript := writeWSFile(t, task.CopyPath, "run.sh", "echo new\n")
	if err := os.Chmod(copyScript, 0o755); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	info, err := os.Stat(filepath.Join(ws, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("写回后执行位丢了: %v", info.Mode())
	}
}

// shared 模式：stat 预筛 + touch 不误报，变化检测语义不变。
func TestSharedStatPrefilterAndTouch(t *testing.T) {
	a, tm, _, ws := sharedTaskFixture(t)
	writeWSFile(t, ws, "src/c.txt", "c")
	task, err := a.TeamTaskAssign(tm.ID, 1, 2, "改 a", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeWSFile(t, ws, "src/a.txt", "changed")
	now := time.Now()
	if err := os.Chtimes(filepath.Join(ws, "README.md"), now, now); err != nil {
		t.Fatal(err)
	}
	teamCopyHashCalls.Store(0)
	finishCopyTask(t, a, task, "done")
	if len(task.ChangedFiles) != 1 || task.ChangedFiles[0] != "src/a.txt" {
		t.Fatalf("touch 不应误报，变化清单不对: %v", task.ChangedFiles)
	}
	// a.txt（改了）与 README（touch）哈希确认，c.txt 预筛命中。
	if got := teamCopyHashCalls.Load(); got != 2 {
		t.Fatalf("shared 应只哈希 2 个文件，实际 %d", got)
	}
	if task.HashedFiles != 2 {
		t.Fatalf("HashedFiles 不对: %d", task.HashedFiles)
	}
}

// diff 单元：hunk 上下文、无结尾换行标记、大文件省略。
func TestTeamDiffUnits(t *testing.T) {
	oldLines, oldNoNL := splitDiffLines([]byte("a\nb\nc\nd\ne\nf\ng\n"))
	newLines, newNoNL := splitDiffLines([]byte("a\nb\nc\nD\ne\nf\ng"))
	ops := diffLineOps(oldLines, newLines)
	out := renderDiffHunks(ops, len(oldLines), len(newLines), oldNoNL, newNoNL)
	for _, want := range []string{"@@ -1,7 +1,7 @@", "-d", "+D", "\\ No newline at end of file"} {
		if !strings.Contains(out, want) {
			t.Fatalf("hunk 缺 %q:\n%s", want, out)
		}
	}
	if !isBinaryContent([]byte{'a', 0, 'b'}) || isBinaryContent([]byte("plain\n")) {
		t.Fatal("二进制检测不对")
	}

	// 超过单文件上限只记省略说明，不读内容。
	dir := t.TempDir()
	big := writeWSFile(t, dir, "big.txt", strings.Repeat("x", maxTeamDiffFileBytes+1))
	item := &teamApplyItem{
		rel: "big.txt", status: teamDiffStatusApplied,
		copyProbe: teamFileProbe{state: fileOK},
	}
	section, stat, added, removed := teamDiffSection(dir, dir, item)
	_ = big
	if !strings.Contains(section, "diff 省略") || !strings.Contains(stat, "diff 省略") ||
		added != 0 || removed != 0 {
		t.Fatalf("大文件应省略 diff: section=%q stat=%q +%d -%d", section, stat, added, removed)
	}
}
