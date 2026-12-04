package ask_test

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

type fakeAsker struct {
	answer ask.Answer
	err    error
	req    ask.Request
	notify *ask.Notification
}

func (f *fakeAsker) Name() string { return "fake" }
func (f *fakeAsker) Ask(_ context.Context, req ask.Request) (ask.Answer, error) {
	f.req = req
	return f.answer, f.err
}
func (f *fakeAsker) Notify(_ context.Context, n ask.Notification) error {
	f.notify = &n
	return f.err
}

func mount(t *testing.T) (*ask.Registry, *fakeAsker) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(ask.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	reg, err := kernel.Service[*ask.Registry](app.Root(), ask.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeAsker{answer: ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionID: "a"}}}}
	if _, err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}
	return reg, fake
}

func TestAskValidatesAndAnswers(t *testing.T) {
	reg, fake := mount(t)
	ctx := context.Background()

	if _, err := ask.Ask(ctx, reg, "", ask.Request{}); err == nil {
		t.Fatal("没有题目应报错")
	}
	if _, err := ask.Ask(ctx, reg, "", ask.Request{Questions: []ask.Question{{Question: "选哪个?"}}}); err == nil {
		t.Fatal("没有选项且不允许自由输入应报错")
	}
	if _, err := ask.Ask(ctx, reg, "", ask.Request{Questions: []ask.Question{
		{ID: "a", Question: "一", AllowFreeText: true},
		{ID: "a", Question: "二", AllowFreeText: true},
	}}); err == nil {
		t.Fatal("题目 id 重复应报错")
	}
	if _, err := ask.Ask(ctx, reg, "", ask.Request{Questions: []ask.Question{{
		Question: "选哪个?",
		Options:  []ask.Option{{ID: "a", Label: "A"}, {ID: "a", Label: "B"}},
	}}}); err == nil {
		t.Fatal("选项 id 重复应报错")
	}
	ans, err := ask.Ask(ctx, reg, "", ask.Request{Questions: []ask.Question{{
		Question: "选哪个?", Options: []ask.Option{{ID: "a", Label: "A"}},
	}}})
	if err != nil || len(ans.Answers) != 1 || ans.Answers[0].OptionID != "a" {
		t.Fatalf("回答不对: %+v %v", ans, err)
	}
	// 题目没给 id 时自动补 q1..。
	if len(fake.req.Questions) != 1 || fake.req.Questions[0].ID != "q1" {
		t.Fatalf("题目 id 没有自动补: %+v", fake.req.Questions)
	}
}

func TestAskRequiresEveryAnswer(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionID: "a"}}}
	_, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{
		{ID: "q1", Question: "一", Options: []ask.Option{{ID: "a", Label: "A"}}},
		{ID: "q2", Question: "二", AllowFreeText: true},
	}})
	if !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("缺一道题的回答应拒绝: %v", err)
	}
}

func TestAskRejectsUnknownOption(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionID: "zzz"}}}
	_, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{
		{ID: "q1", Question: "一", Options: []ask.Option{{ID: "a", Label: "A"}}},
	}})
	if !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("选项不属于该题应拒绝: %v", err)
	}
}

func TestAskMapsTimeoutAndCancel(t *testing.T) {
	reg, fake := mount(t)
	fake.err = context.DeadlineExceeded
	_, err := ask.Ask(context.Background(), reg, "", ask.Single("s1", "q", nil, true))
	if !seamerr.Is(err, seamerr.ErrTimeout) {
		t.Fatalf("超时应映射成 ETIMEOUT: %v", err)
	}
	fake.err = context.Canceled
	_, err = ask.Ask(context.Background(), reg, "", ask.Single("s1", "q", nil, true))
	if !seamerr.Is(err, seamerr.ErrCanceled) {
		t.Fatalf("取消应映射成 ECANCELED: %v", err)
	}
}

func TestAskNoChannel(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(ask.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	reg, err := kernel.Service[*ask.Registry](app.Root(), ask.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ask.Ask(context.Background(), reg, "", ask.Single("s1", "q", nil, true)); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("没有通道应报 EUNIMPLEMENTED: %v", err)
	}
}

func TestNotifyRequiresText(t *testing.T) {
	reg, fake := mount(t)
	if err := ask.Notify(context.Background(), reg, "", ask.Notification{}); err == nil {
		t.Fatal("空通知应报错")
	}
	if err := ask.Notify(context.Background(), reg, "", ask.Notification{Text: "完成"}); err != nil {
		t.Fatal(err)
	}
	if fake.notify == nil || fake.notify.Text != "完成" {
		t.Fatalf("通知没有送达: %+v", fake.notify)
	}
}

func TestFindOption(t *testing.T) {
	options := []ask.Option{{ID: "a", Label: "Apple"}, {ID: "b", Label: "Banana"}}
	if o, ok := ask.FindOption(options, "b"); !ok || o.Label != "Banana" {
		t.Fatal("按 id 找不到")
	}
	if o, ok := ask.FindOption(options, "apple"); !ok || o.ID != "a" {
		t.Fatal("按 label 找不到(应大小写不敏感)")
	}
	if _, ok := ask.FindOption(options, "cherry"); ok {
		t.Fatal("不存在的选项不应命中")
	}
}
