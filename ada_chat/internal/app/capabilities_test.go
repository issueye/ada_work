package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSkill 在工作区里造一个技能目录;head 为空时不写 SKILL.md 头。
func writeSkill(t *testing.T, path, head string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	body := head + "\n# 技能正文\n"
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestScanSkills 守住技能扫描的约定:只认 skills/ 与 .ada/skills 的下一层目录,
// 目录里必须有 SKILL.md(或 skill.md);名称取头部 name,缺失时退回目录名;
// 两个根里同名的技能只算一个。
func TestScanSkills(t *testing.T) {
	ws := t.TempDir()
	writeSkill(t, filepath.Join(ws, "skills", "alpha"), "---\nname: Alpha\ndescription: 第一条技能\n---")
	// 小写文件名的兼容,以及带引号的描述。
	beta := filepath.Join(ws, "skills", "beta")
	if err := os.MkdirAll(beta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beta, "skill.md"), []byte("---\nname: \"Beta\"\ndescription: '带引号'\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 没有 SKILL.md 的目录不是技能。
	empty := filepath.Join(ws, "skills", "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	// 没有头部的技能用目录名;两个根里同名只算一个。
	writeSkill(t, filepath.Join(ws, ".ada", "skills", "gamma"), "")
	writeSkill(t, filepath.Join(ws, ".ada", "skills", "alpha"), "---\nname: 重复的 Alpha\n---")

	got := ScanSkills(ws)
	if len(got) != 3 {
		t.Fatalf("应扫到 3 个技能(alpha/beta/gamma),实际 %d: %+v", len(got), got)
	}
	want := []struct{ id, name, desc string }{
		{"alpha", "Alpha", "第一条技能"},
		{"beta", "Beta", "带引号"},
		{"gamma", "gamma", ""},
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Name != w.name || got[i].Description != w.desc {
			t.Fatalf("第 %d 个技能不符: 期望 %+v,实际 %+v", i, w, got[i])
		}
	}

	// 空工作区与不存在的目录都返回空,不 panic。
	if list := ScanSkills(t.TempDir()); len(list) != 0 {
		t.Fatalf("空工作区不应有技能: %+v", list)
	}
	if list := ScanSkills(""); len(list) != 0 {
		t.Fatalf("空路径不应有技能: %+v", list)
	}
}

// TestBotCapsFollowsProcessState 守住能力清单的生命周期:进程停止/出错后清单作废,
// 不能拿上一次的统计冒充当前状态;重启后重新由 initialize 填充。
func TestBotCapsFollowsProcessState(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "b"}}}
	a.SetBotState(1, BotRunning, 1, "")
	a.SetBotCaps(1, &Capabilities{Tools: []string{"read_file"}, Plugins: []string{"fs-local"}})
	if caps := a.BotByID(1).Caps; caps == nil || len(caps.Tools) != 1 || len(caps.Plugins) != 1 {
		t.Fatalf("能力清单没有写进机器人: %+v", caps)
	}

	a.SetBotState(1, BotStopped, 0, "")
	if caps := a.BotByID(1).Caps; caps != nil {
		t.Fatalf("进程停止后能力清单应作废: %+v", caps)
	}

	// 停止后才到的握手结果不能写进去(否则旧统计会冒充当前状态)。
	a.SetBotCaps(1, &Capabilities{Tools: []string{"read_file"}})
	if caps := a.BotByID(1).Caps; caps != nil {
		t.Fatalf("停止后的能力清单不应生效: %+v", caps)
	}

	// 对端没报告能力时是 nil,而不是空清单——界面据此显示「—」而不是 0。
	a.SetBotState(1, BotRunning, 1, "")
	a.SetBotCaps(1, nil)
	if caps := a.BotByID(1).Caps; caps != nil {
		t.Fatalf("nil 清单不应变成空清单: %+v", caps)
	}
}

// TestSkillsCacheAndInvalidate 守住按工作区的技能缓存:短时间内的重复读取不重新扫盘,
// 手动 InvalidSkills 之后能看到新加的技能。
func TestSkillsCacheAndInvalidate(t *testing.T) {
	ws := t.TempDir()
	writeSkill(t, filepath.Join(ws, "skills", "alpha"), "---\nname: Alpha\n---")
	a := &App{}
	if list := a.Skills(ws); len(list) != 1 {
		t.Fatalf("应扫到 1 个技能: %+v", list)
	}

	// 缓存期内新增技能不会被看见——面板每帧都读它,不能每帧扫盘。
	writeSkill(t, filepath.Join(ws, "skills", "beta"), "---\nname: Beta\n---")
	if list := a.Skills(ws); len(list) != 1 {
		t.Fatalf("缓存期内不应重新扫盘: %+v", list)
	}

	// 手动刷新后能看到新增的技能。
	a.InvalidateSkills()
	if list := a.Skills(ws); len(list) != 2 {
		t.Fatalf("刷新后应看到 2 个技能: %+v", list)
	}
}

// TestSkillVersionMetadataAndDetail 守住 SKILL.md frontmatter 的 version：
// 技能清单读得到，明细带正文、目录与版本；同名跨作用域用 scope+id 精确定位。
func TestSkillVersionMetadataAndDetail(t *testing.T) {
	ws := t.TempDir()
	writeSkill(t, filepath.Join(ws, "skills", "versioned"),
		"---\nname: 带版本的技能\ndescription: 验证版本元数据\nversion: 2.3.1\n---\n\n## 步骤\n先做一件事。")
	list := ScanSkills(ws)
	if len(list) != 1 || list[0].Version != "2.3.1" {
		t.Fatalf("技能清单应带 version 元数据: %+v", list)
	}
	a := &App{}
	bot := &Bot{ID: 7, Workspace: ws}
	detail, err := a.SkillDetail(bot, SkillScopeWorkspace, "versioned")
	if err != nil {
		t.Fatalf("读取技能明细失败: %v", err)
	}
	if detail.Version != "2.3.1" || detail.Name != "带版本的技能" ||
		!strings.Contains(detail.Body, "先做一件事") || detail.Dir == "" {
		t.Fatalf("技能明细不完整: %+v", detail)
	}
	if _, err := a.SkillDetail(bot, SkillScopeBot, "versioned"); err == nil {
		t.Fatal("不同作用域的同名技能应分别定位，不能混用")
	}
	if _, err := a.SkillDetail(bot, SkillScopeWorkspace, "../x"); err == nil {
		t.Fatal("非法技能目录名应被拒绝")
	}
}
