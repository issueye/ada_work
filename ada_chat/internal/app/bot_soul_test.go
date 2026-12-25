package app

// SOUL.md 回归:注入顺序(灵魂在职责之前)、新建生成模板、角色模板带入、
// 缺失不报错、超长截断明示、.adabot 导出导入、leader/成员各自独立。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func soulApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := &App{nextID: 10}
	a.Engine = &recordingBotEngine{}
	return a
}

func TestSoulGeneratedOnCreateAndInjectedBeforeInstruction(t *testing.T) {
	a := soulApp(t)
	bot, err := a.AddBot(Bot{Name: "阿灵", Workspace: t.TempDir(), Instruction: "职责:写代码"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(a.BotSoulFile(bot.ID))
	if err != nil {
		t.Fatalf("新建机器人应生成 SOUL.md: %v", err)
	}
	if !strings.Contains(string(raw), "阿灵 的灵魂") || !strings.Contains(string(raw), "## 人格") {
		t.Fatalf("默认模板不对:\n%s", raw)
	}
	got := a.BotInstructionWithSoul(bot)
	soulAt, dutyAt := strings.Index(got, "【灵魂】"), strings.Index(got, "【职责】")
	if soulAt < 0 || dutyAt < 0 || soulAt > dutyAt {
		t.Fatalf("注入顺序应灵魂在职责之前:\n%s", got)
	}
	if !strings.Contains(got, "职责:写代码") {
		t.Fatalf("职责丢失:\n%s", got)
	}
}

func TestSoulFromRoleTemplateAndExplicitWins(t *testing.T) {
	a := soulApp(t)
	bot, err := a.AddBot(Bot{Name: "程序员甲", Workspace: t.TempDir(), Template: BotRoleProgrammer})
	if err != nil {
		t.Fatal(err)
	}
	soul, _, err := a.ReadBotSoul(bot.ID)
	if err != nil || !strings.Contains(soul, "程序员的灵魂") {
		t.Fatalf("角色模板应带入灵魂: %q %v", soul, err)
	}
	// 显式给的灵魂优先于模板。
	bot2, err := a.AddBot(Bot{Name: "乙", Workspace: t.TempDir(), Template: BotRoleProgrammer, Soul: "# 我的灵魂\n- 只说短句"})
	if err != nil {
		t.Fatal(err)
	}
	soul2, _, _ := a.ReadBotSoul(bot2.ID)
	if !strings.Contains(soul2, "只说短句") {
		t.Fatalf("显式灵魂应优先: %q", soul2)
	}
}

func TestSoulMissingAndTruncation(t *testing.T) {
	a := soulApp(t)
	// 老机器人:没有文件不报错,注入原样只有职责。
	old := &Bot{ID: 99, Name: "老机器人", Instruction: "职责原文"}
	if soul, truncated, err := a.ReadBotSoul(old.ID); err != nil || soul != "" || truncated {
		t.Fatalf("缺失应空且不报错: %q %v %v", soul, truncated, err)
	}
	if got := a.BotInstructionWithSoul(old); got != "职责原文" {
		t.Fatalf("无灵魂不应加标记: %q", got)
	}
	// 超长:截断且明示,文件原文不动。
	bot, err := a.AddBot(Bot{Name: "长篇", Workspace: t.TempDir(), Instruction: "职责"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("灵", MaxSoulRunes+100)
	if err := a.WriteBotSoul(bot.ID, long); err != nil {
		t.Fatal(err)
	}
	if _, truncated, _ := a.ReadBotSoul(bot.ID); !truncated {
		t.Fatal("超长应报告 truncated")
	}
	got := a.BotInstructionWithSoul(bot)
	if !strings.Contains(got, "注入时已截断") {
		t.Fatalf("截断必须明示:\n%.200s", got)
	}
	if n := len([]rune(got)); n > MaxSoulRunes+200 {
		t.Fatalf("注入文本过长: %d 字", n)
	}
	raw, _ := os.ReadFile(a.BotSoulFile(bot.ID))
	if len([]rune(strings.TrimSpace(string(raw)))) != MaxSoulRunes+100 {
		t.Fatal("文件原文不应被截断改写")
	}
	// 清空保存 = 删除文件。
	if err := a.WriteBotSoul(bot.ID, "  "); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.BotSoulFile(bot.ID)); !os.IsNotExist(err) {
		t.Fatalf("清空应删文件: %v", err)
	}
}

func TestSoulBundleRoundTrip(t *testing.T) {
	a := soulApp(t)
	bot, err := a.AddBot(Bot{Name: "搬家", Workspace: t.TempDir(), Soul: "# 搬家灵魂\n- 认路"})
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "bot.adabot")
	if _, err := a.ExportBot(bot.ID, dst); err != nil {
		t.Fatal(err)
	}
	names := zipNames(t, dst)
	if !names["files/SOUL.md"] {
		t.Fatalf("包里应含 files/SOUL.md: %v", names)
	}
	imported, err := a.ImportBot(dst)
	if err != nil {
		t.Fatal(err)
	}
	soul, _, err := a.ReadBotSoul(imported.ID)
	if err != nil || !strings.Contains(soul, "搬家灵魂") {
		t.Fatalf("导入后灵魂应还原(而非默认模板): %q %v", soul, err)
	}
}

func TestSoulLeaderMemberIndependent(t *testing.T) {
	a := soulApp(t)
	leader, err := a.AddBot(Bot{Name: "队长", Workspace: t.TempDir(), Soul: "# 队长灵魂", Instruction: "派单"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := a.AddBot(Bot{Name: "队员", Workspace: t.TempDir(), Soul: "# 队员灵魂", Instruction: "干活"})
	if err != nil {
		t.Fatal(err)
	}
	// 任务进程克隆保留成员 id:读到的必须是成员自己的灵魂。
	clone := *member
	clone.LeaderID = leader.ID
	clone.TaskID = 1
	got := a.BotInstructionWithSoul(&clone)
	if !strings.Contains(got, "队员灵魂") || strings.Contains(got, "队长灵魂") {
		t.Fatalf("成员任务进程应注入成员灵魂:\n%s", got)
	}
	if got := a.BotInstructionWithSoul(leader); !strings.Contains(got, "队长灵魂") {
		t.Fatalf("leader 应注入自己的灵魂:\n%s", got)
	}
}

func TestSoulCapturedIntoUserTemplate(t *testing.T) {
	a := templateApp(t)
	b := a.BotByID(1)
	if err := a.WriteBotSoul(b.ID, "# 发起方灵魂\n- 果断"); err != nil {
		t.Fatal(err)
	}
	tpl, err := a.CreateBotTemplateFromBot(1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tpl.Soul, "发起方灵魂") {
		t.Fatalf("存模板应带上灵魂: %q", tpl.Soul)
	}
	// 用该模板建机器人:灵魂随模板落进新家目录。
	bot, err := a.AddBotByOps(1, BotCreateInput{Name: "新同款", Template: tpl.Key})
	if err != nil {
		t.Fatal(err)
	}
	soul, _, _ := a.ReadBotSoul(bot.ID)
	if !strings.Contains(soul, "发起方灵魂") {
		t.Fatalf("模板灵魂应带入新机器人: %q", soul)
	}
}
