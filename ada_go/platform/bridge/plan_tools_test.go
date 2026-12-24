package bridge_test

// plan 工具已迁到 TS(plugins/core/plan/plugin.ts):参数、文本与事件语义
// 必须和旧 Go 实现一致。这里守住 set/update/show、边界错误与「无会话上下文拒绝」。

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
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestJSPlanTools(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin) {
		t.Helper()
		if _, err := mountPlugin(t, app, p, contract.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(session.Plugin())
	mount(memory.Plugin())
	mount(seamtools.Plugin())

	manifest, err := plugin.Load("../../plugins/core/plan")
	if err != nil {
		t.Fatalf("读取 plan 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	bp, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 plan 插件失败: %v", err)
	}
	bf, err := mountPlugin(t, app, bp, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 plan 插件失败: %v", err)
	}
	if err := bf.Ready(context.Background()); err != nil {
		t.Fatalf("plan 插件未就绪: %v", err)
	}

	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "plan-ts"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := session.WithSession(context.Background(), sess)

	call := func(name, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			Name: name, SessionID: sess.ID(), Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用 %s 失败: %v", name, err)
		}
		return res
	}
	text := func(res seamtools.Result) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}

	// 还没有计划时,show 给一句明确文案而不是错误。
	if got := text(call("plan_show", `{}`)); got != "当前没有计划" {
		t.Fatalf("空计划 show 文案不对: %q", got)
	}

	res := call("plan_set", `{"title":"发布","steps":[{"content":"写代码"},{"content":"跑测试","priority":"high"}]}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("plan_set 失败: %+v", res)
	}
	got := text(res)
	for _, want := range []string{"# 当前计划: 发布", "1. [ ] 写代码", "2. [ ] 跑测试 (high)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("plan_set 文本缺少 %q:\n%s", want, got)
		}
	}

	res = call("plan_update", `{"index":1,"status":"completed"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "1. [x] 写代码") {
		t.Fatalf("plan_update 结果不对: %+v", res)
	}

	// show 返回同一份计划。
	if got := text(call("plan_show", `{}`)); !strings.Contains(got, "2. [ ] 跑测试 (high)") {
		t.Fatalf("plan_show 没有读到最新计划:\n%s", got)
	}

	// 边界:越界 index 是工具错误;非法 status 在 schema 层就被拒(与旧 Go 版同一份
	// schema,枚举校验先于 handler)。
	res = call("plan_update", `{"index":9,"status":"pending"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "index 超出范围: 9(共 2 步)") {
		t.Fatalf("越界 index 应报错: %+v", res)
	}
	res = call("plan_update", `{"index":1,"status":"bogus"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(strings.ToLower(text(res)), "status") {
		t.Fatalf("非法 status 应被拒绝: %+v", res)
	}

	// 没有会话上下文时必须拒绝,不能写到任意会话。
	res, err = reg.Invoke(context.Background(), seamtools.CallInfo{Name: "plan_show", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "会话") {
		t.Fatalf("缺少会话上下文应失败: %+v", res)
	}

	// set + update 各写一条计划事件(与旧实现一致)。
	events, err := sess.Events(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	planEvents := 0
	for _, ev := range events {
		if ev.Type == planseam.EventUpdated {
			planEvents++
		}
	}
	if planEvents != 2 {
		t.Fatalf("set + update 应写两条计划事件,实际 %d", planEvents)
	}
}
