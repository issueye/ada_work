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

// TestReadOnlyCopyTaskSkipsAudit 守住只读任务不回写、不审计副本：
// 副本里的系统缓存/临时文件不应变成「写集外」噪声。
func TestReadOnlyCopyTaskSkipsAudit(t *testing.T) {
	a, tm, leader, member, _ := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "只读任务", "x", "", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.CopyPath == "" {
		t.Fatal("只读任务也应有副本")
	}
	// 模拟成员在副本里写出的系统缓存路径（报告里的噪声来源）。
	junk := filepath.Join(task.CopyPath, "%SystemDrive%", "ProgramData", "Microsoft", "Windows", "Caches")
	if err := os.MkdirAll(junk, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(junk, "cversions.2.db"), []byte("cache"), 0o644); err != nil {
		t.Fatal(err)
	}

	finishCopyTask(t, a, task, "完成")
	if task.Status != TeamTaskDone {
		t.Fatalf("只读任务应正常完成: %+v", task)
	}
	if task.MergeStatus != TeamMergeNoChange || len(task.OutOfScope) != 0 {
		t.Fatalf("只读任务不应产生写集外审计: %+v", task)
	}
	if _, err := os.Stat(task.CopyPath); !os.IsNotExist(err) {
		t.Fatalf("只读任务的副本应被清理: %v", err)
	}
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

// TestCopyTaskExcludesAdaTmp 守住临时目录不是任务产物：既有/新写的 .ada_tmp 都不复制、
// 不回写、不报写集外；旧 .ada-tmp 也继续排除，防止升级前的残留混进交付。
func TestCopyTaskExcludesAdaTmp(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	for _, name := range []string{".ada_tmp", ".ada-tmp"} {
		dir := filepath.Join(ws, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "source.tmp"), []byte("source"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "临时文件不交付", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".ada_tmp", ".ada-tmp"} {
		if _, err := os.Stat(filepath.Join(task.CopyPath, name)); !os.IsNotExist(err) {
			t.Fatalf("副本不应复制既有临时目录 %s: %v", name, err)
		}
	}
	dir := filepath.Join(task.CopyPath, ".ada_tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scratch.tmp"), []byte("scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, task, "完成")
	if task.MergeStatus == TeamMergeConflict || len(task.OutOfScope) != 0 {
		t.Fatalf("临时文件不应成为改动/写集外: %+v", task)
	}
	if _, err := os.Stat(filepath.Join(ws, ".ada_tmp", "scratch.tmp")); !os.IsNotExist(err) {
		t.Fatalf("任务临时文件不应回写基准项目: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(ws, ".ada_tmp", "source.tmp")); err != nil || string(data) != "source" {
		t.Fatalf("基准项目原有临时文件不应被改动: %q %v", data, err)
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

func TestCopyTaskKeepsProjectPlugins(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	if err := os.MkdirAll(filepath.Join(ws, ".ada", "plugins", "project-status"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "plugins", "project-status", "plugin.json"), []byte(`{"id":"project-status"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "插件", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(task.CopyPath, ".ada", "plugins", "project-status", "plugin.json")); err != nil ||
		!strings.Contains(string(got), "project-status") {
		t.Fatalf("项目自带插件应进副本: %v %s", err, got)
	}
	// 家目录里的东西不复制进副本:任务进程直接读同一份家目录。
	if _, err := os.Stat(filepath.Join(task.CopyPath, ".ada", "skills")); err == nil {
		t.Fatal("家目录技能不该再复制进副本")
	}
}

// TestTaskMemoryStaysInBotHome 守住「个人记忆不跟着副本走」:
// 任务进程直接写家目录那份,结束后不需要读回合并。
func TestTaskMemoryStaysInBotHome(t *testing.T) {
	a, tm, leader, member, _ := copyTaskFixture(t)
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "记忆", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(task.CopyPath, ".ada", "memory.json")); err == nil {
		t.Fatal("个人记忆不该物化到副本")
	}
	if a.BotMemoryFile(member.ID) == "" || a.BotHome(member.ID) == "" {
		t.Fatal("成员应有个家目录")
	}
	finishCopyTask(t, a, task, "完成")
}

// TestCopyTaskKeepsProjectSkills 守住「项目自带技能要进副本」:任务进程在副本里跑,
// 项目 .ada/skills 不复制的话 skill_list 会少东西。
func TestCopyTaskKeepsProjectSkills(t *testing.T) {
	a, tm, leader, member, ws := copyTaskFixture(t)
	if err := os.MkdirAll(filepath.Join(ws, ".ada", "skills", "proj-one"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".ada", "skills", "proj-one", "SKILL.md"), []byte("# proj"), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := a.TeamTaskAssign(tm.ID, leader.ID, member.Name, "技能", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(task.CopyPath, ".ada", "skills", "proj-one", "SKILL.md")); err != nil || string(got) != "# proj" {
		t.Fatalf("项目自带技能应复制进副本: %v %s", err, got)
	}
}
