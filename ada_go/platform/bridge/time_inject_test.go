package bridge_test

// time-inject 已迁到 TS(plugins/policy/time-inject/plugin.ts):
// 走 llm/request waterfall,把「当前时间」并入第一条 system 消息;
// 只改写请求、不写会话,重试时不叠加。

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func mountTimeInject(t *testing.T, cfg map[string]any) *kernel.App {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	manifest, err := plugin.Load("../../plugins/policy/time-inject")
	if err != nil {
		t.Fatalf("读取 time-inject 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 time-inject 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 time-inject 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("time-inject 未就绪: %v", err)
	}
	return app
}

func TestJSTimeInject(t *testing.T) {
	app := mountTimeInject(t, map[string]any{"title": "当前时间", "utcOffsetMinutes": 480, "includeSeconds": false})

	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) != 2 {
		t.Fatalf("应并进已有 system 消息而不是新增: %+v", req.Messages)
	}
	text := systemText(&req.Messages[0])
	if !strings.Contains(text, "base") {
		t.Fatalf("原有 system 内容被覆盖:\n%s", text)
	}
	if !strings.Contains(text, "## 当前时间") {
		t.Fatalf("缺少标题行:\n%s", text)
	}
	// 固定时区 + 不带秒:2026-12-08 12:34 UTC+08:00
	re := regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2} 星期[日一二三四五六] UTC\+08:00`)
	if !re.MatchString(text) {
		t.Fatalf("时间格式不对:\n%s", text)
	}
	if regexp.MustCompile(`\d{2}:\d{2}:\d{2}`).MatchString(text) {
		t.Fatalf("includeSeconds=false 时不应带秒:\n%s", text)
	}
}

func TestJSTimeInjectNoSystemMessage(t *testing.T) {
	app := mountTimeInject(t, map[string]any{"utcOffsetMinutes": 480})
	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) != 2 || req.Messages[0].Role != seamllm.RoleSystem {
		t.Fatalf("没有 system 时应前置一条: %+v", req.Messages)
	}
	if got := systemText(&req.Messages[0]); !strings.Contains(got, "## 当前时间") {
		t.Fatalf("时间没有注入:\n%s", got)
	}
}

// TestJSTimeInjectReportsContext 守住「注入要能在宿主界面看到」:
// time-inject 经 control/update 上报 context/injected,宿主据此显示上下文注入行。
func TestJSTimeInjectReportsContext(t *testing.T) {
	app := mountTimeInject(t, map[string]any{"title": "当前时间", "utcOffsetMinutes": 480})

	type report struct {
		Kind      string
		SessionID string
		Source    string
		Text      string
	}
	got := make(chan report, 4)
	dispose := app.Root().On("control/update", func(_ context.Context, _ *kernel.Context, args []any) (any, error) {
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
		if data, ok := m["data"].(map[string]any); ok {
			r.Source, _ = data["source"].(string)
			r.Text, _ = data["text"].(string)
		}
		got <- r
		return nil, nil
	})
	t.Cleanup(func() { _ = dispose(context.Background()) })

	req := &seamllm.Request{
		SessionID: "sess-1", TurnID: "turn-1",
		Messages: []seamllm.Message{
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "现在几点"}}},
		},
	}
	runRequestWaterfall(t, app, req)

	select {
	case r := <-got:
		if r.Kind != "context/injected" || r.SessionID != "sess-1" {
			t.Fatalf("上报字段不对: %+v", r)
		}
		if r.Source != "当前时间" || !strings.Contains(r.Text, "## 当前时间") {
			t.Fatalf("上报正文不对: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("time-inject 没有上报 context/injected")
	}
}

func TestJSTimeInjectNotDuplicated(t *testing.T) {
	// 重试/多步工具循环会对同一个请求反复走 waterfall:时间不能叠成好几段。
	app := mountTimeInject(t, map[string]any{"utcOffsetMinutes": 480})
	req := &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}}
	for i := 0; i < 3; i++ {
		req = runRequestWaterfall(t, app, req)
	}
	text := systemText(&req.Messages[0])
	if n := strings.Count(text, "## 当前时间"); n != 1 {
		t.Fatalf("注入段出现 %d 次,应只有 1 次:\n%s", n, text)
	}
	// 注入段作为独立文本块追加,原块保留:三次经过 waterfall 后仍应只有 1 个时间块。
	blocks := req.Messages[0].Content
	if len(blocks) != 2 {
		t.Fatalf("内容块数异常(应为原块+1 个时间块): %+v", blocks)
	}
	if !strings.Contains(blocks[1].Text, "## 当前时间") {
		t.Fatalf("时间块位置异常: %+v", blocks[1])
	}
}
