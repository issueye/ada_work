package app

// 项目组包的导出/导入:资料与家目录往返,敏感信息与运行时数据不进包。

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTeamBundleRoundTrip 守住导出→导入:资料、组技能、团队记忆都回来;
// MCP 配置、tasks/、copies/、成员都不进包。
func TestTeamBundleRoundTrip(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{nextID: 10, Bots: []*Bot{{ID: 3, Name: "组员", Workspace: t.TempDir()}}}
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Description: "登录页与接口层", Workspace: t.TempDir(),
		LeaderID: 3, Members: []int{3}, Icon: "bot", Color: "#123456",
		Isolation: TeamIsolationShared,
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	home := a.TeamHome(team.ID)
	writeSkill(t, filepath.Join(home, "skills", "team-one"), "---\nname: 组技能\n---\n")
	if _, err := a.TeamMemoryAdd(team.ID, 3, "接口先用 mock", []string{"约定"}, true, "bundle-key"); err != nil {
		t.Fatalf("写统一团队记忆失败: %v", err)
	}
	// 老版本遗留的 team home memory.json 已不是事实来源：包里应导出统一记忆，
	// 不能导出这份陈旧文件。
	if err := os.WriteFile(a.TeamMemoryFile(team.ID), []byte(`{"version":1,"records":[{"text":"陈旧旧文件"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 运行时数据与可能含 token 的配置:家目录里有,但不进包。
	if err := os.MkdirAll(filepath.Join(home, "copies", "task-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "copies", "task-1", "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(`{"servers":{"s":{"env":{"TOKEN":"t"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "前端组.adateam")
	man, err := a.ExportTeam(team.ID, dst)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	if man.Team.Name != "前端组" || man.Team.Description != "登录页与接口层" || man.Team.Isolation != TeamIsolationShared || !man.Team.SharePlugins {
		t.Fatalf("清单资料不对: %+v", man.Team)
	}
	if man.Skills != 1 || man.MemorySize <= 0 {
		t.Fatalf("统计不对: skills=%d mem=%d", man.Skills, man.MemorySize)
	}

	names := zipNames(t, dst)
	for _, want := range []string{
		"manifest.json", "files/memory.json", "files/MEMORY.md",
		"files/skills/team-one/SKILL.md",
	} {
		if !names[want] {
			t.Fatalf("包里缺少 %s: %v", want, names)
		}
	}
	for name := range names {
		if strings.Contains(name, "copies") || strings.Contains(name, "mcp.json") {
			t.Fatalf("运行时数据或 MCP 配置不该进包: %s", name)
		}
	}
	if body := zipEntryText(t, dst, "files/memory.json"); !strings.Contains(body, "接口先用 mock") ||
		strings.Contains(body, "陈旧旧文件") {
		t.Fatalf("项目组包应从统一记忆导出，而不是旧的 team home 文件: %s", body)
	}
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		rc, oerr := f.Open()
		if oerr != nil {
			t.Fatal(oerr)
		}
		var raw map[string]any
		if derr := json.NewDecoder(rc).Decode(&raw); derr != nil {
			t.Fatalf("清单不是合法 JSON: %v", derr)
		}
		_ = rc.Close()
		if raw["format"] != TeamBundleFormat {
			t.Fatalf("格式标记不对: %v", raw["format"])
		}
	}
	_ = zr.Close()

	// 导入:新组(空成员)、新家目录;资料与技能回来。
	imported, err := a.ImportTeam(dst)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if imported.Name != "前端组 2" {
		t.Fatalf("重名导入应加序号,得到 %q", imported.Name)
	}
	if imported.Description != "登录页与接口层" || imported.Isolation != TeamIsolationShared || !imported.SharePlugins {
		t.Fatalf("导入的资料不对: %+v", imported)
	}
	if len(imported.Members) != 0 || imported.LeaderID != 0 {
		t.Fatalf("导入的项目组应是空组(成员自己入组): %+v", imported.Members)
	}
	if _, err := os.Stat(filepath.Join(a.TeamSkillDir(imported.ID), "team-one", "SKILL.md")); err != nil {
		t.Fatalf("组技能没有还原: %v", err)
	}
	if _, err := os.Stat(a.TeamMemoryFile(imported.ID)); !os.IsNotExist(err) {
		t.Fatalf("导入后不应重新生成旧 team memory.json: %v", err)
	}
	info, err := a.TeamMemoryList(imported.ID, "", 10)
	if err != nil || info.Count != 1 || len(info.Records) != 1 || info.Records[0].Text != "接口先用 mock" ||
		!info.Records[0].Pinned || info.Records[0].Key != "bundle-key" {
		t.Fatalf("团队记忆应还原到统一记忆 team 作用域: %+v %v", info, err)
	}
	// 导入的项目目录是新建的,不复用原组目录。
	if imported.Workspace == team.Workspace {
		t.Fatal("导入不应复用原项目目录")
	}
}

// zipEntryText 读一个包内文件的文本，用于确认导出的是统一记忆快照而非旧文件。
func zipEntryText(t *testing.T, path, name string) string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rc.Close() }()
		raw, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	t.Fatalf("包内没有 %s", name)
	return ""
}

// TestTeamBundleImportsLegacyMemoryIntoUnifiedStore 守住旧 .adateam：包里仍是
// files/memory.json 的旧文件；导入后应进入 memory.Store，而不是再写回 team home。
func TestTeamBundleImportsLegacyMemoryIntoUnifiedStore(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{}
	src := filepath.Join(t.TempDir(), "旧包.adateam")
	writeRawBundle(t, src, map[string]any{
		"format": TeamBundleFormat, "version": TeamBundleVersion,
		"team": map[string]any{"name": "旧包组"},
	}, map[string]string{
		"files/memory.json": `{"version":1,"records":[{"id":"m1","text":"旧包里的组约定","pinned":true,"key":"old-key","botId":1,"botName":"甲"}]}`,
		"files/MEMORY.md":   "# 团队共享记忆\n",
	})
	team, err := a.ImportTeam(src)
	if err != nil {
		t.Fatalf("旧包应能导入: %v", err)
	}
	if _, err := os.Stat(a.TeamMemoryFile(team.ID)); !os.IsNotExist(err) {
		t.Fatalf("旧包导入后不应生成 team home memory.json: %v", err)
	}
	info, err := a.TeamMemoryList(team.ID, "", 10)
	if err != nil || info.Count != 1 || len(info.Records) != 1 || info.Records[0].Text != "旧包里的组约定" ||
		!info.Records[0].Pinned || info.Records[0].Key != "old-key" || info.Records[0].BotName != "甲" {
		t.Fatalf("旧包记忆应还原到统一记忆 team 作用域: %+v %v", info, err)
	}
}

// TestTeamBundleRejectsBotPackage 机器人包不能被当成项目组包导入。
func TestTeamBundleRejectsBotPackage(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{}
	src := filepath.Join(t.TempDir(), "bot.adabot")
	writeRawBundle(t, src, bundleManifest("机器人"), map[string]string{"files/data/memory.json": `{}`})
	if _, err := a.ImportTeam(src); err == nil || !strings.Contains(err.Error(), "格式") {
		t.Fatalf("机器人包应被拒绝: %v", err)
	}
	if len(a.Teams) != 0 {
		t.Fatalf("失败的导入不应留下项目组: %d", len(a.Teams))
	}
}

// TestTeamBundleRejectsUnsafeEntries 越界条目拒绝,且不留下越界文件。
func TestTeamBundleRejectsUnsafeEntries(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{}
	dir := t.TempDir()
	src := filepath.Join(dir, "bad.adateam")
	writeRawBundle(t, src, map[string]any{
		"format": TeamBundleFormat, "version": TeamBundleVersion,
		"team": map[string]any{"name": "坏包"},
	}, map[string]string{"files/../evil.txt": "boom"})
	if _, err := a.ImportTeam(src); err == nil {
		t.Fatal("越界条目应被拒绝")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatal("越界文件被写出来了")
	}
	if _, err := os.Stat(filepath.Join(dir, "..", "evil.txt")); err == nil {
		t.Fatal("越界文件被写到了上一层")
	}
}
