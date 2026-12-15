package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/memory"
)

// TestTeamMemoryAddSearchForget 守住团队记忆已经落到统一 memory.Store 的 team 作用域：
// 写入不再产生旧的 team home/memory.json，pinned/key/作者等视图字段仍保留。
func TestTeamMemoryAddSearchForget(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.TeamMemoryAdd(team.ID, bots[0].ID, "登录页错误码统一用 4xxx", []string{"决策", "api"}, true, "decision-1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ID == "" || !rec.Pinned || rec.BotName != bots[0].Name {
		t.Fatalf("记录字段不对: %+v", rec)
	}
	stored, total, err := a.Memory().List(string(memory.TeamScope(team.ID)), 0, 0)
	if err != nil || total != 1 || len(stored) != 1 {
		t.Fatalf("统一记忆 team 作用域应有 1 条: total=%d recs=%+v err=%v", total, stored, err)
	}
	if stored[0].ID != rec.ID || stored[0].Importance != 5 || stored[0].Meta[teamMemoryMetaKey] != "decision-1" ||
		stored[0].Meta[teamMemoryMetaBotID] != "1" {
		t.Fatalf("统一记忆记录没有带上团队元数据: %+v", stored[0])
	}
	if _, err := os.Stat(a.TeamMemoryFile(team.ID)); !os.IsNotExist(err) {
		t.Fatalf("团队记忆不应再写旧的 team memory.json: %v", err)
	}
	if _, err := os.Stat(a.TeamMemoryMDFile(team.ID)); !os.IsNotExist(err) {
		t.Fatalf("团队记忆不应再写旧的 MEMORY.md: %v", err)
	}

	// 同 key 幂等。
	again, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "另一条内容", nil, false, "decision-1")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != rec.ID {
		t.Fatalf("同 key 应返回原记录: %s vs %s", again.ID, rec.ID)
	}
	if _, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "接口层先用 mock", []string{"决策"}, false, ""); err != nil {
		t.Fatal(err)
	}
	info, err := a.TeamMemoryList(team.ID, "4xxx", 10)
	if err != nil {
		t.Fatal(err)
	}
	if info.Count != 2 || len(info.Records) != 1 || info.Records[0].ID != rec.ID {
		t.Fatalf("搜索/列表不对: %+v", info)
	}
	if info.Revision != 2 {
		t.Fatalf("revision（兼容字段）应等于当前条数 2, got %d", info.Revision)
	}
	// 成员不能删别人的记录；leader 可以。
	if err := a.TeamMemoryForget(team.ID, bots[1].ID, rec.ID); err == nil {
		t.Fatal("非作者/非 leader 不应能删")
	}
	if err := a.TeamMemoryForget(team.ID, bots[0].ID, rec.ID); err != nil {
		t.Fatal(err)
	}
	info, _ = a.TeamMemoryList(team.ID, "", 10)
	if info.Count != 1 {
		t.Fatalf("删除后应剩 1 条: %+v", info)
	}
	if got, _ := a.Memory().Search("接口先用", []string{string(memory.TeamScope(team.ID))}, 10); len(got) != 1 {
		t.Fatalf("统一记忆的 Search 应能召回 team 作用域: %+v", got)
	}
	if digest := a.TeamMemoryDigest(team.ID); !strings.Contains(digest, "接口层先用 mock") {
		t.Fatalf("摘要缺少记录: %s", digest)
	}
	if p := a.BotMemoryFile(bots[0].ID); !strings.Contains(p, "memory.json") {
		t.Fatalf("个人记忆应落在机器人家目录: %s", p)
	}
	if dir := a.BotHome(bots[0].ID); dir != filepath.Join(a.HomeRoot(), "bots", "1") {
		t.Fatalf("家目录路径不对: %s", dir)
	}
}

// TestTeamMemoryListReadsUnifiedTeamScope 守住直接写进统一记忆的 team 记录也能被
// team_memory_* 和团队页看到：团队记忆不再有第二条存储路径。
func TestTeamMemoryListReadsUnifiedTeamScope(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := a.Memory().Write(memory.TeamScope(team.ID), "直接写入统一记忆的组约定", []string{"约定"}, 4, "host")
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.TeamMemoryList(team.ID, "", 10)
	if err != nil || info.Count != 1 || len(info.Records) != 1 || info.Records[0].ID != rec.ID {
		t.Fatalf("TeamMemoryList 应读统一记忆 team 作用域: %+v %v", info, err)
	}
	if got := a.TeamMemoryDigest(team.ID); !strings.Contains(got, "直接写入统一记忆的组约定") {
		t.Fatalf("摘要应从统一记忆取: %s", got)
	}
}

func TestTeamMemoryForgetByUser(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "普通成员写的记录", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.TeamMemoryForgetByUser(team.ID, rec.ID); err != nil {
		t.Fatal(err)
	}
	if info, _ := a.TeamMemoryList(team.ID, "", 10); info.Count != 0 {
		t.Fatalf("用户删除后应清空: %+v", info)
	}
	if got, _ := a.Memory().Search("普通成员写的记录", []string{string(memory.TeamScope(team.ID))}, 10); len(got) != 0 {
		t.Fatalf("统一记忆里也应删掉: %+v", got)
	}
}

// TestDeleteTeamCleansUnifiedTeamMemory 守住删除项目组不会把其 team 作用域记忆
// 留在记忆页：team scope 没有别的清理入口。
func TestDeleteTeamCleansUnifiedTeamMemory(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.TeamMemoryAdd(team.ID, bots[0].ID, "删组后不能残留的组约定", nil, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteTeam(team.ID); err != nil {
		t.Fatal(err)
	}
	got, total, err := a.Memory().List(string(memory.TeamScope(team.ID)), 0, 0)
	if err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("删除项目组应清理统一记忆 team 作用域: total=%d got=%+v err=%v", total, got, err)
	}
}

// TestTeamMemoryNonMemberAndLegacyFileIsIgnored 守住权限与「旧文件不是存储」：
// 旧 memory.json 即使损坏也不会影响运行，非成员不能写。
func TestTeamMemoryNonMemberAndLegacyFileIsIgnored(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.TeamHome(team.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.TeamMemoryFile(team.ID), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TeamMemoryList(team.ID, "", 10); err != nil {
		t.Fatalf("旧 memory.json 已不参与运行，损坏也不该报错: %v", err)
	}
	if _, err := a.TeamMemoryAdd(team.ID, 99, "x", nil, false, ""); err == nil {
		t.Fatal("非成员不能写团队记忆")
	}
}

// TestTeamMemoryMigratesLegacyFileOnce 守住升级路径：统一 memory.json 已经存在时，
// 旧 team memory 文件也会一次性补进统一记忆，并保留 pinned/key/作者；导入后不会反复重放。
func TestTeamMemoryMigratesLegacyFileOnce(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 先放一个已经存在的统一 memory.json，模拟 memory-helper 早就用起来了。
	store := memory.NewLocal(filepath.Join(a.HomeRoot(), "memory.json"), nil)
	if _, _, err := store.Write(memory.Global, "已有的全局记忆", nil, 4, "user"); err != nil {
		t.Fatal(err)
	}
	legacy := `{"version":1,"nextId":3,"records":[` +
		`{"id":"m-1","text":"旧团队约定：先写测试","tags":["约定"],"pinned":true,"key":"legacy-key",` +
		`"botId":1,"botName":"bota","createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}]}`
	if err := os.MkdirAll(a.TeamHome(team.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.TeamMemoryFile(team.ID), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := a.TeamMemoryList(team.ID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if info.Count != 1 || len(info.Records) != 1 {
		t.Fatalf("旧团队记忆应导进统一记忆: %+v", info)
	}
	rec := info.Records[0]
	if !rec.Pinned || rec.Key != "legacy-key" || rec.BotID != 1 || rec.BotName != "bota" {
		t.Fatalf("迁移应保留 pinned/key/作者: %+v", rec)
	}
	if got, _ := a.Memory().Search("先写测试", []string{string(memory.TeamScope(team.ID))}, 10); len(got) != 1 {
		t.Fatalf("迁移后的记录应能被统一记忆搜索到: %+v", got)
	}
	if got, _ := a.Memory().Search("已有的全局记忆", []string{string(memory.Global)}, 10); len(got) != 1 {
		t.Fatalf("迁移不应覆盖已有统一记忆: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(a.HomeRoot(), teamMemoryMigrationMarker)); err != nil {
		t.Fatalf("应留下一份迁移完成标记: %v", err)
	}
	// 标记存在后，即使旧文件多了一条，也不能再次导入。
	extra := `{"version":1,"records":[{"text":"后来才出现在旧文件里的记录"}]}`
	if err := os.WriteFile(a.TeamMemoryFile(team.ID), []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	a.importLegacyTeamMemories(a.Memory())
	if info, _ := a.TeamMemoryList(team.ID, "", 10); info.Count != 1 {
		t.Fatalf("迁移标记应防止反复导入: %+v", info)
	}
}
