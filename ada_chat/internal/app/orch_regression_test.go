package app

// 批1核心层回归:成员可被多 leader 引用后的三条新语义——
// 多 leader 同成员并行 copy、shared 同成员串行+与自身会话互斥、
// 旧项目组 state 启动丢弃明示。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// multiLeaderFixture 造 leader1/leader3 共用成员2 的现场,两份编排各有基准目录。
func multiLeaderFixture(t *testing.T, isolation string) (*App, string, string) {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	ws1, ws2 := t.TempDir(), t.TempDir()
	for _, ws := range []string{ws1, ws2} {
		if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "leader甲", Workspace: t.TempDir()},
		{ID: 2, Name: "成员", Workspace: t.TempDir()},
		{ID: 3, Name: "leader乙", Workspace: t.TempDir()},
	}}
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: ws1, Members: []int{1, 2}, Isolation: isolation}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOrchestration(3, OrchInput{Workspace: ws2, Members: []int{3, 2}, Isolation: isolation}); err != nil {
		t.Fatal(err)
	}
	a.Engine = &recordingBotEngine{}
	for _, b := range a.Bots {
		b.State = BotRunning
	}
	return a, ws1, ws2
}

// TestMultiLeaderSameMemberParallelCopyTasks 守住:同一成员被两个 leader
// 引用时,两边的 copy 任务同时跑,副本/会话互不相同,结果分别应用回各自基准。
func TestMultiLeaderSameMemberParallelCopyTasks(t *testing.T) {
	a, ws1, ws2 := multiLeaderFixture(t, IsolationCopy)
	if got := a.LeadersOf(2); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("成员应同时在两个名单里: %v", got)
	}
	t1, err := a.BotTaskAssign(1, 2, "甲的任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := a.BotTaskAssign(3, 2, "乙的任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if t1.Status != BotTaskRunning || t2.Status != BotTaskRunning {
		t.Fatalf("多 leader 同成员 copy 任务应并行: %s %s", t1.Status, t2.Status)
	}
	if t1.CopyPath == "" || t2.CopyPath == "" || t1.CopyPath == t2.CopyPath {
		t.Fatalf("副本应互不相同: %q %q", t1.CopyPath, t2.CopyPath)
	}
	if t1.SessionID == 0 || t1.SessionID == t2.SessionID {
		t.Fatalf("任务会话应互不相同: %d %d", t1.SessionID, t2.SessionID)
	}
	if t1.Workspace != ws1 || t2.Workspace != ws2 {
		t.Fatalf("任务基准应取各自编排: %q %q", t1.Workspace, t2.Workspace)
	}
	// 进程键也不同:同成员的两个任务进程不能共用实例。
	clone1 := *a.BotByID(2)
	clone1.TaskID, clone1.TaskWorkspace, clone1.LeaderID = t1.ID, t1.CopyPath, 1
	clone2 := *a.BotByID(2)
	clone2.TaskID, clone2.TaskWorkspace, clone2.LeaderID = t2.ID, t2.CopyPath, 3
	if InstanceKey(&clone1) == InstanceKey(&clone2) {
		t.Fatalf("任务进程键应不同: %q", InstanceKey(&clone1))
	}

	if err := os.WriteFile(filepath.Join(t1.CopyPath, "a.txt"), []byte("from-1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t2.CopyPath, "a.txt"), []byte("from-3"), 0o644); err != nil {
		t.Fatal(err)
	}
	finishCopyTask(t, a, t1, "甲完成")
	if t2.Status != BotTaskRunning {
		t.Fatalf("甲的任务结束不应影响乙的: %s", t2.Status)
	}
	finishCopyTask(t, a, t2, "乙完成")
	if got, _ := os.ReadFile(filepath.Join(ws1, "a.txt")); string(got) != "from-1" {
		t.Fatalf("甲的基准应收到甲的结果: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(ws2, "a.txt")); string(got) != "from-3" {
		t.Fatalf("乙的基准应收到乙的结果: %q", got)
	}
}

// TestSharedTaskSerializesSameMemberAcrossLeaders 守住 shared 同成员串行:
// 写集不相交、基准不同也串行(成员只有一个常驻身份),前一个结束才启动下一个。
func TestSharedTaskSerializesSameMemberAcrossLeaders(t *testing.T) {
	a, _, _ := multiLeaderFixture(t, IsolationShared)
	t1, err := a.BotTaskAssign(1, 2, "甲的 shared", "x", "", false, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := a.BotTaskAssign(3, 2, "乙的 shared", "x", "", false, []string{"b.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if t1.Status != BotTaskRunning || t2.Status != BotTaskQueued {
		t.Fatalf("同成员 shared 应串行: %s %s", t1.Status, t2.Status)
	}
	finishCopyTask(t, a, t1, "甲完成")
	if t2.Status != BotTaskRunning {
		t.Fatalf("前一个 shared 结束后下一个应启动: %s", t2.Status)
	}
	finishCopyTask(t, a, t2, "乙完成")
	if t2.Status != BotTaskDone {
		t.Fatalf("乙的 shared 应完成: %+v", t2)
	}
}

// TestSharedTaskMutualExclusionWithOwnSession 守住 shared 与成员自身会话互斥:
// 自身会话生成中 shared 不启动、自身会话结束后启动;shared 跑着时自身会话
// 输入排队,任务结束后排空发出。
func TestSharedTaskMutualExclusionWithOwnSession(t *testing.T) {
	a, _, _ := multiLeaderFixture(t, IsolationShared)
	own := &Session{ID: 50, Title: "成员自己的对话", BotID: 2,
		Messages: []*Message{{ID: 51, Role: RoleAssistant, Text: "正在想", Streaming: true}}}
	a.Sessions = append(a.Sessions, own)
	a.ActiveID = own.ID

	task, err := a.BotTaskAssign(1, 2, "等互斥的 shared", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != BotTaskQueued {
		t.Fatalf("自身会话生成中 shared 不应启动: %s", task.Status)
	}
	a.BotTurnDone(2, 51, "想完了")
	if task.Status != BotTaskRunning {
		t.Fatalf("自身会话结束后 shared 应启动: %s", task.Status)
	}

	// shared 跑着时,成员自身会话的输入排队,不立刻发出。
	a.Draft = "排队的话"
	a.Send()
	if len(a.queuedTexts(own)) != 1 || a.queuedTexts(own)[0] != "排队的话" {
		t.Fatalf("shared 运行中自身输入应排队: %v", a.queuedTexts(own))
	}
	sentBefore := len(a.Engine.(*recordingBotEngine).sent)
	finishCopyTask(t, a, task, "任务完成")
	if len(a.queuedTexts(own)) != 0 {
		t.Fatalf("任务结束后自身队列应排空: %v", a.queuedTexts(own))
	}
	if len(a.Engine.(*recordingBotEngine).sent) <= sentBefore {
		t.Fatal("排空后应真的把排队消息发出去")
	}
	found := false
	for _, m := range own.Messages {
		if m.Role == RoleUser && m.Text == "排队的话" {
			found = true
		}
	}
	if !found {
		t.Fatalf("排队消息应进入自身会话: %+v", own.Messages)
	}
}

// TestLegacyTeamStateDiscardedWithNotice 守住不兼容升级:旧 teams/teamItems/
// 旧任务启动时备份原文件并明示丢弃计数,team: 记忆清除报条数,旧家目录
// teams/ 不删且明示路径;机器人与普通会话保留。
func TestLegacyTeamStateDiscardedWithNotice(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	restore := SetStatePath(statePath)
	defer restore()
	ws := t.TempDir()
	legacy := `{
  "version": 1,
  "nextId": 90,
  "activeId": 10,
  "bots": [
    {"id": 1, "name": "甲", "workspace": "` + ws + `", "teamId": 7},
    {"id": 2, "name": "乙", "workspace": "` + ws + `", "teamId": 7}
  ],
  "sessions": [
    {"id": 10, "title": "普通对话", "botId": 1, "teamId": 7},
    {"id": 11, "title": "任务 · 旧任务", "botId": 2, "teamId": 7, "taskId": 20}
  ],
  "teams": [{"id": 7, "name": "前端组", "workspace": "` + ws + `", "leaderId": 1}],
  "teamItems": [{"id": 1, "teamId": 7, "kind": "requirement", "title": "旧需求"}],
  "tasks": [{"id": 20, "teamId": 7, "botId": 2, "title": "旧任务", "status": "done"}]
}`
	if err := os.WriteFile(statePath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	// 旧家目录与旧 team: 记忆。
	home := filepath.Join(dir, HomeDirName)
	teamsDir := filepath.Join(home, "teams", "7")
	if err := os.MkdirAll(teamsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(teamsDir, "memory.json"), []byte(`{"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	memFile := filepath.Join(home, "memory.json")
	if err := os.WriteFile(memFile, []byte(`{"records":[
		{"id":"m1","scope":"team:7","text":"旧组记忆一","hash":"h1"},
		{"id":"m2","scope":"team:7","text":"旧组记忆二","hash":"h2"},
		{"id":"m3","scope":"bot:1","text":"保留的记忆","hash":"h3"}
	]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &App{}
	a.restore()

	if len(a.Bots) != 2 || len(a.Sessions) != 2 {
		t.Fatalf("机器人与会话应保留: bots=%d sessions=%d", len(a.Bots), len(a.Sessions))
	}
	if len(a.Tasks) != 0 {
		t.Fatalf("旧任务应丢弃: %+v", a.Tasks)
	}
	for _, s := range a.Sessions {
		if s.TaskID != 0 {
			t.Fatalf("旧任务会话应退回普通会话: %+v", s)
		}
	}
	notice := a.TakeLegacyNotice()
	for _, want := range []string{
		"旧项目组数据已丢弃", "项目组 1 个", "需求/问题登记 1 条", "旧任务 1 个",
		"state.json.bak-legacy-team-", "旧项目组家目录未删除:" + filepath.Join(home, "teams"),
		"team: 已清除 2 条",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("启动明示缺少 %q:\n%s", want, notice)
		}
	}
	if again := a.TakeLegacyNotice(); again != "" {
		t.Fatalf("明示只弹一次: %q", again)
	}
	backups, err := filepath.Glob(statePath + ".bak-legacy-team-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("应留一份旧 state 备份: %v %v", backups, err)
	}
	if raw, err := os.ReadFile(backups[0]); err != nil || !strings.Contains(string(raw), `"teams"`) {
		t.Fatalf("备份应是原文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(teamsDir, "memory.json")); err != nil {
		t.Fatalf("旧家目录不应被删除: %v", err)
	}
	records, total, err := a.Memory().List("", 0, 0)
	if err != nil || total != 1 || len(records) != 1 || string(records[0].Scope) != "bot:1" {
		t.Fatalf("team: 记忆应清除、其余保留: total=%d records=%+v err=%v", total, records, err)
	}
}
