package bridge_test

// ask-helper(TS)通过 ada:ask 走通:多题/自由输入/确认/通知/超时/无通道。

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
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type bridgeAsker struct {
	mode   string
	req    ask.Request
	notify *ask.Notification
}

func (f *bridgeAsker) Name() string { return "fake" }
func (f *bridgeAsker) Ask(_ context.Context, req ask.Request) (ask.Answer, error) {
	f.req = req
	switch f.mode {
	case "timeout":
		return ask.Answer{}, context.DeadlineExceeded
	case "cancel":
		return ask.Answer{}, context.Canceled
	}
	out := ask.Answer{}
	for i, q := range req.Questions {
		if i == 0 && len(q.Options) > 0 {
			out.Answers = append(out.Answers, ask.ItemAnswer{ID: q.ID, OptionID: q.Options[0].ID, Text: q.Options[0].Label})
			continue
		}
		out.Answers = append(out.Answers, ask.ItemAnswer{ID: q.ID, Text: "补充说明"})
	}
	return out, nil
}
func (f *bridgeAsker) Notify(_ context.Context, n ask.Notification) error {
	f.notify = &n
	return nil
}

func mountAskHelper(t *testing.T, fake *bridgeAsker) (*seamtools.Registry, *ask.Registry) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p kernel.Plugin) {
		t.Helper()
		if _, err := app.Plugin(p, kernel.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin())
	mount(ask.Plugin())
	reg, err := kernel.Service[*ask.Registry](app.Root(), ask.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if fake != nil {
		if _, err := reg.Register(fake); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := plugin.Load("../../plugins/tool/ask-helper")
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
	tl, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tl, reg
}

func invokeAsk(t *testing.T, reg *seamtools.Registry, name, args string) seamtools.Result {
	t.Helper()
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: "sess-1", Args: json.RawMessage(args)})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	return res
}

func askText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestJSAskHelperMultiple(t *testing.T) {
	fake := &bridgeAsker{}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "ask_user", `{"questions":[
		{"question":"要继续吗?","options":["继续","停止"],"allowFreeText":true},
		{"question":"有什么补充?"}
	]}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("多题失败: %+v", res)
	}
	got := askText(res)
	for _, want := range []string{"1. 要继续吗? → 用户选择: 继续", "2. 有什么补充? → 用户回答: 补充说明"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q:\n%s", want, got)
		}
	}
	if len(fake.req.Questions) != 2 || fake.req.Questions[0].ID != "q1" || fake.req.Questions[1].AllowFreeText != true {
		t.Fatalf("请求不符: %+v", fake.req)
	}
}

func TestJSAskHelperConfirmAndNotify(t *testing.T) {
	fake := &bridgeAsker{}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "confirm", `{"question":"继续吗?"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(askText(res), "用户选择: 是") {
		t.Fatalf("confirm 失败: %+v", res)
	}
	res = invokeAsk(t, reg, "notify_user", `{"text":"构建完成","title":"构建","level":"success"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(askText(res), "已通知用户") {
		t.Fatalf("notify 失败: %+v", res)
	}
	if fake.notify == nil || fake.notify.Level != "success" {
		t.Fatalf("通知未送达: %+v", fake.notify)
	}
}

func TestJSAskHelperTimeoutAndNoChannel(t *testing.T) {
	fake := &bridgeAsker{mode: "timeout"}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "ask_user", `{"question":"q"}`)
	if res.Status != seamtools.StatusTimeout {
		t.Fatalf("超时应返回 timeout: %+v", res)
	}
	reg2, _ := mountAskHelper(t, nil)
	res = invokeAsk(t, reg2, "ask_user", `{"question":"q"}`)
	if res.Status != seamtools.StatusDenied || !strings.Contains(askText(res), "提问通道") {
		t.Fatalf("无通道应 denied: %+v", res)
	}
}
