package app

// A2UI 界面队列:入队去重、动作/取消回传、回合清理、迟到动作宽容。

import (
	"encoding/json"
	"testing"
)

type a2uiEngine struct {
	queueEngine
	actions []*A2UIAction
	models  []json.RawMessage
	ids     []string
}

func (e *a2uiEngine) A2UIAction(botID int, id string, action *A2UIAction, dataModel json.RawMessage) error {
	e.actions = append(e.actions, action)
	e.models = append(e.models, dataModel)
	e.ids = append(e.ids, id)
	return nil
}

func a2uiApp() (*App, *a2uiEngine) {
	eng := &a2uiEngine{}
	a := &App{Engine: eng}
	a.Bots = []*Bot{{ID: 1, Name: "小助手", State: BotRunning}}
	return a, eng
}

func TestA2UIQueueAndAction(t *testing.T) {
	a, eng := a2uiApp()
	s := A2UISurface{ID: "a2ui:1:1", SurfaceID: "signup", Title: "报名",
		Components: json.RawMessage(`[{"id":"root","component":"Column"}]`),
		DataModel:  json.RawMessage(`{"form":{"name":""}}`)}
	a.BotA2UI(1, 3, s)
	a.BotA2UI(1, 3, s) // 重复 id 只入队一次
	if len(a.A2UISurfaces) != 1 || a.A2UISurfaces[0].BotID != 1 || a.A2UISurfaces[0].Turn != 3 {
		t.Fatalf("界面队列不对: %+v", a.A2UISurfaces)
	}
	err := a.AnswerA2UI("a2ui:1:1",
		&A2UIAction{Name: "submit", SourceComponentID: "ok"},
		json.RawMessage(`{"form":{"name":"小明"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.A2UISurfaces) != 0 {
		t.Fatalf("动作后队列应清空: %+v", a.A2UISurfaces)
	}
	if len(eng.actions) != 1 || eng.actions[0].Name != "submit" ||
		string(eng.models[0]) != `{"form":{"name":"小明"}}` || eng.ids[0] != "a2ui:1:1" {
		t.Fatalf("动作没有回传: %+v %+v", eng.ids, eng.actions)
	}
	// 迟到/重复动作:宽容处理,不再次回传。
	if err := a.AnswerA2UI("a2ui:1:1", &A2UIAction{Name: "submit"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(eng.actions) != 1 {
		t.Fatalf("重复动作不应再次回传: %+v", eng.actions)
	}
}

func TestA2UICancelAndCleanup(t *testing.T) {
	a, eng := a2uiApp()
	a.BotA2UI(1, 4, A2UISurface{ID: "a2ui:1:2", SurfaceID: "s1"})
	if err := a.AnswerA2UI("a2ui:1:2", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(eng.actions) != 1 || eng.actions[0] != nil {
		t.Fatalf("取消应回传 nil 动作: %+v", eng.actions)
	}
	a.BotA2UI(1, 5, A2UISurface{ID: "a2ui:1:3", SurfaceID: "s2"})
	a.BotA2UI(1, 6, A2UISurface{ID: "a2ui:1:4", SurfaceID: "s3"})
	a.removeA2UISurfaces(1, 5)
	if len(a.A2UISurfaces) != 1 || a.A2UISurfaces[0].ID != "a2ui:1:4" {
		t.Fatalf("回合结束只清本轮界面: %+v", a.A2UISurfaces)
	}
}
