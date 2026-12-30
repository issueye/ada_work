package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// withStatePath 把状态文件换到临时路径；返回恢复函数。
// 同时关闭历史位置探测,避免把本机真实的 state.json 读进夹具。
func withStatePath(t *testing.T, path string) {
	t.Helper()
	old := statePath
	oldProbe := probeLegacy
	probeLegacy = false
	statePath = func() (string, error) { return path, nil }
	t.Cleanup(func() {
		statePath = old
		probeLegacy = oldProbe
	})
}

// TestRestoreFallsBackToBackup 守住「状态文件损坏时不静默空工作台」:
// 从 .bak 恢复,且下一次保存不能把损坏的主文件覆盖进唯一备份。
func TestRestoreFallsBackToBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)

	bak, err := json.Marshal(savedState{
		Version: stateSchema, NextID: 8,
		Bots:     []*Bot{{ID: 3, Name: "小张", Workspace: dir}},
		Sessions: []*Session{{ID: 4, BotID: 3, Title: "旧会话"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".bak", bak, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{ broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &App{}
	a.restore()
	if len(a.Bots) != 1 || a.Bots[0].Name != "小张" || len(a.Sessions) != 1 {
		t.Fatalf("应从备份恢复机器人与会话: bots=%d sessions=%d", len(a.Bots), len(a.Sessions))
	}
	// 重构 2 对账:从备份恢复后立即把修复后的投影写回主文件
	// （SaveState 不会把损坏主文件备份进 .bak,唯一备份不被覆盖）,
	// 主文件当场恢复健康,不等下一次操作。
	if !a.stateHealthy {
		t.Fatal("对账后主文件应已修复为健康")
	}
	if _, ok := readState(path); !ok {
		t.Fatal("对账后主文件应可解析")
	}

	// 再保存一次;备份仍不能被坏文件覆盖。
	if err := a.SaveState(); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	var kept savedState
	raw, err := os.ReadFile(path + ".bak")
	if err != nil || json.Unmarshal(raw, &kept) != nil || len(kept.Bots) != 1 {
		t.Fatalf("保存后备份应保持可用: %v %+v", err, kept)
	}
	if _, ok := readState(path); !ok {
		t.Fatal("保存后主文件应可解析")
	}
}

// TestRestoreMissingMainUsesBackup 守住主文件丢失但备份还在的场景(重新打包/换包后)。
func TestRestoreMissingMainUsesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	bak, _ := json.Marshal(savedState{
		Version: stateSchema, Bots: []*Bot{{ID: 2, Name: "通用助手", Workspace: dir}},
	})
	if err := os.WriteFile(path+".bak", bak, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.restore()
	if len(a.Bots) != 1 || a.Bots[0].Name != "通用助手" {
		t.Fatalf("主文件缺失时应回退到备份: %+v", a.Bots)
	}
}

// TestRestoreLegacyLocation 守住换包/换安装位置后的旧状态找回:默认位置没有文件时,
// 探测历史目录并把解析出的状态恢复到内存(下一次保存写到当前默认位置)。
func TestRestoreLegacyLocation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	// 这个用例本身就是验证历史位置探测,单独打开它。
	probeLegacy = true
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	legacy := filepath.Join(local, "ada_chat", "state.json")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	bak, _ := json.Marshal(savedState{
		Version: stateSchema, Bots: []*Bot{{ID: 5, Name: "旧位置机器人", Workspace: dir}},
	})
	if err := os.WriteFile(legacy, bak, 0o600); err != nil {
		t.Fatal(err)
	}

	a := &App{}
	a.restore()
	if len(a.Bots) != 1 || a.Bots[0].Name != "旧位置机器人" {
		t.Fatalf("应从历史位置恢复机器人: %+v", a.Bots)
	}
	// 保存后数据落到当前默认路径,旧位置保持只读来源。
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	if _, ok := readState(path); !ok {
		t.Fatal("保存后当前 state.json 应可解析")
	}
}

func TestSaveAndRestoreState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	workspace := filepath.Join(dir, "ws")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}

	app := &App{
		Bots: []*Bot{{
			ID: 3, Name: "小张", Description: "测试机器人", Instruction: "先读文件",
			Permission: PermissionReadOnly, Model: "replay", Workspace: workspace,
			Icon: "bot", Color: "#3366ff",
		}},
		Sessions: []*Session{{
			ID: 4, BotID: 3, Title: "你好", Preview: "读 a.txt",
			Messages: []*Message{
				{ID: 5, Role: RoleUser, Text: "读 a.txt", At: time.Now()},
				{ID: 6, Role: RoleAssistant, At: time.Now(), Streaming: true,
					Tools: []*ToolCall{{ID: "c1", Name: "read_file", State: ToolRunning}},
					Parts: []Part{{Kind: PartTool, ToolID: "c1"}}},
			},
		}},
		ActiveID: 4, Workspace: workspace, nextID: 7,
	}
	if err := app.SaveState(); err != nil {
		t.Fatalf("save: %v", err)
	}

	b := &App{}
	b.restore()
	if len(b.Bots) != 1 || len(b.Sessions) != 1 {
		t.Fatalf("恢复结果 = bots=%d sessions=%d", len(b.Bots), len(b.Sessions))
	}
	if got := b.Bots[0]; got.Name != "小张" || got.Workspace != workspace ||
		got.Permission != PermissionReadOnly ||
		got.State != BotStopped || got.PID != 0 {
		t.Errorf("机器人恢复不对: %+v", got)
	}
	if b.ActiveID != 4 || b.Workspace != workspace {
		t.Errorf("activeId/workspace 恢复不对: %d %q", b.ActiveID, b.Workspace)
	}
	// 重构 2:id 高水位不回退。落盘 NextID=7（id 7 已分配过但对应
	// 对象不在投影里）,恢复后 nextID 保持 7,下一条 id 是 8——
	// 复用 7 会与 run 日志旧轮次撞号。
	if b.nextID != 7 {
		t.Errorf("nextID 应保持高水位 7, got %d", b.nextID)
	}
	if got := b.id(); got != 8 {
		t.Errorf("下一条 id = %d, want 8", got)
	}
	m := b.Sessions[0].Messages[1]
	if m.Streaming {
		t.Error("流式消息恢复后应结束")
	}
	if len(m.Tools) != 1 || m.Tools[0].State != ToolFailed {
		t.Errorf("运行中的工具应记为中断: %+v", m.Tools)
	}
	if m.Text == "" {
		t.Error("中断的助手消息应有占位文本")
	}
}

func TestRestoreIgnoresCorruptState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.restore()
	if len(a.Bots) != 0 || len(a.Sessions) != 0 || a.nextID != 0 {
		t.Fatalf("坏文件不应恢复出状态: %+v", a)
	}
}

func TestNewBotSessionIsPersisted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)

	app := &App{
		Bots: []*Bot{{ID: 1, Name: "小张", Workspace: dir}},
		Sessions: []*Session{
			{
				ID: 2, BotID: 1, Title: "旧对话", Messages: []*Message{
					{ID: 3, Role: RoleUser, Text: "你好"},
				},
			},
		},
		ActiveID: 2, nextID: 3,
	}
	s, err := app.NewBotSession(1)
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if s.ID != 4 || s.BotID != 1 || app.ActiveID != 4 {
		t.Fatalf("新会话不对: %+v active=%d", s, app.ActiveID)
	}
	if len(app.Sessions) != 2 || app.Sessions[0].ID != 4 {
		t.Fatalf("新会话应排在最前: %+v", app.Sessions)
	}

	b := &App{}
	b.restore()
	if len(b.Sessions) != 2 || b.Sessions[0].ID != 4 || b.ActiveID != 4 {
		t.Fatalf("重启后新会话应仍在: %+v active=%d", b.Sessions, b.ActiveID)
	}
}

func TestRestoreMarksMissingWorkspace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)

	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: filepath.Join(dir, "gone")}}, nextID: 2}
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	b := &App{}
	b.restore()
	if len(b.Bots) != 1 {
		t.Fatalf("机器人应仍在: %+v", b.Bots)
	}
	if b.Bots[0].State != BotError || b.Bots[0].Err == "" {
		t.Errorf("缺失工作目录应标记为错误: state=%v err=%q", b.Bots[0].State, b.Bots[0].Err)
	}
}

// TestRestoreDiscardsLegacyCollabData 守住协作整删的旧数据口径:state 里
// 有旧编排/协作任务/任务会话时,启动先备份原文件(带时间戳)再明示丢弃,
// 任务会话与指向它的收件箱条目整条丢弃,普通机器人/会话不受影响。
func TestRestoreDiscardsLegacyCollabData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	raw := `{"version":1,"nextId":50,"activeId":10,` +
		`"bots":[{"id":1,"name":"甲","workspace":"` + dir + `","orchestration":{"members":[2]}}],` +
		`"sessions":[{"id":10,"botId":1,"title":"主会话","kind":"main"},` +
		`{"id":11,"botId":1,"title":"旧任务会话","taskId":7}],` +
		`"inbox":[{"key":"task:7","sessionId":11},{"key":"sub:1","sessionId":10}],` +
		`"teams":[{"id":1}],"tasks":[{"id":7,"title":"旧协作任务"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.restore()
	if len(a.Bots) != 1 || len(a.Sessions) != 1 || a.Sessions[0].ID != 10 {
		t.Fatalf("普通机器人/会话应保留、任务会话应丢弃: bots=%d sessions=%v", len(a.Bots), a.Sessions)
	}
	if len(a.Inbox) != 1 || a.Inbox[0].Key != "sub:1" {
		t.Fatalf("指向任务会话的收件箱条目应丢弃: %v", a.Inbox)
	}
	backups, err := filepath.Glob(path + ".bak-legacy-collab-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("应备份一份带时间戳的原状态文件: %v %v", backups, err)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || string(data) != raw {
		t.Fatalf("备份应是原文件全文: err=%v", err)
	}
	notice := a.TakeLegacyNotice()
	if notice == "" || !containsAll(notice, "已丢弃", "编排 1 个", "协作任务 1 个", "任务会话 1 条", backups[0]) {
		t.Fatalf("界面明示应含丢弃计数与备份路径: %q", notice)
	}
}
