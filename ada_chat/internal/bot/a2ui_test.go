package bot

// rpcA2UIRender:绑定校验、pending 入队、action 回送、超时与 ctx 取消。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ada_chat/internal/app"
)

func a2uiSupervisor() (*Supervisor, *instance) {
	a := &app.App{}
	a.Bots = []*app.Bot{{ID: 1, Name: "小助手", State: app.BotRunning}}
	r := &instance{
		rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, Turn: 3, SessionID: 9}},
		rpcA2UI:     map[string]chan a2uiResult{},
	}
	s := &Supervisor{app: a, instances: map[string]*instance{"k": r}}
	a.Engine = s
	return s, r
}

func a2uiParams(timeoutMs int) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "surfaceId": "signup", "title": "报名",
		"components": []any{map[string]any{"id": "root", "component": "Column"}},
		"dataModel":  map[string]any{"form": map[string]any{"name": ""}},
		"timeoutMs":  timeoutMs,
	})
	return raw
}

func TestRPCA2UIRenderAction(t *testing.T) {
	s, r := a2uiSupervisor()
	done := make(chan any, 1)
	go func() {
		out, err := s.rpcA2UIRender(r, context.Background(), a2uiParams(5000))
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	// 等 pending 入队后模拟用户动作回送。
	deadline := time.Now().Add(2 * time.Second)
	for len(s.app.A2UISurfaces) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("界面没有入队")
		}
		time.Sleep(5 * time.Millisecond)
	}
	id := s.app.A2UISurfaces[0].ID
	err := s.app.AnswerA2UI(id,
		&app.A2UIAction{Name: "submit", SourceComponentID: "ok",
			Context: json.RawMessage(`{"from":"form"}`)},
		json.RawMessage(`{"form":{"name":"小明"}}`))
	if err != nil {
		t.Fatal(err)
	}
	out := (<-done).(map[string]any)
	if out["outcome"] != "action" {
		t.Fatalf("应回 action: %+v", out)
	}
	action := out["action"].(map[string]any)
	if action["name"] != "submit" || action["sourceComponentId"] != "ok" {
		t.Fatalf("action 内容不符: %+v", action)
	}
	if string(out["dataModel"].(json.RawMessage)) != `{"form":{"name":"小明"}}` {
		t.Fatalf("dataModel 快照不符: %+v", out["dataModel"])
	}
	if len(s.app.A2UISurfaces) != 0 {
		t.Fatalf("动作后队列应清空: %+v", s.app.A2UISurfaces)
	}
}

func TestRPCA2UIRenderTimeoutAndCancel(t *testing.T) {
	s, r := a2uiSupervisor()
	out, err := s.rpcA2UIRender(r, context.Background(), a2uiParams(30))
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["outcome"] != "timeout" {
		t.Fatalf("应回 timeout: %+v", out)
	}
	if len(s.app.A2UISurfaces) != 0 {
		t.Fatalf("超时后内联 pending 界面必须清理,不能留在对话里等不到回应: %+v", s.app.A2UISurfaces)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = s.rpcA2UIRender(r, ctx, a2uiParams(5000))
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["outcome"] != "cancelled" {
		t.Fatalf("ctx 取消应回 cancelled: %+v", out)
	}
}

func TestRPCA2UIRenderRejectsUnbound(t *testing.T) {
	s, r := a2uiSupervisor()
	raw, _ := json.Marshal(map[string]any{
		"sessionId": "ghost", "surfaceId": "x",
		"components": []any{map[string]any{"id": "root", "component": "Column"}},
	})
	out, err := s.rpcA2UIRender(r, context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["outcome"] != "cancelled" || len(s.app.A2UISurfaces) != 0 {
		t.Fatalf("无绑定应拒绝且不入队: %+v 队列 %d", out, len(s.app.A2UISurfaces))
	}
	// 组件数超限同样不入队。
	many := make([]any, 201)
	for i := range many {
		many[i] = map[string]any{"id": "c", "component": "Text"}
	}
	raw, _ = json.Marshal(map[string]any{
		"sessionId": "s1", "surfaceId": "x", "components": many,
	})
	out, err = s.rpcA2UIRender(r, context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["outcome"] != "cancelled" || len(s.app.A2UISurfaces) != 0 {
		t.Fatalf("超限应拒绝且不入队: %+v 队列 %d", out, len(s.app.A2UISurfaces))
	}
}
