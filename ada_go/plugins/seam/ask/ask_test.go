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
	notify *ask.Notification
}

func (f *fakeAsker) Name() string { return "fake" }
func (f *fakeAsker) Ask(_ context.Context, _ ask.Request) (ask.Answer, error) {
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
	fake := &fakeAsker{answer: ask.Answer{OptionID: "a"}}
	if _, err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}
	return reg, fake
}

func TestAskValidatesAndAnswers(t *testing.T) {
	reg, _ := mount(t)
	ctx := context.Background()

	if _, err := ask.Ask(ctx, reg, "", ask.Request{}); err == nil {
		t.Fatal("空问题应报错")
	}
	if _, err := ask.Ask(ctx, reg, "", ask.Request{Question: "选哪个?"}); err == nil {
		t.Fatal("没有选项且不允许自由输入应报错")
	}
	if _, err := ask.Ask(ctx, reg, "", ask.Request{
		Question: "选哪个?", Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "a", Label: "B"}},
	}); err == nil {
		t.Fatal("重复选项 id 应报错")
	}
	ans, err := ask.Ask(ctx, reg, "", ask.Request{
		Question: "选哪个?", Options: []ask.Option{{ID: "a", Label: "A"}},
	})
	if err != nil || ans.OptionID != "a" {
		t.Fatalf("回答不对: %+v %v", ans, err)
	}
}

func TestAskMapsTimeoutAndCancel(t *testing.T) {
	reg, fake := mount(t)
	fake.err = context.DeadlineExceeded
	_, err := ask.Ask(context.Background(), reg, "", ask.Request{Question: "q", AllowFreeText: true})
	if !seamerr.Is(err, seamerr.ErrTimeout) {
		t.Fatalf("超时应映射成 ETIMEOUT: %v", err)
	}
	fake.err = context.Canceled
	_, err = ask.Ask(context.Background(), reg, "", ask.Request{Question: "q", AllowFreeText: true})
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
	if _, err := ask.Ask(context.Background(), reg, "", ask.Request{Question: "q", AllowFreeText: true}); !seamerr.Is(err, seamerr.ErrUnimplemented) {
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
