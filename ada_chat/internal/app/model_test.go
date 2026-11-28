package app

import (
	"path/filepath"
	"testing"
)

// TestEffectiveModelAndChoices 守住「机器人自己选模型」的解析:
// 有选择用选择,没选择跟随当前供应商;下拉候选来自当前供应商且去重。
func TestEffectiveModelAndChoices(t *testing.T) {
	a := &App{Prefs: Prefs{
		ActiveProvider: "p",
		Providers: []Provider{{
			ID: "p", Name: "p", Kind: "openai", Model: "model-a",
			Models: []ModelSpec{{ID: "model-a"}, {ID: "model-b"}, {ID: "model-b"}},
		}},
		Model: "model-a",
	}}
	if got := a.EffectiveModel(&Bot{Model: ""}); got != "model-a" {
		t.Fatalf("没选模型时应跟随供应商: %q", got)
	}
	if got := a.EffectiveModel(&Bot{Model: "model-b"}); got != "model-b" {
		t.Fatalf("应使用机器人自己选的模型: %q", got)
	}
	if got := a.EffectiveModel(nil); got != "model-a" {
		t.Fatalf("nil 机器人应回落到供应商模型: %q", got)
	}

	choices := a.ModelChoices()
	if len(choices) != 2 || choices[0] != "model-a" || choices[1] != "model-b" {
		t.Fatalf("候选模型应为去重后的供应商列表: %v", choices)
	}

	// 供应商没有模型列表时退回全局模型,仍然给出一项候选。
	empty := &App{Prefs: Prefs{Model: "fallback"}}
	if got := empty.ModelChoices(); len(got) != 1 || got[0] != "fallback" {
		t.Fatalf("没有供应商列表时应退回全局模型: %v", got)
	}
}

// TestInstanceKeySeparatesModels 守住进程实例键:同目录但模型不同必须各起一个进程,
// 否则后加入的机器人会用上别人的模型。
func TestInstanceKeySeparatesModels(t *testing.T) {
	dir := t.TempDir()
	a := &Bot{Workspace: dir, Model: "m1"}
	b := &Bot{Workspace: dir, Model: "m1"}
	c := &Bot{Workspace: dir, Model: "m2"}
	follow := &Bot{Workspace: dir}

	if InstanceKey(a) != InstanceKey(b) {
		t.Fatalf("同目录同模型应共享实例")
	}
	if InstanceKey(a) == InstanceKey(c) {
		t.Fatalf("同目录不同模型必须分实例")
	}
	if InstanceKey(follow) == InstanceKey(a) {
		t.Fatalf("跟随供应商与显式模型必须分实例")
	}
}

// TestUpdateBotModelRestarts 守住改模型的生效路径:运行中的机器人换模型时
// 必须重建进程(模型以环境变量注入,进程不重启不会生效),并持久化到 state。
func TestUpdateBotModelRestarts(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws, State: BotRunning}}, Engine: eng}

	bot, err := a.UpdateBot(1, Bot{Name: "小张", Workspace: ws, Model: "model-b"})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if bot.Model != "model-b" {
		t.Fatalf("模型没有写入机器人: %+v", bot)
	}
	if eng.started != 1 {
		t.Fatalf("换模型应重启进程一次,实际 Start 次数 %d", eng.started)
	}
	if bot.State != BotRunning {
		t.Fatalf("重启后应回到运行状态: %v", bot.State)
	}

	// 只换模型为「跟随供应商」同样会重建。
	if _, err := a.UpdateBot(1, Bot{Name: "小张", Workspace: ws}); err != nil {
		t.Fatalf("清空模型失败: %v", err)
	}
	if got := a.BotByID(1).Model; got != "" {
		t.Fatalf("清空模型应持久化为空: %q", got)
	}
	if eng.started != 2 {
		t.Fatalf("清空模型也应重启进程,实际 %d", eng.started)
	}
}
