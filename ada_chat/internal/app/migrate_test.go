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

// TestMigrateMergesExistingMemory 守住「目标已有记忆」:按记录合并，不整文件覆盖。
func TestMigrateMergesExistingMemory(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	ws := t.TempDir()
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "leader", Workspace: ws},
		{ID: 2, Name: "成员", Workspace: ws},
	}}
	if _, err := a.SetOrchestration(1, OrchInput{Workspace: ws, Members: []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	writeLegacyFile(t, a.BotMemoryFile(2),
		`{"version":1,"records":[{"id":"new","text":"新记忆","updatedAt":"2026-12-02T10:00:00Z"}]}`)
	// 旧 .ada/team 私有记忆不再迁移(不兼容版),原文件保留不动。
	legacy := filepath.Join(ws, ".ada", "team", "memory", "private-2.json")
	writeLegacyFile(t, legacy,
		`{"version":1,"records":[{"id":"old","text":"旧记忆","updatedAt":"2026-12-01T10:00:00Z"}]}`)

	a.migrateLegacyHomes()

	raw, err := os.ReadFile(a.BotMemoryFile(2))
	if err != nil {
		t.Fatalf("读记忆失败: %v", err)
	}
	if !strings.Contains(string(raw), "新记忆") || strings.Contains(string(raw), "旧记忆") {
		t.Fatalf("旧团队私有记忆不应再合并进来: %s", raw)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("旧文件应保留: %v", err)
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
