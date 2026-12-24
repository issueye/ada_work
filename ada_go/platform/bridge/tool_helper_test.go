package bridge_test

// tool-helper 已迁到 TS:ada:tools 提供 list/invoke,tool_find/tool_exec
// 与旧 Go 版同参数、同文案;内层调用仍走注册表(含元数据归因)。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestJSToolHelper(t *testing.T) {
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

	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	var innerCall seamtools.CallInfo
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "echo", Summary: "回显文本", ReadOnly: true,
		Input: schema.FromMap(map[string]any{
			"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}},
		}),
		Handler: func(_ context.Context, call seamtools.CallInfo) (seamtools.Result, error) {
			innerCall = call
			var args struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(call.Args, &args)
			return seamtools.Result{
				Status:  seamtools.StatusOK,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "echo:" + args.Text}},
				Details: json.RawMessage(`{"from":"echo"}`),
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "blocked", Summary: "被 deny 的工具",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			return seamtools.Result{Status: seamtools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "should not run"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "sleepy", Summary: "慢工具(可被超时截断)", Timeout: time.Minute,
		Handler: func(ctx context.Context, _ seamtools.CallInfo) (seamtools.Result, error) {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-ctx.Done():
			}
			return seamtools.Result{Status: seamtools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "late"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	manifest, err := plugin.Load("../../plugins/tool/tool-helper")
	if err != nil {
		t.Fatalf("读取 tool-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 tool-helper 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(map[string]any{"deny": []any{"blocked"}}))
	if err != nil {
		t.Fatalf("挂载 tool-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("tool-helper 未就绪: %v", err)
	}

	sessions, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "tool-helper"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := session.WithSession(context.Background(), sess)

	call := func(name, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			Name: name, SessionID: sess.ID(), TurnID: "t1", StepID: "s1", Args: json.RawMessage(args),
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

	// tool_find:按名字匹配,verbose 附带 input schema。
	res := call("tool_find", `{"query":"echo","verbose":true}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("tool_find 失败: %+v", res)
	}
	got := text(res)
	for _, want := range []string{"命中 1 个工具", "- echo(只读): 回显文本", "input:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("tool_find 文本缺少 %q:\n%s", want, got)
		}
	}

	// tool_exec:透传内层结果与 details,并把外层调用坐标带给内层工具。
	res = call("tool_exec", `{"name":"echo","args":{"text":"hi"}}`)
	if res.Status != seamtools.StatusOK || text(res) != "echo:hi" {
		t.Fatalf("tool_exec 结果不对: %+v", res)
	}
	if string(res.Details) != `{"from":"echo"}` {
		t.Fatalf("details 没有透传: %s", res.Details)
	}
	if innerCall.Origin != "tool_exec" || innerCall.SessionID != sess.ID() ||
		innerCall.TurnID != "t1" || innerCall.StepID != "s1" {
		t.Fatalf("内层调用元数据不对: %+v", innerCall)
	}

	// 默认拒绝 tool_exec 自身;配置里的 deny 也生效。
	res = call("tool_exec", `{"name":"tool_exec"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "不允许被 tool_exec 调用") {
		t.Fatalf("tool_exec 递归应被拒绝: %+v", res)
	}
	res = call("tool_exec", `{"name":"blocked"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "不允许被 tool_exec 调用") {
		t.Fatalf("deny 列表应生效: %+v", res)
	}

	// 未知工具:返回内层调用的失败原因。
	res = call("tool_exec", `{"name":"nope"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "调用工具 nope 失败") {
		t.Fatalf("未知工具应报错: %+v", res)
	}

	// 空名字:完全缺字段会被 schema 拒绝;空白名字由 handler 拒绝(与旧版一致)。
	res = call("tool_exec", `{}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "name") {
		t.Fatalf("缺 name 应被拒绝: %+v", res)
	}
	res = call("tool_exec", `{"name":"   "}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "需要非空的 name") {
		t.Fatalf("空白 name 应报错: %+v", res)
	}
	res = call("tool_find", `{"query":"没有这个工具"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "没有匹配的工具") {
		t.Fatalf("空命中文案不对: %+v", res)
	}

	// timeoutMs 生效:内层被外层预算截断,状态由注册表返回 timeout。
	res = call("tool_exec", `{"name":"sleepy","timeoutMs":50}`)
	if res.Status != seamtools.StatusTimeout || !strings.Contains(text(res), "超时") {
		t.Fatalf("timeoutMs 没有截断内层调用: %+v", res)
	}
}
