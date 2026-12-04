package controlacp_test

// ACP 提问/通知扩展:多题参数、回答映射、取消映射与 BindAsk 注册。

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	controlacp "github.com/issueye/ada_go_v2/plugins/provider/control-acp"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
)

func TestACPAskAnswered(t *testing.T) {
	client, ep, ctx := acpClient(t, &fakeControl{})
	seen := make(chan map[string]any, 1)
	client.Handle(controlacp.AskMethod, func(_ context.Context, params json.RawMessage) (any, error) {
		var in map[string]any
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		seen <- in
		return map[string]any{"outcome": "answered", "answers": []any{
			map[string]any{"id": "q1", "optionId": "opt-2", "text": "停止"},
			map[string]any{"id": "q2", "text": "补充说明"},
		}}, nil
	})

	ans, err := ep.Ask(ctx, ask.Request{
		SessionID: "s1",
		Questions: []ask.Question{
			{ID: "q1", Question: "继续吗?", Options: []ask.Option{{ID: "opt-1", Label: "继续"}, {ID: "opt-2", Label: "停止"}}, AllowFreeText: true},
			{ID: "q2", Question: "还有什么?", AllowFreeText: true},
		},
		Timeout: 30_000_000_000,
	})
	if err != nil {
		t.Fatalf("提问失败: %v", err)
	}
	if len(ans.Answers) != 2 || ans.Answers[0].OptionID != "opt-2" || ans.Answers[1].Text != "补充说明" {
		t.Fatalf("回答不符: %+v", ans)
	}
	select {
	case in := <-seen:
		if in["sessionId"] != "s1" {
			t.Fatalf("参数不符: %+v", in)
		}
		questions, _ := in["questions"].([]any)
		if len(questions) != 2 {
			t.Fatalf("题目数量不符: %+v", questions)
		}
		first, _ := questions[0].(map[string]any)
		if first["id"] != "q1" || first["question"] != "继续吗?" || first["allowFreeText"] != true {
			t.Fatalf("题目映射不符: %+v", first)
		}
		options, _ := first["options"].([]any)
		if len(options) != 2 {
			t.Fatalf("选项数量不符: %+v", options)
		}
		opt, _ := options[0].(map[string]any)
		if opt["id"] != "opt-1" || opt["label"] != "继续" {
			t.Fatalf("选项映射不符: %+v", opt)
		}
	default:
		t.Fatal("client 没有收到提问")
	}
}

func TestACPAskCancelled(t *testing.T) {
	client, ep, ctx := acpClient(t, &fakeControl{})
	client.Handle(controlacp.AskMethod, func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"outcome": "cancelled"}, nil
	})
	_, err := ep.Ask(ctx, ask.Request{SessionID: "s1", Questions: []ask.Question{{Question: "q", AllowFreeText: true}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应映射成 context.Canceled: %v", err)
	}
}

func TestACPNotify(t *testing.T) {
	client, ep, ctx := acpClient(t, &fakeControl{})
	seen := make(chan map[string]any, 1)
	client.Handle(controlacp.NotifyMethod, func(_ context.Context, params json.RawMessage) (any, error) {
		var in map[string]any
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		seen <- in
		return map[string]any{}, nil
	})
	if err := ep.Notify(ctx, ask.Notification{SessionID: "s1", Title: "构建", Text: "完成", Level: "success"}); err != nil {
		t.Fatalf("通知失败: %v", err)
	}
	select {
	case in := <-seen:
		if in["sessionId"] != "s1" || in["title"] != "构建" || in["text"] != "完成" || in["level"] != "success" {
			t.Fatalf("通知参数不符: %+v", in)
		}
	default:
		t.Fatal("client 没有收到通知")
	}
}

func TestACPBindAsk(t *testing.T) {
	client, ep, ctx := acpClient(t, &fakeControl{})
	client.Handle(controlacp.AskMethod, func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"outcome": "answered", "answers": []any{map[string]any{"id": "q1", "text": "好"}}}, nil
	})
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(ask.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	dispose, err := ep.BindAsk(app.Root())
	if err != nil {
		t.Fatalf("BindAsk 失败: %v", err)
	}
	t.Cleanup(func() { _ = dispose(context.Background()) })
	reg, err := kernel.Service[*ask.Registry](app.Root(), ask.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	impl, err := reg.Get(controlacp.AskerName)
	if err != nil {
		t.Fatalf("ACP 通道没有注册: %v", err)
	}
	ans, err := impl.Ask(ctx, ask.Request{SessionID: "s1", Questions: []ask.Question{{ID: "q1", Question: "好吗?", AllowFreeText: true}}})
	if err != nil || len(ans.Answers) != 1 || ans.Answers[0].Text != "好" {
		t.Fatalf("回答不符: %+v %v", ans, err)
	}
}
