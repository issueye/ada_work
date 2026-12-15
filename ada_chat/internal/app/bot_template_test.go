package app

// 机器人模板:从机器人存模板、按模板建机器人。
//
// 关键不变量:
//   1. 模板只存资料(提示词/权限/模型/图标),不存工作区、env、id;
//   2. 用模板建机器人时,**显式给的字段优先**——模板是默认值,不是覆盖;
//   3. 模板 key 不存在要报错并列出可用的,不能悄悄建个空机器人;
//   4. 模板不绕过权限门禁(仍不能高于发起方)。

import (
	"path/filepath"
	"strings"
	"testing"
)

// templateApp 造一个带发起方的空工作台,并把 config 指向临时目录。
func templateApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	restore := SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	a := &App{nextID: 10, Bots: []*Bot{
		{ID: 1, Name: "发起方", Workspace: dir, Permission: PermissionFull},
	}}
	a.Engine = &recordingBotEngine{}
	return a
}

// TestCreateTemplateFromBot 守住「根据某个机器人生成模板」。
func TestCreateTemplateFromBot(t *testing.T) {
	a := templateApp(t)
	b := a.BotByID(1)
	b.Description = "擅长检索"
	b.Instruction = "你是一个检索专家"
	b.Model = "deepseek-chat"
	b.Thinking = "high"
	b.Icon = "search"

	tpl, err := a.CreateBotTemplateFromBot(1, "", "")
	if err != nil {
		t.Fatalf("存模板失败: %v", err)
	}
	if tpl.Key == "" || tpl.Name != "发起方" {
		t.Fatalf("模板 key/名字不对: %+v", tpl)
	}
	if tpl.Instruction != "你是一个检索专家" || tpl.Description != "擅长检索" {
		t.Fatalf("模板应带上资料: %+v", tpl)
	}
	if tpl.Permission != PermissionFull {
		t.Fatalf("模板应记录有效权限,得到 %q", tpl.Permission)
	}
	if tpl.From != "发起方" {
		t.Fatalf("应记录来源机器人: %+v", tpl)
	}
	// 落盘后能再读出来。
	if got := a.BotTemplateByKey(tpl.Key); got == nil || got.Key != tpl.Key {
		t.Fatalf("模板应已保存: %v", a.BotTemplates())
	}
}

// TestTemplateKeyUnique 守住重名模板自动补后缀,不覆盖已有。
func TestTemplateKeyUnique(t *testing.T) {
	a := templateApp(t)
	first, err := a.CreateBotTemplateFromBot(1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.CreateBotTemplateFromBot(1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Key == second.Key {
		t.Fatalf("两次存模板应得到不同 key: %q", first.Key)
	}
	if !strings.HasPrefix(second.Key, first.Key) {
		t.Fatalf("第二个 key 应是首个加后缀: %q vs %q", second.Key, first.Key)
	}
	if len(a.Prefs.BotTemplates) != 2 {
		t.Fatalf("应有两个用户模板,实际 %d", len(a.Prefs.BotTemplates))
	}
}

// TestTemplateRejectsBadKey 守住 key 的格式约束。
func TestTemplateRejectsBadKey(t *testing.T) {
	a := templateApp(t)
	if _, err := a.CreateBotTemplateFromBot(1, "Bad_Key", ""); err == nil {
		t.Fatal("非法 key 应报错")
	}
	if _, err := a.CreateBotTemplateFromBot(99, "", ""); err == nil {
		t.Fatal("机器人不存在应报错")
	}
}

// TestAddBotFromTemplate 守住「按模板创建机器人」。
func TestAddBotFromTemplate(t *testing.T) {
	a := templateApp(t)
	b := a.BotByID(1)
	b.Instruction = "你是一个检索专家"
	b.Description = "擅长检索"
	b.Model = "deepseek-chat"
	b.Thinking = "high"
	tpl, err := a.CreateBotTemplateFromBot(1, "searcher", "")
	if err != nil {
		t.Fatal(err)
	}

	info, err := a.AddBotByOps(1, BotCreateInput{Name: "新检索员", Template: tpl.Key})
	if err != nil {
		t.Fatalf("按模板建机器人失败: %v", err)
	}
	bot := a.BotByID(info.ID)
	if bot.Instruction != "你是一个检索专家" || bot.Description != "擅长检索" {
		t.Fatalf("模板资料没写进去: %+v", bot)
	}
	if bot.Model != "deepseek-chat" || bot.Thinking != "high" {
		t.Fatalf("模板的模型/思考等级没写进去: %+v", bot)
	}
	if info.Template != "searcher" {
		t.Fatalf("结果应回报用到的模板 key,得到 %q", info.Template)
	}
}

// TestAddBotTemplateIsDefaultNotOverride 守住「显式字段优先」。
func TestAddBotTemplateIsDefaultNotOverride(t *testing.T) {
	a := templateApp(t)
	b := a.BotByID(1)
	b.Instruction = "模板提示词"
	b.Description = "模板描述"
	tpl, err := a.CreateBotTemplateFromBot(1, "tpl", "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.AddBotByOps(1, BotCreateInput{
		Name: "覆盖者", Template: tpl.Key,
		Instruction: "我自己的提示词", Description: "我自己的描述",
	}); err != nil {
		t.Fatalf("建机器人失败: %v", err)
	}
	bot, err2 := a.ResolveBot("覆盖者")
	if err2 != nil {
		t.Fatalf("机器人应已创建: %v", err2)
	}
	if bot.Instruction != "我自己的提示词" || bot.Description != "我自己的描述" {
		t.Fatalf("显式字段应优先于模板: %+v", bot)
	}
}

// TestAddBotUnknownTemplate 守住未知模板:报错 + 列出可用 key,且不留下半个机器人。
func TestAddBotUnknownTemplate(t *testing.T) {
	a := templateApp(t)
	if _, err := a.CreateBotTemplateFromBot(1, "known", ""); err != nil {
		t.Fatal(err)
	}
	before := len(a.Bots)
	_, err := a.AddBotByOps(1, BotCreateInput{Name: "x", Template: "nope"})
	if err == nil {
		t.Fatal("未知模板应报错")
	}
	if !strings.Contains(err.Error(), "known") {
		t.Fatalf("错误信息应列出可用 key: %v", err)
	}
	if len(a.Bots) != before {
		t.Fatal("失败时不该留下机器人")
	}
}

// TestAddBotTemplateStillHonorsPermissionCeiling 守住模板不绕过权限门禁。
func TestAddBotTemplateStillHonorsPermissionCeiling(t *testing.T) {
	a := templateApp(t)
	// 先由一个完全权限的机器人做出一份 danger-full-access 模板。
	if _, err := a.CreateBotTemplateFromBot(1, "full", ""); err != nil {
		t.Fatal(err)
	}
	// 换一个只读的发起方。
	a.Bots = append(a.Bots, &Bot{ID: 2, Name: "只读发起方", Workspace: t.TempDir(), Permission: PermissionReadOnly})
	if _, err := a.AddBotByOps(2, BotCreateInput{Name: "越权", Template: "full"}); err == nil {
		t.Fatal("模板带来的高权限也不能绕过「不高于发起方」")
	}
}

// TestAddBotTemplateWithTeam 守住模板与项目组可以同时用。
func TestAddBotTemplateWithTeam(t *testing.T) {
	a := templateApp(t)
	b := a.BotByID(1)
	b.Instruction = "组员提示词"
	if _, err := a.CreateBotTemplateFromBot(1, "member", ""); err != nil {
		t.Fatal(err)
	}
	// 发起方得是 leader:bot_add 的 team 参数只有 leader 能用。
	team, err := a.CreateTeam(TeamInput{Name: "组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "模板组员", Template: "member", Team: "组"})
	if err != nil {
		t.Fatalf("模板 + 项目组应能一起用: %v", err)
	}
	bot := a.BotByID(info.ID)
	if bot.Instruction != "组员提示词" {
		t.Fatalf("模板资料应生效: %+v", bot)
	}
	if !a.TeamByID(team.ID).HasMember(bot.ID) {
		t.Fatal("应同时进组")
	}
}

// TestTemplateOnlyNeedsNoName 守住「只用模板不填名字」:名字从模板来。
func TestTemplateOnlyNeedsNoName(t *testing.T) {
	a := templateApp(t)
	tpl, err := a.CreateBotTemplateFromBot(1, "named", "")
	if err != nil {
		t.Fatal(err)
	}
	// 模板名字与现有机器人同名,所以这里应报重名——说明名字确实取自模板。
	_, err = a.AddBotByOps(1, BotCreateInput{Template: tpl.Key})
	if err == nil || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("只给模板时应沿用模板名字并因重名报错,实际 %v", err)
	}
}

// TestDeleteBotTemplate 守住删除。
func TestDeleteBotTemplate(t *testing.T) {
	a := templateApp(t)
	if _, err := a.CreateBotTemplateFromBot(1, "gone", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteBotTemplate("gone"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if a.BotTemplateByKey("gone") != nil {
		t.Fatal("删除后不该还在")
	}
	if err := a.DeleteBotTemplate("gone"); err == nil {
		t.Fatal("删不存在的模板应报错")
	}
}
