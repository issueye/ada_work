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
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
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
	// 时间是独立注入块,追加在**最后**:这样 system+历史对话都在缓存前缀里,
	// 每分钟变化的只有这一小块。
	if len(req.Messages) != 3 {
		t.Fatalf("应新增一条 system 时间块并追加到最后: %+v", req.Messages)
	}
	if base := systemText(&req.Messages[0]); base != "base" {
		t.Fatalf("原有 system 内容不该被改写:\n%s", base)
	}
	if req.Messages[2].Role != seamllm.RoleSystem {
		t.Fatalf("时间块应是最后一条 system: %+v", req.Messages)
	}
	text := systemText(&req.Messages[2])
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
	// 没有 system 也追加到最后:位置与「有 system」时一致,缓存前缀最长。
	if len(req.Messages) != 2 || req.Messages[1].Role != seamllm.RoleSystem {
		t.Fatalf("时间块应追加到最后: %+v", req.Messages)
	}
	if got := systemText(&req.Messages[1]); !strings.Contains(got, "## 当前时间") {
		t.Fatalf("时间没有注入:\n%s", got)
	}
}

// TestJSTimeInjectInlinePosition 守住兼容开关:个别端点不接受尾部 system 时,
// position=inline 退回「插在第一条 system 之后」的旧位置。
func TestJSTimeInjectInlinePosition(t *testing.T) {
	app := mountTimeInject(t, map[string]any{"utcOffsetMinutes": 480, "position": "inline"})
	req := runRequestWaterfall(t, app, &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}})
	if len(req.Messages) != 3 || req.Messages[1].Role != seamllm.RoleSystem {
		t.Fatalf("inline 时应插在首条 system 之后: %+v", req.Messages)
	}
	if !strings.Contains(systemText(&req.Messages[1]), "## 当前时间") {
		t.Fatalf("位置不对: %+v", req.Messages)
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
	// 重试/多步工具循环会对同一个请求反复走 waterfall:时间不能叠成好几段,
	// 位置也不能每轮往后漂(飘一次就整段前缀失效一次)。
	app := mountTimeInject(t, map[string]any{"utcOffsetMinutes": 480})
	req := &seamllm.Request{Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}}
	at := -1
	for i := 0; i < 3; i++ {
		req = runRequestWaterfall(t, app, req)
		found, idx := 0, -1
		for j, m := range req.Messages {
			if strings.Contains(systemText(&m), "## 当前时间") {
				found++
				idx = j
			}
		}
		if found != 1 {
			t.Fatalf("第 %d 次后时间块出现 %d 次,应只有 1 次: %+v", i+1, found, req.Messages)
		}
		if idx != len(req.Messages)-1 {
			t.Fatalf("第 %d 次后时间块应在最后,实际 index %d: %+v", i+1, idx, req.Messages)
		}
		if at >= 0 && idx != at {
			t.Fatalf("时间块位置在重试中漂移: %d → %d", at, idx)
		}
		at = idx
	}
}

// TestJSTimeInjectSitsDeepest 守住缓存前提:时间块是所有注入块里**最深**的一个。
//
// 提示词缓存是前缀缓存:第 0 个字节一变,后面全部重算。时间每分钟(开秒时每秒)变,
// 所以它必须排在技能清单、工具索引、工作区上下文之后、紧贴对话——这样稳定的那一大段
// 仍在缓存里,只有时间之后的对话部分重算。
func TestJSTimeInjectSitsDeepest(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(seamtools.Plugin(), kernel.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	// 一个「只进索引」的工具,索引才有内容可注入。
	reg, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "http_request", Summary: "发一次 HTTP 请求",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	// 技能清单与工具索引都走 insertSystemSection(插到 index 1),会把先插的时间往下推。
	mountInto(t, app, "../../plugins/tool/tool-helper", map[string]any{
		"autoInject": true, "exposeAll": false, "expose": []string{"tool_find", "tool_exec"},
	})
	mountInto(t, app, "../../plugins/policy/time-inject", map[string]any{"utcOffsetMinutes": 480})

	req := &seamllm.Request{SessionID: "sess-1", TurnID: "turn-1", Messages: []seamllm.Message{
		{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
		{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
	}}
	req = runRequestWaterfall(t, app, req)

	timeAt, indexAt, userAt := -1, -1, -1
	for i, m := range req.Messages {
		text := systemText(&m)
		if strings.Contains(text, "## 当前时间") {
			timeAt = i
		}
		if strings.Contains(text, "【工具索引】") {
			indexAt = i
		}
		if m.Role == seamllm.RoleUser {
			userAt = i
		}
	}
	if timeAt < 0 || indexAt < 0 || userAt < 0 {
		t.Fatalf("三个位置都要能找到(time=%d index=%d user=%d): %+v", timeAt, indexAt, userAt, req.Messages)
	}
	// 缓存前缀 = 从第 0 条到时间块之前:时间越靠后,能命中的内容越多。
	// 所以时间必须是**最后一条**,稳定块(工具索引)与整段对话都在它之前。
	if timeAt != len(req.Messages)-1 {
		t.Fatalf("时间块应是最后一条(实际 %d / 共 %d 条): %+v", timeAt, len(req.Messages), req.Messages)
	}
	if indexAt >= timeAt || indexAt >= userAt {
		t.Fatalf("工具索引(%d)应在时间(%d)与 user(%d)之前: %+v", indexAt, timeAt, userAt, req.Messages)
	}
}

// mountInto 把 TS 插件挂到已有 app 上。
func mountInto(t *testing.T, app *kernel.App, dir string, cfg map[string]any) {
	t.Helper()
	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("读取 %s 清单失败: %v", dir, err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 %s 失败: %v", dir, err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", dir, err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("%s 未就绪: %v", dir, err)
	}
}
