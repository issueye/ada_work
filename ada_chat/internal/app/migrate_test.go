package app

// 老布局迁移的行为:旧 <项目目录>/.ada 下的技能/记忆/清单搬进家目录,
// 且「多个机器人共用一个目录」时不去抢共享清单。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeLegacyFile 在旧位置写一个文件(自动建目录)。
func writeLegacyFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateLegacyHomeForAloneBot 守住主路径:目录只归它,旧数据整批搬到家目录。
func TestMigrateLegacyHomeForAloneBot(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 3, Name: "小A", Workspace: ws}}}
	legacySkill := filepath.Join(ws, ".ada", "bot-skills", "3", "s1", "SKILL.md")
	writeLegacyFile(t, legacySkill, "---\nname: 旧技能\n---\n")
	writeLegacyFile(t, filepath.Join(ws, ".ada", "memory.json"), `{"records":[]}`)
	writeLegacyFile(t, filepath.Join(ws, ".ada", "tasks.json"), `[]`)
	writeLegacyFile(t, filepath.Join(ws, ".ada", "schedules.json"), `{"version":1,"tasks":[]}`)
	writeLegacyFile(t, filepath.Join(ws, ".ada", "mcp.json"), `{"servers":{}}`)

	a.migrateLegacyHomes()

	if _, err := os.Stat(filepath.Join(a.BotSkillDir(3), "s1", "SKILL.md")); err != nil {
		t.Fatalf("旧私有技能应搬到家目录: %v", err)
	}
	if _, err := os.Stat(a.BotMemoryFile(3)); err != nil {
		t.Fatalf("旧记忆应搬到家目录: %v", err)
	}
	if _, err := os.Stat(a.BotTasksFile(3)); err != nil {
		t.Fatalf("旧任务清单应搬到家目录: %v", err)
	}
	if _, err := os.Stat(a.BotSchedulesFile(3)); err != nil {
		t.Fatalf("旧定时任务应搬到家目录: %v", err)
	}
	if _, err := os.Stat(a.BotMCPFile(3)); err != nil {
		t.Fatalf("旧 MCP 配置应搬到家目录: %v", err)
	}
	// 只搬不复制:旧位置不再留着。
	if _, err := os.Stat(filepath.Join(ws, ".ada", "memory.json")); err == nil {
		t.Fatal("旧位置的文件搬家后应消失")
	}

	// 幂等:再跑一次不会把新数据弄坏。
	a.migrateLegacyHomes()
	if _, err := os.Stat(a.BotMemoryFile(3)); err != nil {
		t.Fatalf("二次迁移不该破坏文件: %v", err)
	}
}

// TestMigrateSkipsSharedWorkspace 守住「共用目录不抢数据」:两个机器人指向同一个
// 项目目录时,共享清单留在原处,只搬各自的私有技能。
func TestMigrateSkipsSharedWorkspace(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "甲", Workspace: ws},
		{ID: 2, Name: "乙", Workspace: ws},
	}}
	writeLegacyFile(t, filepath.Join(ws, ".ada", "bot-skills", "1", "s1", "SKILL.md"), "---\nname: 甲的技能\n---\n")
	writeLegacyFile(t, filepath.Join(ws, ".ada", "memory.json"), `{"records":[{"id":"m"}]}`)

	a.migrateLegacyHomes()

	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "s1", "SKILL.md")); err != nil {
		t.Fatalf("私有技能应搬走: %v", err)
	}
	if _, err := os.Stat(a.BotMemoryFile(1)); err == nil {
		t.Fatal("共用目录的记忆不该被某个机器人抢走")
	}
	if _, err := os.Stat(filepath.Join(ws, ".ada", "memory.json")); err != nil {
		t.Fatal("共用清单应留在原处")
	}
}

// TestMigrateTeamDir 守住团队:旧 .ada/team 整体进组家目录。
func TestMigrateTeamDir(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 1, Name: "组长", Workspace: ws}}}
	team, err := a.CreateTeam(TeamInput{Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	writeLegacyFile(t, filepath.Join(ws, ".ada", "team", "MEMORY.md"), "# 旧团队记忆\n")

	a.migrateLegacyHomes()

	if _, err := os.Stat(a.TeamMemoryMDFile(team.ID)); err != nil {
		t.Fatalf("旧团队目录应搬进组家目录: %v", err)
	}
}

// TestMigrateTeamMemoryAndMCP 守住团队里的两处老数据:
// 成员的个人记忆从 .ada/team/memory/private-<id>.json 分发到各自家目录,
// 组共享的 .ada/mcp.json 搬进组家目录。
func TestMigrateTeamMemoryAndMCP(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "组长", Workspace: ws},
		{ID: 2, Name: "成员", Workspace: ws},
	}}
	team, err := a.CreateTeam(TeamInput{Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	writeLegacyFile(t, filepath.Join(ws, ".ada", "team", "memory", "private-2.json"),
		`{"version":1,"records":[{"id":"m1","text":"成员的旧记忆","updatedAt":"2026-12-01T10:00:00Z"}]}`)
	writeLegacyFile(t, filepath.Join(ws, ".ada", "mcp.json"), `{"servers":{"fs":{"command":"npx"}}}`)

	a.migrateLegacyHomes()

	mem, err := os.ReadFile(a.BotMemoryFile(2))
	if err != nil || !strings.Contains(string(mem), "成员的旧记忆") {
		t.Fatalf("成员的个人记忆应搬到它自己的家目录: %v %s", err, mem)
	}
	if _, err := os.Stat(filepath.Join(a.TeamHome(team.ID), "memory", "private-2.json")); err == nil {
		t.Fatal("分发之后旧文件应消失")
	}
	mcp, err := os.ReadFile(a.TeamMCPFile(team.ID))
	if err != nil || !strings.Contains(string(mcp), "npx") {
		t.Fatalf("组 MCP 配置应搬进组家目录: %v %s", err, mcp)
	}
}

// TestMigrateMergesExistingMemory 守住「目标已有记忆」:按记录合并，不整文件覆盖。
func TestMigrateMergesExistingMemory(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "组长", Workspace: ws},
		{ID: 2, Name: "成员", Workspace: ws},
	}}
	if _, err := a.CreateTeam(TeamInput{Name: "组", Workspace: ws, LeaderID: 1, Members: []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	writeLegacyFile(t, a.BotMemoryFile(2),
		`{"version":1,"records":[{"id":"new","text":"新记忆","updatedAt":"2026-12-02T10:00:00Z"}]}`)
	writeLegacyFile(t, filepath.Join(ws, ".ada", "team", "memory", "private-2.json"),
		`{"version":1,"records":[{"id":"old","text":"旧记忆","updatedAt":"2026-12-01T10:00:00Z"}]}`)

	a.migrateLegacyHomes()

	raw, err := os.ReadFile(a.BotMemoryFile(2))
	if err != nil {
		t.Fatalf("读记忆失败: %v", err)
	}
	for _, want := range []string{"新记忆", "旧记忆"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("合并后应同时保留新旧记录(%s): %s", want, raw)
		}
	}
}

// TestMigrateSetsOneTimeNotice 守住界面提示:搬家后留一条一次性提示,取走即清空。
func TestMigrateSetsOneTimeNotice(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{{ID: 1, Name: "小A", Workspace: ws}}}
	writeLegacyFile(t, filepath.Join(ws, ".ada", "bot-skills", "1", "s1", "SKILL.md"), "---\nname: 旧技能\n---\n")
	a.migrateLegacyHomes()
	msg := a.TakeHomeNotice()
	if !strings.Contains(msg, "搬进家目录") || !strings.Contains(msg, a.HomeRoot()) {
		t.Fatalf("提示应说明搬了什么、搬到哪: %q", msg)
	}
	if again := a.TakeHomeNotice(); again != "" {
		t.Fatalf("提示只该出现一次: %q", again)
	}
}
