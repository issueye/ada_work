package app

// 统一记忆的宿主接入:作用域可见性、旧文件导入,以及「换成另一个实现」的入口。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/memory"
)

// memoryApp 造一个状态在临时目录的应用,并给两个机器人与一个项目组。
func memoryApp(t *testing.T) *App {
	t.Helper()
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}}
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}}); err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	return a
}

// TestMemoryScopesAndSearch 守住可见性:global 所有机器人可读、bot 私有、
// team 组内可见;中文按二元组也能命中。
func TestMemoryScopesAndSearch(t *testing.T) {
	a := memoryApp(t)
	m := a.Memory()
	if _, _, err := m.Write(memory.Global, "用户偏好中文回答", []string{"preference"}, 4, "user"); err != nil {
		t.Fatalf("写全局失败: %v", err)
	}
	if _, _, err := m.Write(memory.BotScope(1), "甲的私有事实", nil, 3, "agent"); err != nil {
		t.Fatalf("写 bot 失败: %v", err)
	}
	if _, _, err := m.Write(memory.LeaderScope(1), "组约定:接口先用 mock", nil, 3, "host"); err != nil {
		t.Fatalf("写 team 失败: %v", err)
	}

	if got, err := m.Search("中文", a.ScopesForBot(1), 30); err != nil || len(got) != 1 {
		t.Fatalf("甲应检索到全局记忆: %+v %v", got, err)
	}
	if got, _ := m.Search("私有", a.ScopesForBot(2), 30); len(got) != 0 {
		t.Fatalf("乙不该看到甲的私有记忆: %+v", got)
	}
	if got, _ := m.Search("mock", a.ScopesForBot(2), 30); len(got) != 1 {
		t.Fatalf("乙应看到组记忆: %+v", got)
	}
	if got, _ := m.Search("接口先用", a.ScopesForBot(1), 30); len(got) != 1 {
		t.Fatalf("中文短语应命中: %+v", got)
	}
	if got, _ := m.Search("中文", a.ScopesForBot(99), 30); len(got) != 1 {
		t.Fatalf("不存在的机器人也应能读 global: %+v", got)
	}
}

// TestMemoryImportsLegacyFiles 守住一次性导入:旧的每机器人/团队 JSON 进服务,
// scope 按目录推导;旧文件保持不动。
func TestMemoryImportsLegacyFiles(t *testing.T) {
	a := memoryApp(t)
	root := a.HomeRoot()
	botFile := filepath.Join(root, "bots", "1", "data", "memory.json")
	if err := os.MkdirAll(filepath.Dir(botFile), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"version":1,"records":[{"id":"old1","text":"旧偏好:回答要短","tags":["preference"],"importance":4,"scope":"user","createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}]}`
	if err := os.WriteFile(botFile, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	teamFile := filepath.Join(root, "teams", "1", "memory.json")
	if err := os.MkdirAll(filepath.Dir(teamFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(teamFile, []byte(`{"version":1,"records":[{"id":"t1","text":"组约定:先写测试"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	m := a.Memory()
	if got, _ := m.Search("回答要短", []string{string(memory.BotScope(1))}, 5); len(got) != 1 {
		t.Fatalf("机器人旧记忆应导入 bot 作用域: %+v", got)
	}
	// 旧项目组 teams/ 下的记忆不再导入(不兼容版),原文件保留。
	if got, _ := m.Search("先写测试", []string{string(memory.LeaderScope(1))}, 5); len(got) != 0 {
		t.Fatalf("旧团队记忆不应再导入: %+v", got)
	}
	if _, err := os.Stat(teamFile); err != nil {
		t.Fatalf("旧团队记忆文件不该被删除: %v", err)
	}
	if _, err := os.Stat(botFile); err != nil {
		t.Fatalf("旧文件不该被删除: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "memory.json")); err != nil {
		t.Fatalf("服务文件应已落盘: %v", err)
	}
	// 用同一路径重新构造一个本地实现,确认没有重复导入。
	reopened := memory.NewLocal(filepath.Join(root, "memory.json"), nil)
	if got, _ := reopened.Search("回答要短", []string{string(memory.BotScope(1))}, 5); len(got) != 1 {
		t.Fatalf("重新加载不应重复导入: %+v", got)
	}
}

// TestMemoryStoreIsReplaceable 守住「接口」:换一个实现后,宿主与调用方都走新实现。
func TestMemoryStoreIsReplaceable(t *testing.T) {
	a := memoryApp(t)
	replacement := &fakeStore{written: map[string]string{}}
	a.SetMemoryStore(replacement)
	if _, _, err := a.Memory().Write(memory.BotScope(1), "写在替换实现里", nil, 3, "agent"); err != nil {
		t.Fatalf("写入替换实现失败: %v", err)
	}
	if replacement.written["bot:1"] != "写在替换实现里" {
		t.Fatalf("应调用注入的 Store: %+v", replacement.written)
	}
	if _, err := os.Stat(filepath.Join(a.HomeRoot(), "memory.json")); err == nil {
		t.Fatal("注入实现后不应再创建本地快照")
	}
}

// fakeStore 是最小实现,只验证注入路径;未实现的方法返回空。
type fakeStore struct {
	written map[string]string
}

func (f *fakeStore) Search(string, []string, int) ([]memory.Record, error) { return nil, nil }
func (f *fakeStore) Write(scope memory.Scope, text string, tags []string, importance int, source string, meta ...map[string]string) (memory.Record, bool, error) {
	f.written[string(scope)] = text
	return memory.Record{ID: "x", Scope: scope, Text: text}, false, nil
}
func (f *fakeStore) Read(string) (memory.Record, bool, error) { return memory.Record{}, false, nil }
func (f *fakeStore) Update(string, string, []string, int) (memory.Record, error) {
	return memory.Record{}, nil
}
func (f *fakeStore) Forget(string) (bool, error)                         { return false, nil }
func (f *fakeStore) List(string, int, int) ([]memory.Record, int, error) { return nil, 0, nil }
func (f *fakeStore) Stats() (memory.Stats, error)                        { return memory.Stats{}, nil }

// TestMemoryRecordMetaPersists 守住团队记忆映射到统一记忆后所需的元数据：
// 随快照落盘、List 能带回，重复写同正文时合并而不是丢掉已有键。
func TestMemoryRecordMetaPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.json")
	m := memory.NewLocal(path, nil)
	rec, _, err := m.Write(memory.LeaderScope(1), "组约定：先写测试", []string{"约定"}, 5, "team_memory",
		map[string]string{"key": "k1", "botId": "7", "botName": "甲"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Meta["key"] != "k1" || rec.Meta["botId"] != "7" || rec.Meta["botName"] != "甲" {
		t.Fatalf("写入结果的 Meta 丢失: %+v", rec.Meta)
	}
	again, deduped, err := m.Write(memory.LeaderScope(1), "组约定：先写测试", []string{"约定", "新"}, 3, "team_memory",
		map[string]string{"botName": "乙"})
	if err != nil || !deduped || again.ID != rec.ID {
		t.Fatalf("同正文应合并为同一条: %+v %v %v", again, deduped, err)
	}
	if again.Meta["key"] != "k1" || again.Meta["botId"] != "7" || again.Meta["botName"] != "乙" {
		t.Fatalf("重复写应合并且保留未覆盖的元数据: %+v", again.Meta)
	}
	reopened := memory.NewLocal(path, nil)
	got, total, err := reopened.List(string(memory.LeaderScope(1)), 0, 0)
	if err != nil || total != 1 || len(got) != 1 || got[0].Meta["key"] != "k1" || got[0].Importance != 3 {
		t.Fatalf("Meta 应随统一快照持久化: %+v total=%d err=%v", got, total, err)
	}
}
