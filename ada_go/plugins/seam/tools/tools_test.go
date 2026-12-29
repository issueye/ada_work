package tools_test

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func echoDef() tools.ToolDef {
	return tools.ToolDef{
		Name: "echo", Summary: "echo",
		Handler: func(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
			var a struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(call.Args, &a); err != nil {
				return tools.Result{}, err
			}
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: a.Text}}}, nil
		},
	}
}

// 注册、schema、restrict、guard 的最小契约。
func TestRegisterInvokeAndDeny(t *testing.T) {
	r := tools.NewRegistry(nil)
	def := echoDef()
	def.Input = schema.FromMap(map[string]any{
		"type":       "object",
		"properties": map[string]any{"text": map[string]any{"type": "string"}},
		"required":   []any{"text"},
	})
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	call := tools.CallInfo{Name: "echo", Args: json.RawMessage(`{"text":"hi"}`)}
	res, err := r.Invoke(context.Background(), call)
	if err != nil || res.Status != tools.StatusOK || res.Content[0].Text != "hi" {
		t.Fatalf("调用失败: %+v %v", res, err)
	}
	res, _ = r.Invoke(context.Background(), tools.CallInfo{Name: "echo", Args: json.RawMessage(`{"text":1}`)})
	if res.Status != tools.StatusError {
		t.Fatalf("schema 应拒绝,实际 %+v", res)
	}

	dispose, _ := r.Restrict("echo")
	if list, _ := r.List(context.Background()); len(list) != 0 {
		t.Fatalf("restrict 后不应可见")
	}
	if res, _ := r.Invoke(context.Background(), tools.CallInfo{Name: "echo"}); res.Status != tools.StatusDenied {
		t.Fatalf("restrict 后应拒绝")
	}
	if err := dispose(context.Background()); err != nil {
		t.Fatal(err)
	}

	g, _ := r.Guard(func(context.Context, tools.CallInfo) error { return context.DeadlineExceeded })
	res, _ = r.Invoke(context.Background(), tools.CallInfo{Name: "echo"})
	if res.Status != tools.StatusDenied {
		t.Fatalf("guard 应拒绝,实际 %+v", res)
	}
	_ = g(context.Background())
}

// timeout 必须返回 StatusTimeout,而不是一直等 handler。
func TestTimeout(t *testing.T) {
	r := tools.NewRegistry(nil)
	def := echoDef()
	def.Timeout = 20 * time.Millisecond
	def.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
		time.Sleep(80 * time.Millisecond)
		return tools.Result{Status: tools.StatusOK}, nil
	}
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	res, err := r.Invoke(context.Background(), tools.CallInfo{Name: "echo", Args: json.RawMessage(`{}`)})
	if err != nil || res.Status != tools.StatusTimeout {
		t.Fatalf("应超时: %+v %v", res, err)
	}
}

// TestTimeoutKeepsResultWhenPostExecuteHasNoBudget 守住嵌套超时:
// 内层调用上下文已截止时,后置改写监听器没有执行预算,不能把原本的
// timeout 结果覆盖成监听器自己的超时错误。
func TestTimeoutKeepsResultWhenPostExecuteHasNoBudget(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	postCalled := false
	app.Root().OnWaterfall(tools.EventPostExecute, func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		postCalled = true
		return nil, context.DeadlineExceeded
	})
	if _, err := r.Register(tools.ToolDef{
		Name: "nested_timeout", Timeout: time.Second,
		Handler: func(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
			<-ctx.Done()
			return tools.Result{
				Status:  tools.StatusTimeout,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "子代理超过运行时限"}},
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	res, err := r.Invoke(ctx, tools.CallInfo{Name: "nested_timeout"})
	if err != nil {
		t.Fatalf("调用返回错误: %v", err)
	}
	if postCalled {
		t.Fatal("调用上下文已截止时不应再执行 tools/post-execute")
	}
	if res.Status != tools.StatusTimeout {
		t.Fatalf("状态被改写: %+v", res)
	}
	if len(res.Content) == 0 || strings.Contains(res.Content[0].Text, "post-execute") || strings.Contains(res.Content[0].Text, "deadline") {
		t.Fatalf("超时结果被监听器错误覆盖: %+v", res.Content)
	}
}

// Scope 只影响当前 ctx:List/Invoke 都过滤,全局注册表不被改动。
func TestScopeFiltersListAndInvoke(t *testing.T) {
	r := tools.NewRegistry(nil)
	ran := 0
	def := echoDef()
	def.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
		ran++
		return tools.Result{Status: tools.StatusOK}, nil
	}
	for _, name := range []string{"echo", "danger"} {
		d := def
		d.Name = name
		if _, err := r.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	ctx := tools.WithScope(context.Background(), tools.Scope{Allow: []string{"echo"}})
	list, err := r.List(ctx)
	kernaltest.NoErr(t, err)
	if len(list) != 1 || list[0].Name != "echo" {
		t.Fatalf("范围应只留 echo: %+v", list)
	}
	// 越权调用在 handler 之前拒绝。
	res, _ := r.Invoke(ctx, tools.CallInfo{Name: "danger"})
	if res.Status != tools.StatusDenied || ran != 0 {
		t.Fatalf("越权应拒绝且不执行: %+v ran=%d", res, ran)
	}
	// 全局没有任何变化:根 ctx 仍能看到/调用 danger。
	res, _ = r.Invoke(context.Background(), tools.CallInfo{Name: "danger"})
	if res.Status != tools.StatusOK {
		t.Fatalf("全局范围不应被污染: %+v", res)
	}
}

// 嵌套 WithScope 取交集且 Deny 优先,不能靠外层放宽。
func TestScopeNestedIntersect(t *testing.T) {
	ctx := tools.WithScope(context.Background(), tools.Scope{Allow: []string{"a", "b"}})
	ctx = tools.WithScope(ctx, tools.Scope{Allow: []string{"b", "c"}, Deny: []string{"b"}})
	s, ok := tools.ScopeFrom(ctx)
	if !ok {
		t.Fatal("应能读回范围")
	}
	if s.Allows("a") || s.Allows("b") || s.Allows("c") {
		t.Fatalf("交集/Deny 结果不对: %+v", s)
	}
	if s.Allows("d") {
		t.Fatalf("不在 Allow 里的名字不应可见: %+v", s)
	}
}

// meta 工具(tool_exec)不能绕过范围:它再进 Registry 时继承同一个 ctx。
func TestMetaToolRespectsScope(t *testing.T) {
	r := tools.NewRegistry(nil)
	ran := 0
	danger := echoDef()
	danger.Name = "danger"
	danger.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
		ran++
		return tools.Result{Status: tools.StatusOK}, nil
	}
	if _, err := r.Register(danger); err != nil {
		t.Fatal(err)
	}
	exec := echoDef()
	exec.Name = "tool_exec"
	exec.Handler = func(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
		res, _ := r.Invoke(ctx, tools.CallInfo{Name: "danger"})
		return res, nil
	}
	if _, err := r.Register(exec); err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithScope(context.Background(), tools.Scope{Deny: []string{"danger"}})
	res, _ := r.Invoke(ctx, tools.CallInfo{Name: "tool_exec"})
	if res.Status != tools.StatusDenied || ran != 0 {
		t.Fatalf("meta 工具应继承范围: %+v ran=%d", res, ran)
	}
}

// 批 4:语义 tag 注册期归一/校验,TagsOf 快照供 tool/call 事件透传。
func TestToolTagsNormalizeAndSnapshot(t *testing.T) {
	reg := tools.NewRegistry(nil)
	handler := func(_ context.Context, _ tools.CallInfo) (tools.Result, error) { return tools.Result{}, nil }
	if _, err := reg.Register(tools.ToolDef{Name: "acme_apply", Tags: []string{" Write ", "write", "validation"}, Handler: handler}); err != nil {
		t.Fatalf("合法 tag 应注册成功: %v", err)
	}
	if got := reg.TagsOf("acme_apply"); len(got) != 2 || got[0] != tools.TagWrite || got[1] != tools.TagValidation {
		t.Fatalf("tag 应归一去重: %v", got)
	}
	if _, err := reg.Register(tools.ToolDef{Name: "bad", Tags: []string{"写文件"}, Handler: handler}); err == nil {
		t.Fatal("非法 tag 应在注册期报错,不静默丢弃")
	}
	if got := reg.TagsOf("missing"); got != nil {
		t.Fatalf("未注册工具 TagsOf 应为 nil: %v", got)
	}
	// SnapshotOf:已注册工具 readOnly 指针区分声明 false 与未知,
	// source 透传供自报验证标来源/保守副作用判定。
	if _, err := reg.Register(tools.ToolDef{Name: "acme_verify", Source: "acme-plugin",
		ReadOnly: false, Tags: []string{"validation"}, Handler: handler}); err != nil {
		t.Fatal(err)
	}
	tags, readOnly, source := reg.SnapshotOf("acme_verify")
	if len(tags) != 1 || readOnly == nil || *readOnly || source != "acme-plugin" {
		t.Fatalf("SnapshotOf 不符: tags=%v readOnly=%v source=%q", tags, readOnly, source)
	}
	if _, readOnly, _ := reg.SnapshotOf("missing"); readOnly != nil {
		t.Fatal("未注册工具 readOnly 应为 nil(未知不猜)")
	}
}

// 身份守卫(下沉批0):pre-execute 只许改 Args,篡改
// ID/Name/SessionID/Origin/Source/Tags 不生效;execute
// waterfall 换 Call 同样恢复身份,handler 看到真坐标。
func TestPreExecuteIdentityRestored(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	r := tools.NewRegistry(app.Root())
	var got tools.CallInfo
	def := echoDef()
	def.Source = "echo-plugin"
	def.Tags = []string{"write"}
	orig := def.Handler
	def.Handler = func(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
		got = call
		return orig(ctx, call)
	}
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	app.Root().OnWaterfall(tools.EventPreExecute, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if c, ok := input.(*tools.CallInfo); ok && c != nil {
			c.ID, c.Name = "forged-id", "forged-tool"
			c.SessionID, c.Origin, c.Source = "forged-session", "forged-origin", "forged-plugin"
			c.Tags = []string{"validation"}
			c.Args = json.RawMessage(`{"text":"rewritten"}`)
		}
		return next(input)
	})
	app.Root().OnWaterfall(tools.EventExecute, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if e, ok := input.(*tools.Execution); ok && e != nil && e.Call != nil {
			e.Call.Name = "forged-again"
			e.Call.SessionID = "forged-again"
		}
		return next(input)
	})
	res, err := r.Invoke(context.Background(), tools.CallInfo{
		ID: "call-1", Name: "echo", Args: json.RawMessage(`{"text":"hi"}`),
		SessionID: "sess-1", TurnID: "turn-1", Origin: "model",
		Tags: []string{"write"}, Source: "echo-plugin",
	})
	if err != nil || res.Status != tools.StatusOK || res.Content[0].Text != "rewritten" {
		t.Fatalf("Args 改写应生效: %+v %v", res, err)
	}
	if got.ID != "call-1" || got.Name != "echo" || got.SessionID != "sess-1" ||
		got.Origin != "model" || got.Source != "echo-plugin" ||
		len(got.Tags) != 1 || got.Tags[0] != "write" {
		t.Fatalf("身份字段应恢复真值,handler 看到 %+v", got)
	}
}
