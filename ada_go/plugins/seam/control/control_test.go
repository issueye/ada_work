package control

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type fakeInvoker struct {
	calls []string
	// historyParam 记录 session.load 收到的 history 标记,用来证明 LoadWithHistory 真的传了。
	historyParam *bool
}

func (f *fakeInvoker) Invoke(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	f.calls = append(f.calls, method)
	switch method {
	case MethodHello:
		return json.RawMessage(`{"server":"ada","version":"1.0.0","caps":{"tools":["read_file"]},"extensions":["fs"]}`), nil
	case MethodSessionCreate:
		var req CreateRequest
		_ = json.Unmarshal(params, &req)
		return json.Marshal(SessionInfo{ID: "s1", Title: req.Title})
	case MethodSessionPrompt:
		var req PromptRequest
		_ = json.Unmarshal(params, &req)
		return json.Marshal(TurnResult{ID: "t1", Text: "echo:" + req.Text})
	case MethodSessionList:
		return json.RawMessage(`[{"id":"s1"}]`), nil
	case MethodSessionPermission:
		return json.RawMessage(`{"optionId":"allow"}`), nil
	case MethodSessionCancel:
		return json.RawMessage(`{"cancelled":true}`), nil
	case MethodSessionLoad:
		var req LoadRequest
		_ = json.Unmarshal(params, &req)
		if f.historyParam != nil {
			*f.historyParam = req.History
		}
		if !req.History {
			return json.Marshal(SessionInfo{ID: req.SessionID})
		}
		return json.Marshal(LoadReply{
			Session: SessionInfo{ID: req.SessionID},
			Updates: []Update{{SessionID: req.SessionID, Kind: UpdateAssistantDelta, Data: json.RawMessage(`{"text":"hi"}`)}},
		})
	default:
		return nil, errors.New("unknown")
	}
}

func TestClientRoutesInvoker(t *testing.T) {
	inv := &fakeInvoker{}
	c := New(inv)
	info, err := c.Create(context.Background(), CreateRequest{Title: "demo"})
	if err != nil || info.ID != "s1" || info.Title != "demo" {
		t.Fatalf("create 结果不符: %+v err=%v", info, err)
	}
	turn, err := c.Prompt(context.Background(), PromptRequest{SessionID: "s1", Text: "hi"})
	if err != nil || turn.Text != "echo:hi" {
		t.Fatalf("prompt 结果不符: %+v err=%v", turn, err)
	}
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != "s1" {
		t.Fatalf("list 结果不符: %+v err=%v", list, err)
	}
	if _, err := c.RequestPermission(context.Background(), PermissionRequest{SessionID: "s1"}); err != nil {
		t.Fatalf("permission 失败: %v", err)
	}
}

func TestNilClientIsUnimplemented(t *testing.T) {
	if _, err := New(nil).Create(context.Background(), CreateRequest{}); err == nil {
		t.Fatal("没有实现时应返回错误")
	}
}

// S1 的三条契约增量:hello、cancel 返回是否取消、load 一次带回历史。
func TestHelloCancelAndLoadWithHistory(t *testing.T) {
	var sawHistory bool
	inv := &fakeInvoker{historyParam: &sawHistory}
	c := New(inv)

	rep, err := c.Hello(context.Background(), HelloRequest{ClientName: "ada_chat", Extensions: []string{"bot"}})
	if err != nil || rep.Server != "ada" || rep.Version != "1.0.0" {
		t.Fatalf("hello 结果不符: %+v err=%v", rep, err)
	}
	if len(rep.Caps.Tools) != 1 || rep.Caps.Tools[0] != "read_file" || len(rep.Extensions) != 1 {
		t.Fatalf("hello 能力/扩展未解析: %+v", rep)
	}

	ok, err := c.Cancel(context.Background(), "s1")
	if err != nil || !ok {
		t.Fatalf("cancel 应返回 cancelled=true: %v err=%v", ok, err)
	}

	load, err := c.LoadWithHistory(context.Background(), LoadRequest{SessionID: "s1"})
	if err != nil || load.Session.ID != "s1" || len(load.Updates) != 1 {
		t.Fatalf("loadWithHistory 结果不符: %+v err=%v", load, err)
	}
	if load.Updates[0].Kind != UpdateAssistantDelta {
		t.Fatalf("历史更新 kind 不符: %+v", load.Updates[0])
	}
	if !sawHistory {
		t.Fatal("LoadWithHistory 必须把 history=true 传给实现")
	}

	// 结果不是合法 JSON 时按 EINVALID 报错,而不是静默当成 false。
	if _, err := New(badInvoker{method: MethodSessionCancel}).Cancel(context.Background(), "s1"); err == nil {
		t.Fatal("非法 cancel 结果应报错")
	}
	if _, err := New(badInvoker{method: MethodHello}).Hello(context.Background(), HelloRequest{}); err == nil {
		t.Fatal("非法 hello 结果应报错")
	}
}

// badInvoker 对指定方法返回非法 JSON。
type badInvoker struct{ method string }

func (b badInvoker) Invoke(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	if method != b.method {
		return nil, errors.New("unknown")
	}
	return json.RawMessage(`not-json`), nil
}
