package askhelper_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeAsker struct {
	answers func(req ask.Request) ask.Answer
	err     error
	req     ask.Request
	notify  *ask.Notification
}

func (f *fakeAsker) Name() string { return "fake" }
func (f *fakeAsker) Ask(_ context.Context, req ask.Request) (ask.Answer, error) {
	f.req = req
	if f.answers != nil {
		return f.answers(req), f.err
	}
	return ask.Answer{}, f.err
}
func (f *fakeAsker) Notify(_ context.Context, n ask.Notification) error {
	f.notify = &n
	return f.err
}

func mount(t *testing.T) (*tools.Registry, *fakeAsker) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p kernel.Plugin) {
		t.Helper()
		if _, err := app.Plugin(p, kernel.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(tools.Plugin())
	mount(ask.Plugin())
	reg, err := kernel.Service[*ask.Registry](app.Root(), ask.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeAsker{answers: func(req ask.Request) ask.Answer {
		out := ask.Answer{}
		for _, q := range req.Questions {
			out.Answers = append(out.Answers, ask.ItemAnswer{ID: q.ID, OptionID: "opt-1", Text: "继续"})
		}
		return out
	}}
	if _, err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load(".")
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}
	tl, err := kernel.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tl, fake
}

func call(t *testing.T, reg *tools.Registry, name, args string) tools.Result {
	t.Helper()
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: name, SessionID: "sess-1", Args: json.RawMessage(args)})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	return res
}

func text(res tools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestAskUser(t *testing.T) {
	reg, fake := mount(t)
	res := call(t, reg, "ask_user", `{"question":"要继续吗?","options":["继续","停止"]}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "用户选择: 继续") {
		t.Fatalf("ask_user 结果不对: %+v", res)
	}
	if len(fake.req.Questions) != 1 {
		t.Fatalf("应只有一题: %+v", fake.req)
	}
	q := fake.req.Questions[0]
	if q.Question != "要继续吗?" || len(q.Options) != 2 || q.AllowFreeText || q.ID != "q1" {
		t.Fatalf("提问请求不对: %+v", q)
	}
	if q.Options[0].ID != "opt-1" || q.Options[1].Label != "停止" {
		t.Fatalf("选项编号不对: %+v", q.Options)
	}
}

func TestAskUserFreeText(t *testing.T) {
	reg, fake := mount(t)
	fake.answers = func(req ask.Request) ask.Answer {
		return ask.Answer{Answers: []ask.ItemAnswer{{ID: req.Questions[0].ID, Text: "换一种方式"}}}
	}
	res := call(t, reg, "ask_user", `{"question":"怎么做?"}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "用户回答: 换一种方式") {
		t.Fatalf("自由输入结果不对: %+v", res)
	}
	if !fake.req.Questions[0].AllowFreeText {
		t.Fatal("没有选项时应允许自由输入")
	}
}

func TestAskUserMultiple(t *testing.T) {
	reg, fake := mount(t)
	fake.answers = func(req ask.Request) ask.Answer {
		return ask.Answer{Answers: []ask.ItemAnswer{
			{ID: "q1", OptionID: "opt-2", Text: "停止"},
			{ID: "q2", Text: "部署前先跑测试"},
		}}
	}
	res := call(t, reg, "ask_user", `{"questions":[
		{"question":"要继续吗?","options":["继续","停止"],"allowFreeText":true},
		{"question":"有什么补充?"}
	]}`)
	if res.Status != tools.StatusOK {
		t.Fatalf("多题结果不对: %+v", res)
	}
	got := text(res)
	for _, want := range []string{"1. 要继续吗? → 用户选择: 停止", "2. 有什么补充? → 用户回答: 部署前先跑测试"} {
		if !strings.Contains(got, want) {
			t.Fatalf("多题文本缺少 %q:\n%s", want, got)
		}
	}
	if len(fake.req.Questions) != 2 || fake.req.Questions[1].Question != "有什么补充?" {
		t.Fatalf("多题请求不对: %+v", fake.req.Questions)
	}
}

func TestAskUserTimeout(t *testing.T) {
	reg, fake := mount(t)
	fake.err = context.DeadlineExceeded
	res := call(t, reg, "ask_user", `{"question":"q"}`)
	if res.Status != tools.StatusTimeout || !strings.Contains(text(res), "超时") {
		t.Fatalf("超时应返回 timeout: %+v", res)
	}
}

func TestConfirm(t *testing.T) {
	reg, fake := mount(t)
	fake.answers = func(req ask.Request) ask.Answer {
		return ask.Answer{Answers: []ask.ItemAnswer{{ID: req.Questions[0].ID, OptionID: "yes", Text: "是"}}}
	}
	res := call(t, reg, "confirm", `{"question":"继续吗?"}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "用户选择: 是") {
		t.Fatalf("confirm 结果不对: %+v", res)
	}
	if len(fake.req.Questions) != 1 || len(fake.req.Questions[0].Options) != 2 || fake.req.Questions[0].AllowFreeText {
		t.Fatalf("confirm 请求不对: %+v", fake.req.Questions)
	}
}

func TestNotifyUser(t *testing.T) {
	reg, fake := mount(t)
	res := call(t, reg, "notify_user", `{"text":"构建完成","title":"构建","level":"success"}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "已通知用户") {
		t.Fatalf("notify 结果不对: %+v", res)
	}
	if fake.notify == nil || fake.notify.Text != "构建完成" || fake.notify.Level != "success" {
		t.Fatalf("通知请求不对: %+v", fake.notify)
	}
}
