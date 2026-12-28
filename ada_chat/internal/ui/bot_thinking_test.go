package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestBotThinkingPicker 守住「机器人可以选择思考等级」:对话框默认「跟随模型」,
// 选一个等级创建后写进 Bot.Thinking,对话头部显示「思考 high」;编辑改选 medium 仍然生效。
func TestBotThinkingPicker(t *testing.T) {
	a := baseApp(t)
	a.Workspace = t.TempDir()
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	a.Prefs.Providers = []app.Provider{{
		ID: "p", Name: "供应商", Kind: "openai", Model: "model-a",
		Models: []app.ModelSpec{{ID: "model-a", Thinking: "medium"}},
	}}
	a.Prefs.ActiveProvider = "p"
	a.Prefs.Model = "model-a"

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()

	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("打开对话框失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("思考等级"); !ok {
		t.Fatalf("基本页缺少思考等级选择")
	}
	// 默认是跟随模型;点开下拉才能看到标签。
	if err := tt.Click("跟随模型"); err != nil {
		t.Fatalf("打开思考等级下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	for _, label := range []string{"low", "medium", "high"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("思考等级下拉缺少 %q", label)
		}
	}
	shot(t, tt, "bot-thinking-picker.png")

	if err := tt.Click("high"); err != nil {
		t.Fatalf("选 high 失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "bot-thinking-selected.png")

	name, ok := tt.AccessByRole(mygoui.RoleTextField, "名称")
	if !ok {
		t.Fatalf("找不到名称输入框")
	}
	tt.ClickAt(name.Bounds.X+name.Bounds.W/2, name.Bounds.Y+name.Bounds.H/2)
	tt.Type("思考测试")
	tt.Frame()
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("创建机器人失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(a.Bots) != 1 {
		t.Fatalf("应添加 1 个机器人,实际 %d", len(a.Bots))
	}
	if got := a.Bots[0].Thinking; got != "high" {
		t.Fatalf("创建时选的思考等级应写进机器人,实际 %q", got)
	}
	// 对话头部显示的是生效思考等级。
	if !tt.HasText("思考 high") {
		t.Fatalf("对话头部应显示所选思考等级: %v", tt.Texts())
	}
	shot(t, tt, "bot-thinking-created.png")

	// 等创建成功的 Toast 消失,它贴在窗口底部,会盖住对话框的「保存」。
	tt.Move(10, 10)
	tt.Advance(6 * time.Second)
	tt.Frame()

	// 编辑同一个机器人:改选 medium 并保存。
	menuFrame(t, tt, "思考测试")
	choose(t, tt, "编辑信息")
	tt.Frame()
	if err := tt.Click("high"); err != nil {
		t.Fatalf("打开思考等级下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("medium"); err != nil {
		t.Fatalf("改选 medium 失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if got := a.Bots[0].Thinking; got != "medium" {
		t.Fatalf("编辑后思考等级应更新,实际 %q", got)
	}
	if !tt.HasText("思考 medium") {
		t.Fatalf("对话头部应跟上新的思考等级: %v", tt.Texts())
	}
}
