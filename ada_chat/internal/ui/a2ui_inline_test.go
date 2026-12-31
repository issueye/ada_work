package ui_test

// A2UI 直接在主对话消息流内联渲染:不弹窗、挂在对应轮气泡下、点击按钮回送动作。

import (
	"encoding/json"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/ui"
)

type inlineA2UIEngine struct {
	actions []*app.A2UIAction
	models  []json.RawMessage
	ids     []string
}

func (e *inlineA2UIEngine) Start(b *app.Bot) error                  { b.State = app.BotRunning; return nil }
func (e *inlineA2UIEngine) Stop(int) error                          { return nil }
func (e *inlineA2UIEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *inlineA2UIEngine) Cancel(int, int) error                   { return nil }
func (e *inlineA2UIEngine) Approve(int, string, bool, string) error { return nil }
func (e *inlineA2UIEngine) Close() error                            { return nil }
func (e *inlineA2UIEngine) A2UIAction(botID int, id string, action *app.A2UIAction, model json.RawMessage) error {
	e.actions = append(e.actions, action)
	e.models = append(e.models, model)
	e.ids = append(e.ids, id)
	return nil
}

func TestA2UIInlineInMainConversation(t *testing.T) {
	a := baseApp(t)
	eng := &inlineA2UIEngine{}
	a.Engine = eng
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	// 机器人模式或折叠过程也不影响内联卡:画在该轮气泡外下方。
	a.Sessions[0].Messages = []*app.Message{{
		ID: 5, Role: app.RoleAssistant, At: time.Now(), Text: "先看一下报名界面",
		Parts: []app.Part{{Kind: app.PartText, Text: "先看一下报名界面"}},
	}}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 900)
	defer tt.Close()
	tt.Frame()

	comps, _ := json.Marshal([]map[string]any{
		{"id": "root", "component": "Column", "children": []string{"title", "ok"}},
		{"id": "title", "component": "Text", "text": "内联报名确认"},
		{"id": "ok", "component": "Button", "text": "确认提交", "primary": true,
			"action": map[string]any{"name": "confirm", "context": map[string]any{"ok": true}}},
	})
	model, _ := json.Marshal(map[string]any{"form": map[string]any{"name": "小明"}})
	a.BotA2UI(1, 5, app.A2UISurface{
		ID: "a2ui:1:100", SurfaceID: "signup", Title: "活动报名",
		Components: comps, DataModel: model, Timeout: time.Minute, At: time.Now(),
	})

	waitText(t, tt, "活动报名")
	waitText(t, tt, "内联报名确认")
	shot(t, tt, "a2ui-inline-in-chat.png")

	// 点「确认提交」后动作应回送到引擎,内联界面从队列消失并显示已结束状态。
	if err := tt.Click("确认提交"); err != nil {
		t.Fatalf("点击确认提交失败: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(eng.actions) == 0 && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(20 * time.Millisecond)
	}
	if len(eng.actions) != 1 || eng.actions[0].Name != "confirm" {
		t.Fatalf("内联提交未回送动作: %+v", eng.actions)
	}
	if string(eng.models[0]) != string(model) {
		t.Fatalf("回送 dataModel 不符: %s", eng.models[0])
	}
	// 提交后动作回送引擎,pending 移除后内联表单不再显示「确认提交」按钮,也不弹任何 Modal。
	deadline = time.Now().Add(3 * time.Second)
	for tt.HasText("确认提交") && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(20 * time.Millisecond)
	}
	if tt.HasText("确认提交") {
		t.Fatalf("提交后内联表单应随 pending 出队移除: %v", tt.Texts())
	}
	tt.Frame()
}
