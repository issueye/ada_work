package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyTaskFixture(t *testing.T) (*App, *Team, *Bot, *Bot, string) {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "login.tsx"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("readme"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: ws, LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	return a, tm, a.Bots[0], a.Bots[1], ws
}

func finishCopyTask(t *testing.T, a *App, task *TeamTask, text string) {
	t.Helper()
	s := a.SessionByID(task.SessionID)
	if s == nil {
		t.Fatal("任务会话不存在")
	}
	a.BotTurnDone(task.BotID, lastTurnID(s), text)
}

func TestCopyTaskAppliesChanges(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Isolation != TeamIsolationCopy || task.CopyPath == "" {
		t.Fatalf("copy 任务应有副本: %+v", task)
	}
	copyFile := filepath.Join(task.CopyPath, "src", "login.tsx")
	if err := os.WriteFile(copyFile, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "已修复")
	got, err := os.ReadFile(filepath.Join(ws, "src", "login.tsx"))
	if err != nil || string(got) != "new" {
		t.Fatalf("改动未应用: %s %v", got, err)
	}
	if task.MergeStatus != TeamMergeApplied || len(task.Conflicts) != 0 {
		t.Fatalf("应用状态不对: %+v", task)
	}
	if _, err := os.Stat(task.CopyPath); !os.IsNotExist(err) {
		t.Fatalf("成功应用后副本应清理: %v", err)
	}
}

func TestCopyTaskConflictKeepsSourceAndCopy(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "改登录页", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "src", "login.tsx"), []byte("member"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "login.tsx"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "已修复")
	got, _ := os.ReadFile(filepath.Join(ws, "src", "login.tsx"))
	if string(got) != "other" {
		t.Fatalf("冲突时不应覆盖源文件: %s", got)
	}
	if task.MergeStatus != TeamMergeConflict || len(task.Conflicts) != 1 ||
		task.Conflicts[0] != "src/login.tsx" {
		t.Fatalf("冲突状态不对: %+v", task)
	}
	if _, err := os.Stat(task.CopyPath); err != nil {
		t.Fatalf("冲突时应保留副本: %v", err)
	}
}

func TestCopyTaskOutOfScopeAndDelete(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "只改 src", "x", "", false, []string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "README.md"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(task.CopyPath, "src", "login.tsx")); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if got, _ := os.ReadFile(filepath.Join(ws, "README.md")); string(got) != "readme" {
		t.Fatalf("写集外改动不应应用: %s", got)
	}
	if len(task.OutOfScope) != 1 || task.OutOfScope[0] != "README.md" {
		t.Fatalf("OutOfScope 不对: %+v", task.OutOfScope)
	}
	if _, err := os.Stat(filepath.Join(ws, "src", "login.tsx")); !os.IsNotExist(err) {
		t.Fatalf("删除未应用: %v", err)
	}
	if task.MergeStatus != TeamMergeApplied {
		t.Fatalf("应用状态不对: %+v", task)
	}
}

func TestCopyTaskUsesTaskProcessWorkspace(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(TeamInput{Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	eng := &taskRecordingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = BotRunning, BotRunning
	task, err := a.TeamTaskAssign(tm.ID, 1, "小B", "改文件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if eng.startedTask != task.ID || eng.startedWS != task.CopyPath {
		t.Fatalf("StartTask 没拿到任务副本: %+v", eng)
	}
	if len(eng.sentWS) != 1 || eng.sentWS[0] != task.CopyPath {
		t.Fatalf("Send 没用任务副本 cwd: %+v", eng.sentWS)
	}
	if err := os.WriteFile(filepath.Join(task.CopyPath, "a.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if !eng.stoppedTask {
		t.Fatal("完成后应 StopTask")
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "a.txt")); string(got) != "new" {
		t.Fatalf("任务副本改动没应用: %s", got)
	}
}

type taskRecordingEngine struct {
	startedTask int
	startedWS   string
	sentWS      []string
	stoppedTask bool
}

func (e *taskRecordingEngine) Start(*Bot) error { return nil }
func (e *taskRecordingEngine) Stop(int) error   { return nil }
func (e *taskRecordingEngine) Send(b *Bot, turn int, text string, sessionID int) error {
	e.sentWS = append(e.sentWS, b.TaskWorkspace)
	return nil
}
func (e *taskRecordingEngine) Cancel(int, int) error { return nil }
func (e *taskRecordingEngine) Approve(int, string, bool, string) error {
	return nil
}
func (e *taskRecordingEngine) Close() error { return nil }
func (e *taskRecordingEngine) StartTask(b *Bot, taskID int) error {
	e.startedTask = taskID
	e.startedWS = b.TaskWorkspace
	return nil
}
func (e *taskRecordingEngine) StopTask(b *Bot, taskID int) error {
	e.stoppedTask = true
	return nil
}

func TestCopyTaskMaterializesMCPAndSkills(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	if err := os.MkdirAll(filepath.Join(ws, ".ada", "skills", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 机器人私有技能也要进副本:否则成员在任务里 skill_list 会少掉自己那份。
	botSkillDir := filepath.Join(BotSkillDir(ws, member.ID), "private-one")
	if err := os.MkdirAll(botSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botSkillDir, "SKILL.md"), []byte("# private"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".ada", "plugins", "project-status"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "mcp.json"), []byte(`{"servers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "skills", "demo", "SKILL.md"), []byte("# demo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "plugins", "project-status", "plugin.json"), []byte(`{"id":"project-status"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "物化", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(task.CopyPath, ".ada", "mcp.json")); err != nil || !strings.Contains(string(got), "servers") {
		t.Fatalf("MCP 没物化: %v %s", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(task.CopyPath, ".ada", "skills", "demo", "SKILL.md")); err != nil || string(got) != "# demo" {
		t.Fatalf("skills 没复制: %v %s", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(BotSkillDir(task.CopyPath, member.ID), "private-one", "SKILL.md")); err != nil || string(got) != "# private" {
		t.Fatalf("bot-skills 没复制: %v %s", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(task.CopyPath, ".ada", "plugins", "project-status", "plugin.json")); err != nil ||
		!strings.Contains(string(got), "project-status") {
		t.Fatalf(".ada/plugins 没复制: %v %s", err, got)
	}
}

func TestCopyTaskMergesPersonalMemory(t *testing.T) {
	a, tm, leader, member, _ := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "记忆", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	copyMem := filepath.Join(task.CopyPath, ".ada", "memory.json")
	if err := os.MkdirAll(filepath.Dir(copyMem), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyMem, []byte(`{"version":1,"records":[{"id":"a","text":"任务里的私人记忆","updatedAt":"2026-12-07T10:00:00Z"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	private, err := os.ReadFile(teamPersonalMemoryPath(tm, member.ID))
	if err != nil || !strings.Contains(string(private), "任务里的私人记忆") {
		t.Fatalf("个人记忆未合并: %v %s", err, private)
	}
}
