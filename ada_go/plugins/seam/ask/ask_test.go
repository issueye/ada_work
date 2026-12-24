package ask_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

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
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(ask.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*ask.Registry](app.Root(), ask.ServiceName)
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
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(ask.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*ask.Registry](app.Root(), ask.ServiceName)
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

// TestAskMultipleSelect 覆盖多选:选中的多项都留下,回答归一成 OptionIDs + 第一项 OptionID。
func TestAskMultipleSelect(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionIDs: []string{"b", "a"}}}}
	ans, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "要哪些?", Multiple: true,
		Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}, {ID: "c", Label: "C"}},
	}}})
	if err != nil {
		t.Fatalf("多选应通过: %v", err)
	}
	if len(ans.Answers) != 1 {
		t.Fatalf("回答数量不对: %+v", ans)
	}
	got := ans.Answers[0]
	if len(got.OptionIDs) != 2 || got.OptionIDs[0] != "b" || got.OptionIDs[1] != "a" {
		t.Fatalf("多选顺序应保持原样: %+v", got)
	}
	if got.OptionID != "b" {
		t.Fatalf("OptionID 应取第一项: %+v", got)
	}
}

// TestAskMultipleRejectsOnSingle 单选题目不允许一次选多项(漏配 Multiple 的提示要清楚)。
func TestAskMultipleRejectsOnSingle(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionIDs: []string{"a", "b"}}}}
	_, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "选哪个?",
		Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}},
	}}})
	if !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("单选选多项应拒绝: %v", err)
	}
}

// TestAskMultipleNormalizesSingle 只填 OptionID 的旧通道在多选题里也归一成 OptionIDs。
func TestAskMultipleNormalizesSingle(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionID: "a"}}}
	ans, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "要哪些?", Multiple: true,
		Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}},
	}}})
	if err != nil {
		t.Fatalf("多选只选一项应通过: %v", err)
	}
	if len(ans.Answers[0].OptionIDs) != 1 || ans.Answers[0].OptionIDs[0] != "a" {
		t.Fatalf("没有归一成 OptionIDs: %+v", ans.Answers[0])
	}
}

// TestAskMultipleDedupesAndRejectsUnknown 重复项视为一项;多选里也有越界选项拒绝。
func TestAskMultipleDedupesAndRejectsUnknown(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionIDs: []string{"a", "a"}}}}
	ans, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "要哪些?", Multiple: true,
		Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}},
	}}})
	if err != nil || len(ans.Answers[0].OptionIDs) != 1 {
		t.Fatalf("重复项应去重: %+v %v", ans, err)
	}
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionIDs: []string{"a", "zzz"}}}}
	if _, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "要哪些?", Multiple: true,
		Options: []ask.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}},
	}}}); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("多选里的越界选项应拒绝: %v", err)
	}
}

// TestAskMultipleAllowsTextOnly 多选也可以只用自由输入回答(选项一个都不勾)。
func TestAskMultipleAllowsTextOnly(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", Text: "都不选,先看一下"}}}
	ans, err := ask.Ask(context.Background(), reg, "", ask.Request{Questions: []ask.Question{{
		ID: "q1", Question: "要哪些?", Multiple: true, AllowFreeText: true,
		Options: []ask.Option{{ID: "a", Label: "A"}},
	}}})
	if err != nil || ans.Answers[0].Text != "都不选,先看一下" {
		t.Fatalf("多选自由输入应通过: %+v %v", ans, err)
	}
}
