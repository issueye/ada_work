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
	fake := &fakeAsker{answer: ask.Answer{OptionID: "opt-1", Text: "继续"}}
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
	if fake.req.Question != "要继续吗?" || len(fake.req.Options) != 2 || fake.req.AllowFreeText {
		t.Fatalf("提问请求不对: %+v", fake.req)
	}
	if fake.req.Options[0].ID != "opt-1" || fake.req.Options[1].Label != "停止" {
		t.Fatalf("选项编号不对: %+v", fake.req.Options)
	}
}

func TestAskUserFreeText(t *testing.T) {
	reg, fake := mount(t)
	fake.answer = ask.Answer{Text: "换一种方式"}
	res := call(t, reg, "ask_user", `{"question":"怎么做?"}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "用户回答: 换一种方式") {
		t.Fatalf("自由输入结果不对: %+v", res)
	}
	if !fake.req.AllowFreeText {
		t.Fatal("没有选项时应允许自由输入")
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
	fake.answer = ask.Answer{OptionID: "yes", Text: "是"}
	res := call(t, reg, "confirm", `{"question":"继续吗?"}`)
	if res.Status != tools.StatusOK || !strings.Contains(text(res), "用户选择: 是") {
		t.Fatalf("confirm 结果不对: %+v", res)
	}
	if len(fake.req.Options) != 2 || fake.req.AllowFreeText {
		t.Fatalf("confirm 请求不对: %+v", fake.req)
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
