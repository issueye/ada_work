package bot

// bot/templates 与 bot/add 的 template 参数要能穿过 RPC。
//
// 模型侧链路是 bot_template_list → bot_add(template=key);任何一段字段名
// 或嵌套形状错了,都会表现成「模板没生效」——模型以为按模板建了,实际是空白机器人。

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// templateOpsApp 造一个带发起方的 app,并把 config 指到临时目录。
func templateOpsApp(t *testing.T) *app.App {
	t.Helper()
	dir := t.TempDir()
	restore := app.SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	a := &app.App{Bots: []*app.Bot{{
		ID: 1, Name: "发起方", Workspace: dir, Permission: app.PermissionFull,
	}}}
	a.Engine = &recordingEngine{}
	a.SetDispatch(func(fn func()) { fn() })
	return a
}

// TestRPCBotTemplates 守住模板清单能被模型读到。
func TestRPCBotTemplates(t *testing.T) {
	a := templateOpsApp(t)
	b := a.BotByID(1)
	b.Description = "擅长检索"
	b.Instruction = "你是一个检索专家"
	if _, err := a.CreateBotTemplateFromBot(1, "searcher", ""); err != nil {
		t.Fatal(err)
	}

	s := &Supervisor{app: a}
	raw, err := s.rpcBotTemplates(&instance{}, nil)
	if err != nil {
		t.Fatalf("bot.templates 失败: %v", err)
	}
	out, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("结果形状不符: %#v", raw)
	}
	list, ok := out["templates"].([]BotTemplateView)
	if !ok || len(list) != len(app.BuiltinBotTemplates())+1 {
		t.Fatalf("应返回内置角色加已存模板: %#v", out["templates"])
	}
	var got BotTemplateView
	found := false
	for _, v := range list {
		if v.Key == "searcher" {
			got, found = v, true
			break
		}
	}
	if !found {
		t.Fatalf("模板清单里没有 searcher: %#v", list)
	}
	if got.Key != "searcher" || got.Description != "擅长检索" {
		t.Fatalf("模板摘要不对: %+v", got)
	}
	// 提示词正文不该出现在清单里(它可能很长,模型只要挑 key)。
	if strings.Contains(got.Description, "你是一个检索专家") {
		t.Fatal("清单不该带提示词正文")
	}
}

// TestRPCBotAddWithTemplate 守住 template 参数穿过 RPC。
func TestRPCBotAddWithTemplate(t *testing.T) {
	a := templateOpsApp(t)
	b := a.BotByID(1)
	b.Instruction = "你是一个检索专家"
	b.Model = "deepseek-chat"
	if _, err := a.CreateBotTemplateFromBot(1, "searcher", ""); err != nil {
		t.Fatal(err)
	}

	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}
	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "新检索员", "template": "searcher",
	})
	raw, err := s.rpcBotAdd(r, params)
	if err != nil {
		t.Fatalf("bot.add 失败: %v", err)
	}
	res, ok := raw.(BotAddResultView)
	if !ok {
		t.Fatalf("结果类型不符: %#v", raw)
	}
	if res.Bot.Template != "searcher" {
		t.Fatalf("结果应回报模板 key,得到 %q", res.Bot.Template)
	}
	bot := a.BotByID(res.Bot.ID)
	if bot.Instruction != "你是一个检索专家" || bot.Model != "deepseek-chat" {
		t.Fatalf("模板资料应写进新机器人: %+v", bot)
	}
}

// TestRPCBotAddUnknownTemplate 守住未知模板经 RPC 也拒绝,并列出可用 key。
func TestRPCBotAddUnknownTemplate(t *testing.T) {
	a := templateOpsApp(t)
	if _, err := a.CreateBotTemplateFromBot(1, "known", ""); err != nil {
		t.Fatal(err)
	}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1}}}
	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "name": "x", "template": "nope",
	})
	_, err := s.rpcBotAdd(r, params)
	if err == nil {
		t.Fatal("未知模板应报错")
	}
	if !strings.Contains(err.Error(), "known") {
		t.Fatalf("错误里应列出可用 key: %v", err)
	}
}
