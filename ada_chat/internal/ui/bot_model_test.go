package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestBotModelPicker 守住「机器人可以选择模型」:编辑机器人 → 模型下拉里选供应商的另一个模型 →
// 保存后写进 Bot.Model,对话头部的模型标签也随之变化。
func TestBotModelPicker(t *testing.T) {
	a := baseApp(t)
	ws := t.TempDir()
	a.Prefs.Providers = []app.Provider{{
		ID: "p", Name: "供应商", Kind: "openai", Model: "model-a",
		Models: []app.ModelSpec{{ID: "model-a"}, {ID: "model-b"}},
	}}
	a.Prefs.ActiveProvider = "p"
	a.Prefs.Model = "model-a"
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: ws}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	// 右键机器人 → 编辑信息。
	menuFrame(t, tt, "小张")
	choose(t, tt, "编辑信息")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("model-a") {
		t.Fatalf("应列出跟随供应商与候选模型")
	}
	shot(t, tt, "bot-model-options.png")
	// 模型选择与权限/思考等级一样是下拉:先点开当前值「跟随供应商（model-a）」,
	// 再从选项里选 model-b。
	if err := tt.Click("跟随供应商（model-a）"); err != nil {
		t.Fatalf("打开模型下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("model-b"); err != nil {
		t.Fatalf("选模型失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "bot-model-picker.png")

	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if got := a.BotByID(1).Model; got != "model-b" {
		t.Fatalf("保存后模型应为 model-b,实际 %q", got)
	}
	// 对话头部显示的是生效模型。
	if !tt.HasText("model-b") {
		t.Fatalf("对话头部应显示所选模型: %v", tt.Texts())
	}
}
