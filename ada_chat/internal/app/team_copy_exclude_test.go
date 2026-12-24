package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 副本排除规则分层测试（O11 + CopyExclude + .gitignore）。

func writeWsFile(t *testing.T, ws, rel, body string) {
	t.Helper()
	p := filepath.Join(ws, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// excludeFixture 建一个只有 leader 的项目组，返回 app/组/工作区。
func excludeFixture(t *testing.T, in TeamInput) (*App, *Team, string) {
	t.Helper()
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	in.Name = "排除组"
	in.Workspace = ws
	in.LeaderID = 1
	in.Members = []int{1}
	tm, err := a.CreateTeam(in)
	if err != nil {
		t.Fatal(err)
	}
	return a, tm, ws
}

// makeCopy 直接造一份任务副本，返回副本目录。
func makeCopy(t *testing.T, a *App, tm *Team) string {
	t.Helper()
	task := &TeamTask{ID: 99}
	if err := a.createTeamTaskCopy(tm, task); err != nil {
		t.Fatal(err)
	}
	return task.CopyPath
}

func assertCopyHas(t *testing.T, dst, rel string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(dst, filepath.FromSlash(rel)))
	if want && err != nil {
		t.Fatalf("副本应包含 %s: %v", rel, err)
	}
	if !want && err == nil {
		t.Fatalf("副本不应包含 %s", rel)
	}
}

// TestCopyExcludesTiered 是 O11 验收：根层 dist/build/bin/target 排除，
// 子目录同名源码进副本；硬排除任意深度。
func TestCopyExcludesTiered(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{})
	for _, rel := range []string{
		"bin/tool", "dist/app.js", "build/out.o", "target/debug/app",
		"src/bin/keep.go", "cmd/x/build/keep.go", "src/dist/keep.txt",
		"node_modules/pkg/index.js", "src/node_modules/pkg/index.js",
		".venv/lib/x.py", "src/__pycache__/x.pyc", ".ada_tmp/scratch.txt",
		"src/main.go", "binfile.txt",
	} {
		writeWsFile(t, ws, rel, "x")
	}
	dst := makeCopy(t, a, tm)
	for _, rel := range []string{"bin/tool", "dist/app.js", "build/out.o", "target/debug/app",
		"node_modules/pkg/index.js", "src/node_modules/pkg/index.js",
		".venv/lib/x.py", "src/__pycache__/x.pyc", ".ada_tmp/scratch.txt"} {
		assertCopyHas(t, dst, rel, false)
	}
	for _, rel := range []string{"src/bin/keep.go", "cmd/x/build/keep.go", "src/dist/keep.txt",
		"src/main.go", "binfile.txt"} {
		assertCopyHas(t, dst, rel, true)
	}
}

// TestCustomCopyExclude 是 O11 验收：自定义规则、通配、取反捞回、
// 仅目录模式；外加校验（超限/绝对路径/.. /空模式）。
func TestCustomCopyExclude(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{CopyExclude: []string{
		"coverage", "!coverage/keep.txt", "packages/*/dist", "*.log", "docs/draft/",
	}})
	for _, rel := range []string{
		"coverage/lcov.info", "coverage/keep.txt", "packages/web/dist/app.js",
		"packages/web/src/app.ts", "debug.log", "src/trace.log", "src/main.go",
		"docs/draft/notes.md",
	} {
		writeWsFile(t, ws, rel, "x")
	}
	// docs/draft 是目录模式：同名文件不受影响（换个位置验证在 matcher 单测里）。
	dst := makeCopy(t, a, tm)
	assertCopyHas(t, dst, "coverage/lcov.info", false)
	assertCopyHas(t, dst, "coverage/keep.txt", true)
	assertCopyHas(t, dst, "packages/web/dist/app.js", false)
	assertCopyHas(t, dst, "packages/web/src/app.ts", true)
	assertCopyHas(t, dst, "debug.log", false)
	assertCopyHas(t, dst, "src/trace.log", false)
	assertCopyHas(t, dst, "docs/draft/notes.md", false)
	assertCopyHas(t, dst, "src/main.go", true)

	// 校验：超 64 条、绝对路径、.. 段、空模式都拒绝。
	tooMany := make([]string, MaxCopyExcludes+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("dir%d", i)
	}
	for _, bad := range [][]string{
		tooMany, {"/abs/path"}, {"C:\\abs"}, {"../escape"}, {"a/../b"}, {""}, {"!"}, {"  "},
	} {
		if _, err := validateTeamCopyExclude(bad); err == nil {
			t.Fatalf("非法规则应被拒绝: %q", bad)
		}
	}
	// 创建/更新入口同样校验，且更新被拒时不留半成品。
	if _, err := a.UpdateTeam(tm.ID, TeamInput{
		Name: tm.Name, CopyExclude: []string{"../x"}, CopyExcludeSet: true,
	}); err == nil {
		t.Fatal("更新非法规则应报错")
	}
	if len(tm.CopyExclude) != 5 {
		t.Fatalf("被拒的更新不应改动原规则: %v", tm.CopyExclude)
	}
	// 传空列表清空（CopyExcludeSet 区分没传与清空）。
	if _, err := a.UpdateTeam(tm.ID, TeamInput{
		Name: tm.Name, CopyExclude: nil, CopyExcludeSet: true,
	}); err != nil {
		t.Fatal(err)
	}
	if len(tm.CopyExclude) != 0 {
		t.Fatalf("清空后应无规则: %v", tm.CopyExclude)
	}
}

// TestApplyIgnoresGeneratedFiles 是 O11 验收：副本里生成目录的变化
// 归「忽略」——不应用、不计越界、不进 ChangedFiles、不阻止清理，只报计数。
func TestApplyIgnoresGeneratedFiles(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.ID, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := task.CopyPath
	writeWsFile(t, copyPath, "src/login.tsx", "new")
	writeWsFile(t, copyPath, "dist/out.js", "bundle")
	writeWsFile(t, copyPath, "dist/assets/chunk.js", "chunk")
	writeWsFile(t, copyPath, "node_modules/pkg/index.js", "dep")
	writeWsFile(t, copyPath, "build/gen.go", "gen")
	writeWsFile(t, copyPath, "debug.tmp", "tmp") // 不在排除路径：正常新增应用
	finishCopyTask(t, a, task, "完成")

	if task.MergeStatus != TeamMergeApplied {
		t.Fatalf("应成功应用: %+v", task)
	}
	if len(task.OutOfScope) != 0 || len(task.Conflicts) != 0 {
		t.Fatalf("生成文件不应记越界/冲突: out=%v conflicts=%v", task.OutOfScope, task.Conflicts)
	}
	// dist、node_modules、build 各在边界记 1，dist 里两个文件不重复计。
	if task.IgnoredFiles != 3 {
		t.Fatalf("忽略计数应为 3: %d", task.IgnoredFiles)
	}
	for _, rel := range task.ChangedFiles {
		if strings.HasPrefix(rel, "dist/") || strings.HasPrefix(rel, "node_modules/") ||
			strings.HasPrefix(rel, "build/") {
			t.Fatalf("ChangedFiles 不应含生成文件: %v", task.ChangedFiles)
		}
	}
	if _, err := os.Stat(copyPath); !os.IsNotExist(err) {
		t.Fatalf("忽略不应阻止副本清理: %v", err)
	}
	assertCopyHas(t, ws, "dist/out.js", false)
	assertCopyHas(t, ws, "node_modules/pkg/index.js", false)
	assertCopyHas(t, ws, "debug.tmp", true)
	body, err := os.ReadFile(filepath.Join(a.TeamTaskDir(tm.ID, task.ID), "result.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "忽略 3 个生成文件/目录") {
		t.Fatalf("result.md 应报忽略计数:\n%s", body)
	}
}

// gitRepoFixture 在 ws 里建 git 仓库并提交 tracked 文件。
func gitRepoFixture(t *testing.T, ws string, tracked map[string]string) {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("环境无 git，跳过 gitignore 真仓库测试")
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(gitPath, append([]string{"-C", ws}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	for rel, body := range tracked {
		writeWsFile(t, ws, rel, body)
	}
	// 逐个强制 add：被 .gitignore 忽略的文件用 add -A 进不了 index，
	// 而「已跟踪但被忽略」正是要测的现场。
	for rel := range tracked {
		run("add", "-f", "--", rel)
	}
	run("commit", "-q", "-m", "init")
}

// TestGitignoreExcludesUntracked 覆盖 gitignore 基本语义：按名、锚定、
// 仅目录、**、取反；已跟踪文件与 .env 受保护。
func TestGitignoreExcludesUntracked(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{})
	gitRepoFixture(t, ws, map[string]string{
		".gitignore":  "*.log\nbuild-output/\n/root-only.txt\ntemp/**\n!important.log\n.env\n.env.*\n",
		"tracked.log": "tracked",
		"src/main.go": "main",
	})
	for _, rel := range []string{
		"debug.log", "src/trace.log", "important.log", "build-output/app.js",
		"root-only.txt", "sub/root-only.txt", "temp/a/b.txt",
		".env", ".env.local", "notes.txt",
	} {
		writeWsFile(t, ws, rel, "x")
	}
	dst := makeCopy(t, a, tm)
	for _, rel := range []string{"debug.log", "src/trace.log", "build-output/app.js",
		"root-only.txt", "temp/a/b.txt"} {
		assertCopyHas(t, dst, rel, false)
	}
	// important.log 取反捞回；tracked.log 已跟踪受保护；.env* 受保护。
	for _, rel := range []string{"important.log", "tracked.log", "sub/root-only.txt",
		".env", ".env.local", "notes.txt", "src/main.go", ".gitignore"} {
		assertCopyHas(t, dst, rel, true)
	}
}

// TestGitignoreNestedAndTrackedInIgnoredDir 覆盖嵌套 .gitignore 优先级
// 与「被忽略目录里的已跟踪文件仍进副本」。
func TestGitignoreNestedAndTrackedInIgnoredDir(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{})
	gitRepoFixture(t, ws, map[string]string{
		".gitignore":         "*.tmp\ngen/\n",
		"sub/.gitignore":     "!keep.tmp\n/only.txt\n",
		"gen/tracked.txt":    "tracked",
		"sub/main.go":        "main",
		"other/.gitignore":   "",
		"other/placeholder":  "x",
		"sub/deep/.gitkeep":  "",
		"gen2/placeholder":   "x",
		"sub2/placeholder":   "x",
		"deep/placeholder":   "x",
		"other2/placeholder": "x",
	})
	for _, rel := range []string{
		"sub/keep.tmp", "sub/x.tmp", "other/keep.tmp",
		"sub/only.txt", "sub/deep/only.txt", "only.txt",
		"gen/untracked.txt", "gen/.env",
	} {
		writeWsFile(t, ws, rel, "x")
	}
	dst := makeCopy(t, a, tm)
	// 深层取反覆盖浅层 *.tmp；other/ 没有取反仍排除。
	assertCopyHas(t, dst, "sub/keep.tmp", true)
	assertCopyHas(t, dst, "sub/x.tmp", false)
	assertCopyHas(t, dst, "other/keep.tmp", false)
	// 嵌套锚定 /only.txt 只管 sub/only.txt。
	assertCopyHas(t, dst, "sub/only.txt", false)
	assertCopyHas(t, dst, "sub/deep/only.txt", true)
	assertCopyHas(t, dst, "only.txt", true)
	// gen/ 被忽略，但已跟踪文件与 .env 影子下探捞回，未跟踪的排除。
	assertCopyHas(t, dst, "gen/tracked.txt", true)
	assertCopyHas(t, dst, "gen/.env", true)
	assertCopyHas(t, dst, "gen/untracked.txt", false)
}

// TestGitignoreLayerDisabledWithoutGit 覆盖：非 git 目录不生效、
// git 不可用时整层失效、开关关时不生效。
func TestGitignoreLayerDisabledWithoutGit(t *testing.T) {
	// 非 git 目录：有 .gitignore 文件也不生效。
	a, tm, ws := excludeFixture(t, TeamInput{})
	writeWsFile(t, ws, ".gitignore", "*.log\n")
	writeWsFile(t, ws, "debug.log", "x")
	writeWsFile(t, ws, "main.go", "x")
	dst := makeCopy(t, a, tm)
	assertCopyHas(t, dst, "debug.log", true)

	// git 仓库但 git 命令失败（注入替身）：整层失效，不裸丢文件。
	a2, tm2, ws2 := excludeFixture(t, TeamInput{})
	gitRepoFixture(t, ws2, map[string]string{".gitignore": "*.log\n", "main.go": "x"})
	writeWsFile(t, ws2, "debug.log", "x")
	orig := teamGitTrackedFiles
	teamGitTrackedFiles = func(string) ([]string, error) {
		return nil, fmt.Errorf("git 不可用（测试替身）")
	}
	defer func() { teamGitTrackedFiles = orig }()
	dst2 := makeCopy(t, a2, tm2)
	assertCopyHas(t, dst2, "debug.log", true)
	teamGitTrackedFiles = orig

	// 开关关：gitignore 不生效。
	off := false
	a3, tm3, ws3 := excludeFixture(t, TeamInput{CopyUseGitignore: &off})
	gitRepoFixture(t, ws3, map[string]string{".gitignore": "*.log\n", "main.go": "x"})
	writeWsFile(t, ws3, "debug.log", "x")
	dst3 := makeCopy(t, a3, tm3)
	assertCopyHas(t, dst3, "debug.log", true)
	if tm3.CopyGitignoreEnabled() {
		t.Fatal("开关关时 CopyGitignoreEnabled 应为 false")
	}
}

// TestCopyExcludeNegationPriority 覆盖优先级：CopyExclude 取反覆盖
// 根层默认与 .gitignore，但覆盖不了硬排除；CopyExclude 显式排除
// 已跟踪文件与 .env 仍然有效。
func TestCopyExcludeNegationPriority(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{CopyExclude: []string{
		"!dist", "!node_modules", "!secret.txt", "tracked.log", ".env",
	}})
	gitRepoFixture(t, ws, map[string]string{
		".gitignore":  "secret.txt\n",
		"tracked.log": "tracked",
		"main.go":     "x",
	})
	for _, rel := range []string{
		"dist/app.js", "node_modules/pkg/index.js", "secret.txt", ".env",
	} {
		writeWsFile(t, ws, rel, "x")
	}
	dst := makeCopy(t, a, tm)
	assertCopyHas(t, dst, "dist/app.js", true)                // 取反覆盖根层默认
	assertCopyHas(t, dst, "node_modules/pkg/index.js", false) // 硬排除救不回
	assertCopyHas(t, dst, "secret.txt", true)                 // 取反覆盖 gitignore
	assertCopyHas(t, dst, "tracked.log", false)               // 显式排除已跟踪
	assertCopyHas(t, dst, ".env", false)                      // 显式排除 .env
}

// TestGitignoreDoesNotBreakAdaInjection 覆盖 .gitignore 忽略 .ada/ 时
// 技能注入照常。
func TestGitignoreDoesNotBreakAdaInjection(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{})
	gitRepoFixture(t, ws, map[string]string{
		".gitignore": ".ada/\n",
		"main.go":    "x",
	})
	writeWsFile(t, ws, ".ada/skills/demo/SKILL.md", "skill")
	writeWsFile(t, ws, ".ada/plugins/demo/plugin.json", "{}")
	dst := makeCopy(t, a, tm)
	assertCopyHas(t, dst, ".ada/skills/demo/SKILL.md", true)
	assertCopyHas(t, dst, ".ada/plugins/demo/plugin.json", true)
}

// TestSharedModeExclusions 覆盖 shared 基线/变化检测同样走排除判定。
func TestSharedModeExclusions(t *testing.T) {
	a, tm, ws := excludeFixture(t, TeamInput{
		Isolation: TeamIsolationShared, CopyExclude: []string{"coverage"},
	})
	writeWsFile(t, ws, "src/main.go", "old")
	writeWsFile(t, ws, "dist/out.js", "old")
	writeWsFile(t, ws, "coverage/lcov.info", "old")
	writeWsFile(t, ws, "src/bin/keep.go", "old")
	task := &TeamTask{ID: 7}
	if err := a.snapshotSharedTaskBase(tm, task); err != nil {
		t.Fatal(err)
	}
	writeWsFile(t, ws, "src/main.go", "new")
	writeWsFile(t, ws, "dist/out.js", "changed")
	writeWsFile(t, ws, "coverage/lcov.info", "changed")
	writeWsFile(t, ws, "src/bin/keep.go", "changed")
	a.checkSharedTaskChanges(tm, task)
	joined := strings.Join(task.ChangedFiles, ",")
	if !strings.Contains(joined, "src/main.go") || !strings.Contains(joined, "src/bin/keep.go") {
		t.Fatalf("真实变化应被检出: %v", task.ChangedFiles)
	}
	if strings.Contains(joined, "dist/") || strings.Contains(joined, "coverage/") {
		t.Fatalf("排除路径变化不应计入: %v", task.ChangedFiles)
	}
}

// TestCopyExcludeOldStateCompat 覆盖旧 state.json 无新字段时默认开
// gitignore、无自定义规则；bundle 往返带上新字段。
func TestCopyExcludeOldStateCompat(t *testing.T) {
	var tm Team
	if err := json.Unmarshal([]byte(`{"id":1,"name":"旧组","workspace":"/tmp/x"}`), &tm); err != nil {
		t.Fatal(err)
	}
	if !tm.CopyGitignoreEnabled() || len(tm.CopyExclude) != 0 {
		t.Fatalf("旧数据应默认开 gitignore 且无自定义规则: %+v", tm)
	}

	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{nextID: 10, Bots: []*Bot{{ID: 3, Name: "组员", Workspace: t.TempDir()}}}
	off := false
	team, err := a.CreateTeam(TeamInput{
		Name: "导出组", Workspace: t.TempDir(), LeaderID: 3, Members: []int{3},
		CopyExclude: []string{"coverage", "!dist"}, CopyUseGitignore: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "导出组.adateam")
	man, err := a.ExportTeam(team.ID, dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Team.CopyExclude) != 2 || man.Team.CopyUseGitignore == nil || *man.Team.CopyUseGitignore {
		t.Fatalf("bundle 应带排除设置: %+v", man.Team)
	}
	imported, err := a.ImportTeam(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.CopyExclude) != 2 || imported.CopyExclude[0] != "coverage" ||
		imported.CopyGitignoreEnabled() {
		t.Fatalf("导入后排除设置应还原: %+v", imported)
	}
}

// TestExcludeMatcherPatterns 是判定器单元测试：**、仅目录、锚定与按名。
func TestExcludeMatcherPatterns(t *testing.T) {
	m := &teamExcludeMatcher{}
	for _, raw := range []string{"a/**/b.txt", "docs/draft/", "/root.txt", "keep"} {
		p, err := compileExcludePattern(raw, "", true)
		if err != nil {
			t.Fatal(err)
		}
		m.copyPatterns = append(m.copyPatterns, p)
	}
	cases := []struct {
		rel     string
		isDir   bool
		exclude bool
	}{
		{"a/b.txt", false, true},
		{"a/x/y/b.txt", false, true},
		{"x/a/b.txt", false, false},  // 锚定不匹配深层
		{"docs/draft", false, false}, // 仅目录模式不排除同名文件
		{"docs/draft", true, true},
		{"docs/draft/notes.md", false, true},
		{"root.txt", false, true},
		{"sub/root.txt", false, false},
		{"keep", false, true}, // 按名任意层级（含根文件）
		{"sub/keep", false, true},
		{"sub/keep/x.txt", false, true}, // 祖先命中整棵排除
		{"bin", false, false},           // 根层默认只管目录
		{"bin", true, true},
		{"src/bin", true, false},
		{"node_modules", false, false}, // 硬排除只管目录
		{"node_modules", true, true},
	}
	for _, c := range cases {
		if got := m.excluded(c.rel, c.isDir); got != c.exclude {
			t.Errorf("excluded(%q, dir=%v) = %v, want %v", c.rel, c.isDir, got, c.exclude)
		}
	}
}
