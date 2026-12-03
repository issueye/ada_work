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

// TestEffectiveThinkingAndChoices 守住「机器人可以选择思考等级」的解析:
// 机器人自己的选择优先,否则跟随模型的设置;候选标签来自供应商页并去重。
func TestEffectiveThinkingAndChoices(t *testing.T) {
	a := &App{Prefs: Prefs{
		ActiveProvider: "p",
		Providers: []Provider{{
			ID: "p", Name: "p", Kind: "openai", Model: "model-a",
			Models: []ModelSpec{
				{ID: "model-a", Thinking: "medium"},
				{ID: "model-b", Thinking: "high"},
			},
		}},
		Model:        "model-a",
		ThinkingTags: []string{"low", "medium", "high", "medium", " "},
	}}
	if got := a.EffectiveThinking(&Bot{}); got != "medium" {
		t.Fatalf("没选思考等级时应跟随模型: %q", got)
	}
	if got := a.EffectiveThinking(&Bot{Model: "model-b"}); got != "high" {
		t.Fatalf("换模型后应跟随那个模型的思考等级: %q", got)
	}
	if got := a.EffectiveThinking(&Bot{Model: "model-b", Thinking: "low"}); got != "low" {
		t.Fatalf("机器人自己的选择应优先: %q", got)
	}
	if got := a.EffectiveThinking(nil); got != "medium" {
		t.Fatalf("nil 机器人应回落到供应商模型: %q", got)
	}
	// 显式清空思考等级等于「跟随模型」。
	if got := a.EffectiveThinking(&Bot{Thinking: " "}); got != "medium" {
		t.Fatalf("空白思考等级应按未设置处理: %q", got)
	}

	choices := a.ThinkingChoices()
	if len(choices) != 3 || choices[0] != "low" || choices[1] != "medium" || choices[2] != "high" {
		t.Fatalf("思考候选应为去空白去重后的标签: %v", choices)
	}
	empty := &App{}
	if got := empty.ThinkingChoices(); len(got) != 3 || got[0] != "low" {
		t.Fatalf("没有标签时应退回默认三档: %v", got)
	}
}

// TestInstanceKeySeparatesThinking 守住进程实例键:同目录同模型但思考等级不同
// 必须各起一个进程,否则后加入的机器人会用上别人的思考等级。
func TestInstanceKeySeparatesThinking(t *testing.T) {
	dir := t.TempDir()
	low := &Bot{Workspace: dir, Model: "m1", Thinking: "low"}
	low2 := &Bot{Workspace: dir, Model: "m1", Thinking: "low"}
	high := &Bot{Workspace: dir, Model: "m1", Thinking: "high"}
	follow := &Bot{Workspace: dir, Model: "m1"}

	if InstanceKey(low) != InstanceKey(low2) {
		t.Fatalf("同目录同模型同思考等级应共享实例")
	}
	if InstanceKey(low) == InstanceKey(high) {
		t.Fatalf("同目录不同思考等级必须分实例")
	}
	if InstanceKey(follow) == InstanceKey(low) {
		t.Fatalf("跟随模型与显式思考等级必须分实例")
	}
}

// TestUpdateBotThinkingRestarts 守住改思考等级的生效路径:它和模型一样以环境变量
// 注入进程,运行中的机器人必须重建进程才会生效。
func TestUpdateBotThinkingRestarts(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	ws := t.TempDir()
	eng := &schedEngine{}
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", Workspace: ws, State: BotRunning}}, Engine: eng}

	bot, err := a.UpdateBot(1, Bot{Name: "小张", Workspace: ws, Thinking: "high"})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if bot.Thinking != "high" {
		t.Fatalf("思考等级没有写入机器人: %+v", bot)
	}
	if eng.started != 1 {
		t.Fatalf("换思考等级应重启进程一次,实际 Start 次数 %d", eng.started)
	}

	// 清空思考等级(改回跟随模型)同样会重建。
	if _, err := a.UpdateBot(1, Bot{Name: "小张", Workspace: ws}); err != nil {
		t.Fatalf("清空思考等级失败: %v", err)
	}
	if got := a.BotByID(1).Thinking; got != "" {
		t.Fatalf("清空思考等级应持久化为空: %q", got)
	}
	if eng.started != 2 {
		t.Fatalf("清空思考等级也应重启进程,实际 %d", eng.started)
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
