package bridge_test

// 工具索引注入:没直接暴露给模型的工具,以「名字 + 一行说明」随每次请求注入一条
// system 消息,模型再用 tool_find / tool_exec 访问。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// mountToolIndexHelper 挂上 seam-tools + 若干工具 + tool-helper(autoInject)。
func mountToolIndexHelper(t *testing.T, cfg map[string]any) (*kernaltest.App, *seamtools.Registry) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := mountPlugin(t, app, seamtools.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	// 4 个假工具:read_file 属「重要,直接暴露」,其余三个应只出现在索引里。
	for _, name := range []string{"read_file", "http_request", "memory_write", "git_commit"} {
		n := name
		if _, err := reg.Register(seamtools.ToolDef{
			Name: n, Summary: n + " 的一句话说明",
			Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
				return seamtools.Result{Status: seamtools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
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
	f, err := mountPlugin(t, app, p, contract.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 tool-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("tool-helper 未就绪: %v", err)
	}
	return app, reg
}

// request 造一条最小请求:system + user。带会话 id,这样注入会上报给宿主
// (与真实运行一致;没有会话 id 时上报会被跳过)。
func toolIndexRequest(extra ...llm.Message) *llm.Request {
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "你是助手"}}},
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "帮我看看"}}},
	}
	msgs = append(msgs, extra...)
	return &llm.Request{Model: "replay", SessionID: "sess-1", TurnID: "turn-1", Messages: msgs}
}

// TestToolIndexInjected 守住注入内容:列隐藏工具、不列已暴露的、带 find/exec 用法。
func TestToolIndexInjected(t *testing.T) {
	app, _ := mountToolIndexHelper(t, map[string]any{
		"autoInject": true, "exposeAll": false, "maxDescRune": 40,
		"expose": []string{"read_file", "tool_find", "tool_exec"},
	})
	got, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	req, ok := got.(*llm.Request)
	if !ok {
		t.Fatalf("返回值应还原成 *llm.Request,实际 %T", got)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("应注入 1 条工具索引,实际 %d 条", len(req.Messages))
	}
	injected := req.Messages[1]
	if injected.Role != llm.RoleSystem {
		t.Fatalf("注入消息应是 system: %+v", injected)
	}
	text := injected.Text()
	for _, want := range []string{"【工具索引】", "http_request", "memory_write", "git_commit", "tool_find", "tool_exec"} {
		if !strings.Contains(text, want) {
			t.Fatalf("索引缺少 %q:\n%s", want, text)
		}
	}
	// 已直接暴露的工具不该再出现在索引里(重复列出等于白花 token)。
	if strings.Contains(text, "- read_file") {
		t.Fatalf("已暴露的 read_file 不该进索引:\n%s", text)
	}
	if !strings.Contains(text, "以下 3 个工具没有直接加载") {
		t.Fatalf("应说明隐藏工具数量:\n%s", text)
	}
}

// TestToolIndexBudget 守住预算:条数与描述长度都会被裁剪,并给出「用 tool_find 查全部」。
func TestToolIndexBudget(t *testing.T) {
	app, _ := mountToolIndexHelper(t, map[string]any{
		"autoInject": true, "exposeAll": false,
		"expose":        []string{"tool_find", "tool_exec"},
		"maxIndexTools": 2, "maxDescRune": 4,
	})
	got, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatal(err)
	}
	text := got.(*llm.Request).Messages[1].Text()
	if !strings.Contains(text, "另有 2 个未列出") {
		t.Fatalf("超过 maxIndexTools 时应提示查全部:\n%s", text)
	}
	// 描述截到 4 个字符:原句是「X 的一句话说明」,截断后带省略号。
	if !strings.Contains(text, "http…") && !strings.Contains(text, "http_…") {
		t.Fatalf("描述应按 maxDescRune 截断:\n%s", text)
	}
}

// TestToolIndexReportsContext 守住界面展示:注入后经 control/update 上报
// context/injected,桌面据此显示「上下文注入 · 工具索引」行(与记忆召回同一条通道)。
func TestToolIndexReportsContext(t *testing.T) {
	app, _ := mountToolIndexHelper(t, map[string]any{
		"autoInject": true, "exposeAll": false,
		"expose":       []string{"read_file", "tool_find", "tool_exec"},
		"injectSource": "工具索引",
	})

	type report struct {
		Kind      string
		SessionID string
		TurnID    string
		Source    string
		Text      string
	}
	got := make(chan report, 4)
	dispose := app.Root().On("control/update", func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		m, ok := args[0].(map[string]any)
		if !ok {
			return nil, nil
		}
		r := report{}
		r.Kind, _ = m["kind"].(string)
		r.SessionID, _ = m["sessionId"].(string)
		r.TurnID, _ = m["turnId"].(string)
		if data, ok := m["data"].(map[string]any); ok {
			r.Source, _ = data["source"].(string)
			r.Text, _ = data["text"].(string)
		}
		got <- r
		return nil, nil
	})
	t.Cleanup(func() { _ = dispose(context.Background()) })

	if _, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest()); err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}

	select {
	case r := <-got:
		if r.Kind != "context/injected" || r.SessionID != "sess-1" || r.TurnID != "turn-1" {
			t.Fatalf("上报字段不对: %+v", r)
		}
		if r.Source != "工具索引" {
			t.Fatalf("来源标签应可配置,实际 %q", r.Source)
		}
		// 上报正文就是注入正文:界面上展开能看到完整清单,含隐藏工具的名字。
		for _, want := range []string{"【工具索引】", "http_request", "memory_write", "tool_find"} {
			if !strings.Contains(r.Text, want) {
				t.Fatalf("上报正文缺少 %q:\n%s", want, r.Text)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tool-helper 没有上报 context/injected")
	}
}

// TestToolIndexNoReportWhenAllExposed 守住「没有注入就不该有展示行」:
// exposeAll 时既不注入也不上报,界面不会出现空的过程行。
func TestToolIndexNoReportWhenAllExposed(t *testing.T) {
	app, _ := mountToolIndexHelper(t, map[string]any{"autoInject": true, "exposeAll": true})
	got := make(chan struct{}, 4)
	dispose := app.Root().On("control/update", func(context.Context, contract.Context, []any) (any, error) {
		got <- struct{}{}
		return nil, nil
	})
	t.Cleanup(func() { _ = dispose(context.Background()) })

	if _, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
		t.Fatal("exposeAll 时不该上报 context/injected")
	case <-time.After(200 * time.Millisecond):
	}
}

// TestToolIndexIsOrderedDeterministically 守住注入与上报的稳定性:
// 工具按名字排序,同一份注册表两次注入的正文一致(便于对比与截图)。
func TestToolIndexIsOrderedDeterministically(t *testing.T) {
	app, _ := mountToolIndexHelper(t, map[string]any{
		"autoInject": true, "exposeAll": false, "expose": []string{"read_file", "tool_find", "tool_exec"},
	})
	first, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatal(err)
	}
	a := first.(*llm.Request).Messages[1].Text()
	b := second.(*llm.Request).Messages[1].Text()
	if a != b {
		t.Fatalf("两次注入不一致:\n%s\n---\n%s", a, b)
	}
	if i, j := strings.Index(a, "git_commit"), strings.Index(a, "http_request"); i < 0 || j < 0 || i > j {
		t.Fatalf("索引应按名字排序:\n%s", a)
	}
}

// exposeAll(旧行为)、没有隐藏工具、同一请求已带标记。
func TestToolIndexSkips(t *testing.T) {
	// exposeAll=true:全部直接暴露,不产生索引消息。
	app, _ := mountToolIndexHelper(t, map[string]any{"autoInject": true, "exposeAll": true})
	got, err := app.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.(*llm.Request).Messages); n != 2 {
		t.Fatalf("exposeAll 时不该注入,实际 %d 条", n)
	}

	// 没开 autoInject:不注入。
	appOff, _ := mountToolIndexHelper(t, map[string]any{"autoInject": false, "exposeAll": false, "expose": []string{"read_file"}})
	got, err = appOff.Root().Waterfall(context.Background(), llm.EventRequest, toolIndexRequest())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.(*llm.Request).Messages); n != 2 {
		t.Fatalf("未开 autoInject 时不该注入,实际 %d 条", n)
	}

	// 已带标记:同一请求被重复派发时不重复插入。
	app2, _ := mountToolIndexHelper(t, map[string]any{"autoInject": true, "exposeAll": false, "expose": []string{"read_file"}})
	already := toolIndexRequest(llm.Message{
		Role:    llm.RoleSystem,
		Content: []llm.Block{{Kind: llm.BlockText, Text: "【工具索引】\n(旧索引)"}},
	})
	got, err = app2.Root().Waterfall(context.Background(), llm.EventRequest, already)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.(*llm.Request).Messages); n != 3 {
		t.Fatalf("已带索引时不应重复注入,实际 %d 条", n)
	}
}
