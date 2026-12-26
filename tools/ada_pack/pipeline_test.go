package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGitStatus(t *testing.T) {
	out := "# branch.oid abc\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +2 -3\n1 .M N... 100644 100644 100644 abc abc file.go\n? new.txt"
	g := parseGitStatus(out, "abc1234")
	if g.Branch != "main" || g.Upstream != "origin/main" || g.Ahead != 2 || g.Behind != 3 || g.Dirty != 2 || g.Commit != "abc1234" {
		t.Fatalf("git=%+v", g)
	}
	if !strings.Contains(g.Summary(), "↑2 ↓3") || !strings.Contains(g.Summary(), "脏 2") {
		t.Fatalf("summary=%q", g.Summary())
	}
	clean := parseGitStatus("# branch.head main", "abc1234")
	if clean.Dirty != 0 || !strings.Contains(clean.Summary(), "无上游") {
		t.Fatalf("clean=%+v %q", clean, clean.Summary())
	}
}

func gitInit(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "t@t"},
		{"config", "user.name", "t"},
		{"add", "-A"},
		{"commit", "-qm", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// 拉取段安全口径:脏工作区与无上游都拒绝,不动仓库。
func TestStagePullRefuses(t *testing.T) {
	root := fakeRepo(t)
	gitInit(t, root)
	cfg := Config{Root: root}
	// 无上游
	if _, err := stagePull(cfg, func(string) {}); err == nil || !strings.Contains(err.Error(), "无上游") {
		t.Fatalf("无上游应拒绝: %v", err)
	}
	// 脏工作区(先于上游检查)
	if err := os.WriteFile(filepath.Join(root, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := stagePull(cfg, func(string) {}); err == nil || !strings.Contains(err.Error(), "未提交") {
		t.Fatalf("脏工作区应拒绝: %v", err)
	}
}

// 流水线五段状态:拉取/更新关时 skipped,版本/编译/打包 ok,
// OnStage 与 Result.Stages 一致,manifest 带 stages。
func TestPipelineStagesSkipped(t *testing.T) {
	root := fakeRepo(t)
	// 编译段需要真模块:用 server 目标指向假 ada_go 会失败,
	// 这里只验到版本段——构造非法版本让版本段失败定位。
	var events []StageEvent
	cfg := Config{
		Root: root, Targets: []string{"server"}, Version: "bad",
		OnStage: func(ev StageEvent) { events = append(events, ev) },
	}
	_, err := Build(cfg, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "版本段失败") {
		t.Fatalf("应定位版本段失败: %v", err)
	}
	byID := map[StageID]StageState{}
	for _, ev := range events {
		byID[ev.ID] = ev.State
	}
	if byID[StagePull] != StageSkipped || byID[StageUpdate] != StageSkipped || byID[StageVersion] != StageFailed {
		t.Fatalf("stages=%v", byID)
	}
}

// 拉取/更新段只流式打日志、不带缓冲；Write 曾对 nil buf 解引用导致
// git pull 有输出时流水线直接 panic。
func TestLineWriterWithoutBuffer(t *testing.T) {
	var lines []string
	w := &lineWriter{log: func(s string) { lines = append(lines, s) }}
	p := []byte("Already up to date.\npartial")
	if n, err := w.Write(p); err != nil || n != len(p) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	w.flush()
	if len(lines) != 2 || lines[0] != "Already up to date." || lines[1] != "partial" {
		t.Fatalf("lines = %q", lines)
	}
}

func TestCheckExistingPieces(t *testing.T) {
	out := t.TempDir()
	bin := filepath.Join(out, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ada.exe"), []byte("x abc1234 y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ada_chat.exe"), []byte("x old9999 y"), 0o644); err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(checkExistingPieces(out, "windows", "abc1234"), " · ")
	for _, want := range []string{"ada 同批", "ada_chat 旧提交", "ada_pty 缺失"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes 缺 %q: %s", want, notes)
		}
	}
}

func TestModuleDirs(t *testing.T) {
	cfg := Config{Targets: []string{"desktop", "relay"}}
	dirs := strings.Join(cfg.moduleDirs(), ",")
	for _, want := range []string{"ada_go", "ada_chat", "plugins/ada_kako", "plugins/computer_use", "plugins/ada_index"} {
		if !strings.Contains(dirs, want) {
			t.Errorf("moduleDirs 缺 %s: %s", want, dirs)
		}
	}
}
