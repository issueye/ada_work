package app

// 机器人模板:只有随应用交付的内置角色模板,按 key 建机器人。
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

// TestBotTemplatesAreBuiltinOnly 守住模板清单只有内置角色。
func TestBotTemplatesAreBuiltinOnly(t *testing.T) {
	a := templateApp(t)
	list := a.BotTemplates()
	if len(list) != len(BuiltinBotTemplates()) {
		t.Fatalf("模板应只有内置角色: %d vs %d", len(list), len(BuiltinBotTemplates()))
	}
	for _, tpl := range list {
		if !tpl.Builtin {
			t.Fatalf("模板 %q 应为内置", tpl.Key)
		}
		if got := a.BotTemplateByKey(tpl.Key); got == nil || got.Key != tpl.Key {
			t.Fatalf("按 key 应能找到模板 %q", tpl.Key)
		}
	}
}

// TestAddBotFromTemplate 守住「按模板创建机器人」。
func TestAddBotFromTemplate(t *testing.T) {
	a := templateApp(t)
	tpl := a.BotTemplateByKey(BotRoleProgrammer)
	if tpl == nil {
		t.Fatal("内置程序员模板应存在")
	}
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "新程序员", Template: tpl.Key})
	if err != nil {
		t.Fatalf("按模板建机器人失败: %v", err)
	}
	bot := a.BotByID(info.ID)
	if bot.Instruction != tpl.Instruction || bot.Description != tpl.Description {
		t.Fatalf("模板资料没写进去: %+v", bot)
	}
	if info.Template != BotRoleProgrammer {
		t.Fatalf("结果应回报用到的模板 key,得到 %q", info.Template)
	}
}

// TestAddBotTemplateIsDefaultNotOverride 守住「显式字段优先」。
func TestAddBotTemplateIsDefaultNotOverride(t *testing.T) {
	a := templateApp(t)
	if _, err := a.AddBotByOps(1, BotCreateInput{
		Name: "覆盖者", Template: BotRoleProgrammer,
		Instruction: "我自己的提示词", Description: "我自己的描述",
	}); err != nil {
		t.Fatalf("建机器人失败: %v", err)
	}
	bot, err := a.ResolveBot("覆盖者")
	if err != nil {
		t.Fatalf("机器人应已创建: %v", err)
	}
	if bot.Instruction != "我自己的提示词" || bot.Description != "我自己的描述" {
		t.Fatalf("显式字段应优先于模板: %+v", bot)
	}
}

// TestAddBotUnknownTemplate 守住未知模板:报错 + 列出可用 key,且不留下半个机器人。
func TestAddBotUnknownTemplate(t *testing.T) {
	a := templateApp(t)
	before := len(a.Bots)
	_, err := a.AddBotByOps(1, BotCreateInput{Name: "x", Template: "nope"})
	if err == nil {
		t.Fatal("未知模板应报错")
	}
	if !strings.Contains(err.Error(), BotRoleProgrammer) {
		t.Fatalf("错误信息应列出可用 key: %v", err)
	}
	if len(a.Bots) != before {
		t.Fatal("失败时不该留下机器人")
	}
}

// TestAddBotTemplateStillHonorsPermissionCeiling 守住模板不绕过权限门禁。
func TestAddBotTemplateStillHonorsPermissionCeiling(t *testing.T) {
	a := templateApp(t)
	// 内置模板权限为工作区级;只读发起方不能借模板升权。
	a.Bots = append(a.Bots, &Bot{ID: 2, Name: "只读发起方", Workspace: t.TempDir(), Permission: PermissionReadOnly})
	if _, err := a.AddBotByOps(2, BotCreateInput{Name: "越权", Template: BotRoleProgrammer}); err == nil {
		t.Fatal("模板带来的高权限也不能绕过「不高于发起方」")
	}
}

// TestAddBotTemplateWithOrch 守住模板与编排可以同时用。
func TestAddBotTemplateWithOrchestration(t *testing.T) {
	a := templateApp(t)
	orch, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.AddBotByOps(1, BotCreateInput{Name: "模板成员", Template: BotRoleTester, Orchestration: true})
	if err != nil {
		t.Fatalf("模板 + 编排应能一起用: %v", err)
	}
	bot := a.BotByID(info.ID)
	if bot.Instruction == "" {
		t.Fatalf("模板资料应生效: %+v", bot)
	}
	if !a.OrchestrationOf(orch.LeaderID).HasMember(bot.ID) {
		t.Fatal("应同时进组")
	}
}

// TestTemplateOnlyNeedsNoName 守住「只用模板不填名字」:名字从模板来。
func TestTemplateOnlyNeedsNoName(t *testing.T) {
	a := templateApp(t)
	info, err := a.AddBotByOps(1, BotCreateInput{Template: BotRoleResearcher})
	if err != nil {
		t.Fatal(err)
	}
	tpl := a.BotTemplateByKey(BotRoleResearcher)
	if got := a.BotByID(info.ID).Name; got != tpl.Name {
		t.Fatalf("只给模板时应沿用模板名字 %q,实际 %q", tpl.Name, got)
	}
}
