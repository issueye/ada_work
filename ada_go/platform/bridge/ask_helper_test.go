package bridge_test

// ask-helper(TS)通过 ada:ask 走通:多题/自由输入/确认/通知/超时/无通道。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type bridgeAsker struct {
	mode       string
	supplement bool
	req        ask.Request
	notify     *ask.Notification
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
		if q.Multiple && len(q.Options) > 0 {
			// 多选:勾前两项,回答带 optionIds(seam 会归一成 OptionIDs + 第一项)。
			ids := []string{q.Options[0].ID}
			labels := []string{q.Options[0].Label}
			if len(q.Options) > 1 {
				ids = append(ids, q.Options[1].ID)
				labels = append(labels, q.Options[1].Label)
			}
			text := strings.Join(labels, "、")
			if f.supplement {
				text = "注意 X"
			}
			out.Answers = append(out.Answers, ask.ItemAnswer{ID: q.ID, OptionIDs: ids, Text: text})
			continue
		}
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
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin) {
		t.Helper()
		if _, err := mountPlugin(t, app, p, contract.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin())
	mount(ask.Plugin())
	reg, err := contract.Service[*ask.Registry](app.Root(), ask.ServiceName)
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
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}
	tl, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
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

// TestJSAskHelperMultiSelect 覆盖多选:multiple 透传到 seam,回答按 optionIds 列成多选文案。
func TestJSAskHelperMultiSelect(t *testing.T) {
	fake := &bridgeAsker{}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "ask_user", `{"question":"要开哪些检查?","options":["单元测试","集成测试","静态检查"],"multiple":true}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("多选失败: %+v", res)
	}
	if got := askText(res); got != "用户选择: 单元测试、集成测试" {
		t.Fatalf("多选文案不对: %q", got)
	}
	if len(fake.req.Questions) != 1 || !fake.req.Questions[0].Multiple {
		t.Fatalf("multiple 没有透传到 seam: %+v", fake.req.Questions)
	}
	// 多选在 questions[] 里同样生效,并可与自由输入同时开。
	res = invokeAsk(t, reg, "ask_user", `{"questions":[
		{"question":"要回收哪些?","options":["A","B","C"],"multiple":true},
		{"question":"补充?","allowFreeText":true}
	]}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("多题多选失败: %+v", res)
	}
	got := askText(res)
	for _, want := range []string{"1. 要回收哪些? → 用户选择: A、B", "2. 补充? → 用户回答: 补充说明"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q:\n%s", want, got)
		}
	}
	if !fake.req.Questions[0].Multiple {
		t.Fatalf("questions[] 里的 multiple 没透传: %+v", fake.req.Questions)
	}
}

// TestJSAskHelperMultiSelectSupplement 选项与自由输入同时有时,补充说明不能被丢掉。
func TestJSAskHelperMultiSelectSupplement(t *testing.T) {
	fake := &bridgeAsker{supplement: true}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "ask_user", `{"question":"要开哪些检查?","options":["单元测试","集成测试"],"multiple":true,"allowFreeText":true}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("多选补充失败: %+v", res)
	}
	if got := askText(res); got != "用户选择: 单元测试、集成测试；补充: 注意 X" {
		t.Fatalf("补充说明没有被带上: %q", got)
	}
}

// TestJSAskHelperMultipleIgnoredWithoutOptions 没有选项时 multiple 不生效(没东西可勾)。
func TestJSAskHelperMultipleIgnoredWithoutOptions(t *testing.T) {
	fake := &bridgeAsker{}
	reg, _ := mountAskHelper(t, fake)
	res := invokeAsk(t, reg, "ask_user", `{"question":"还有什么?","multiple":true}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(askText(res), "补充说明") {
		t.Fatalf("无选项时按自由输入处理: %+v", res)
	}
	if fake.req.Questions[0].Multiple {
		t.Fatalf("没有选项不该带 multiple: %+v", fake.req.Questions[0])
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
