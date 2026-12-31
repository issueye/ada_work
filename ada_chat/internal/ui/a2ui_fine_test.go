package ui_test

// 卡顿修复批5:A2UI 细粒度绑定守卫——多字段表单每键输入
// 只重建当前字段段,不整树重建;焦点与其它字段值不丢。

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/ui"
)

func TestA2UIKeystrokeFineGrained(t *testing.T) {
	a := baseApp(t)
	eng := &inlineA2UIEngine{}
	a.Engine = eng
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 5, Role: app.RoleAssistant, At: time.Now(), Text: "填一下表单",
		Parts: []app.Part{{Kind: app.PartText, Text: "填一下表单"}},
	}}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 2600)
	defer tt.Close()
	tt.Frame()

	children := []string{"title", "ok"}
	comps := []map[string]any{
		{"id": "title", "component": "Text", "text": "细粒度表单"},
	}
	form := map[string]any{}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("f%d", i)
		children = append(children, id)
		comps = append(comps, map[string]any{
			"id": id, "component": "TextField",
			"label": fmt.Sprintf("字段%d", i),
			"value": map[string]any{"@path": fmt.Sprintf("/form/f%d", i)},
		})
		form[fmt.Sprintf("f%d", i)] = fmt.Sprintf("v%d", i)
	}
	comps = append(comps, map[string]any{
		"id": "ok", "component": "Button", "text": "提交表单", "primary": true,
		"action": map[string]any{"name": "submit"},
	})
	comps = append([]map[string]any{
		{"id": "root", "component": "Column", "children": children},
	}, comps...)
	compsJSON, _ := json.Marshal(comps)
	model, _ := json.Marshal(map[string]any{"form": form})
	a.BotA2UI(1, 5, app.A2UISurface{
		ID: "a2ui:1:200", SurfaceID: "fine", Title: "细粒度表单",
		Components: compsJSON, DataModel: model, Timeout: 5 * time.Minute, At: time.Now(),
	})
	waitText(t, tt, "字段0")

	field, ok := tt.AccessByRole(mygoui.RoleTextField, "字段0")
	if !ok {
		t.Fatal("找不到字段0输入框")
	}
	tt.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	before := len(tt.Remakes())
	tt.Type("x")
	tt.Frame()
	remakes := len(tt.Remakes()) - before
	// 细粒度:一键只重建当前字段段(个位数元素);旧整树
	// 重建是全部字段元素(数十级)。
	if remakes > 15 {
		t.Fatalf("每键重建元素过多(疑似整树重建): %d", remakes)
	}
	if !tt.Focused("字段0") {
		t.Fatal("输入后焦点应保留在字段0")
	}
	// 提交回送模型:字段0 带新值,其它字段不丢。按钮在
	// 长表单尾,先滚到底。
	if err := tt.Click("提交表单"); err != nil {
		t.Fatalf("点击提交: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(eng.models) == 0 && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(20 * time.Millisecond)
	}
	if len(eng.models) != 1 {
		t.Fatalf("提交未回送模型: %d", len(eng.models))
	}
	var got struct {
		Form map[string]string `json:"form"`
	}
	if err := json.Unmarshal(eng.models[0], &got); err != nil {
		t.Fatal(err)
	}
	if got.Form["f0"] != "v0x" || got.Form["f11"] != "v11" {
		t.Fatalf("回送模型字段不符: f0=%q f11=%q", got.Form["f0"], got.Form["f11"])
	}
}
