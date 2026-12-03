package subagenthelper_test

// tool/subagent-helper 的档案解析、工具交集、结果裁剪与 details。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeBackend struct {
	name   string
	req    subagent.Request
	result *subagent.Result
	err    error
}

func (f *fakeBackend) Name() string { return f.name }
func (f *fakeBackend) Run(_ context.Context, req subagent.Request) (subagent.Result, error) {
	f.req = req
	if f.err != nil || f.result != nil {
		res := subagent.Result{}
		if f.result != nil {
			res = *f.result
		}
		return res, f.err
	}
	return subagent.Result{
		ChildSessionID: "child-1", Status: tools.StatusOK, Summary: strings.Repeat("摘", 30),
		Model: "fast", Steps: 2, ToolCalls: 1,
		Usage: llm.Usage{InputTokens: 5, OutputTokens: 2},
	}, nil
}

func newApp(t *testing.T, cfg map[string]any, fake *fakeBackend) (*kernel.App, *tools.Registry) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(id string, c map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), kernel.NewConfig(c))
		if err != nil {
			t.Fatalf("挂载 %s: %v", id, err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("等待 %s: %v", id, err)
		}
	}
	mount("seam-session", nil)
	mount("session-memory", nil)
	mount("seam-prompts", nil)
	mount("seam-tools", nil)
	mount("seam-subagent", nil)
	raw, _ := app.Root().Service("subagent")
	reg := raw.(*subagent.Registry)
	if _, err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}
	mount("subagent-helper", cfg)

	trRaw, _ := app.Root().Service("tools")
	tr := trRaw.(*tools.Registry)
	for _, name := range []string{"read", "write", "danger"} {
		if _, err := tr.Register(tools.ToolDef{Name: name, Summary: name,
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK}, nil
			}}); err != nil {
			t.Fatal(err)
		}
	}
	return app, tr
}

func parentCtx(t *testing.T, app *kernel.App) context.Context {
	t.Helper()
	raw, err := app.Root().Service("session")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*session.Registry)
	sess, err := reg.Open(context.Background(), "", session.Meta{Title: "父", Workspace: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	return session.WithSession(context.Background(), sess)
}

// TestTimeoutKeepsReplayAndFallbackSummary 守住超时/失败路径:即使没有最终摘要,
// 也要把回放里的最后进展带回给父代理,并保留 transcript details。
func TestTimeoutKeepsReplayAndFallbackSummary(t *testing.T) {
	fake := &fakeBackend{name: "fake", result: &subagent.Result{
		ChildSessionID: "child-timeout", Status: tools.StatusTimeout, Steps: 18, ToolCalls: 29,
		Transcript: []subagent.TranscriptEntry{
			{Kind: "user", Text: "分析核心层"},
			{Kind: "assistant", Text: "最后进展:已看完 internal/netnode 的传输层"},
		},
	}}
	app, tr := newApp(t, map[string]any{
		"defaultAgent": "explore",
		"agents": map[string]any{
			"explore": map[string]any{"prompt": "只读探索"},
		},
	}, fake)
	res, err := tr.Invoke(parentCtx(t, app), tools.CallInfo{
		Name: "subagent", TurnID: "t", StepID: "s",
		Args: json.RawMessage(`{"description":"查核心层","prompt":"分析"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != tools.StatusTimeout {
		t.Fatalf("状态应保留超时: %+v", res)
	}
	text := string(res.Content[0].Text)
	if !strings.Contains(text, "最后进展") || !strings.Contains(text, "[timeout]") {
		t.Fatalf("超时结果应带最后进展: %q", text)
	}
	var details struct {
		Subagent struct {
			ChildSessionID string                     `json:"childSessionId"`
			Status         string                     `json:"status"`
			Transcript     []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details.Subagent.ChildSessionID != "child-timeout" || details.Subagent.Status != "timeout" ||
		len(details.Subagent.Transcript) != 2 {
		t.Fatalf("details 应保留回放: %+v", details.Subagent)
	}
}

// TestBackendErrorKeepsTranscript 守住后端返回 error 且带子会话时的路径:
// 不能直接丢弃 details。
func TestBackendErrorKeepsTranscript(t *testing.T) {
	fake := &fakeBackend{
		name: "fake",
		result: &subagent.Result{
			ChildSessionID: "child-err", Status: tools.StatusError,
			Transcript: []subagent.TranscriptEntry{{Kind: "assistant", Text: "已经找到一半"}},
		},
		err: seamerr.New(seamerr.ErrTimeout, "fake", "读取流式响应失败", false),
	}
	app, tr := newApp(t, map[string]any{
		"defaultAgent": "explore",
		"agents":       map[string]any{"explore": map[string]any{}},
	}, fake)
	res, err := tr.Invoke(parentCtx(t, app), tools.CallInfo{
		Name: "subagent", Args: json.RawMessage(`{"description":"x","prompt":"x"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Details) == 0 || !strings.Contains(string(res.Content[0].Text), "已经找到一半") {
		t.Fatalf("错误路径也应带进展与 details: %+v", res)
	}
}

func TestToolBuildsRequest(t *testing.T) {
	fake := &fakeBackend{name: "fake"}
	app, tr := newApp(t, map[string]any{
		"defaultAgent":   "explore",
		"resultMaxChars": 10,
		"agents": map[string]any{
			"explore": map[string]any{
				"prompt": "你是只读探索子代理", "model": "fast", "timeoutSeconds": 60,
				"tools": map[string]any{"allow": []any{"read"}},
			},
		},
	}, fake)
	ctx := parentCtx(t, app)
	res, err := tr.Invoke(ctx, tools.CallInfo{Name: "subagent", TurnID: "t", StepID: "s",
		Args: json.RawMessage(`{"description":"查","prompt":"找函数"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != tools.StatusOK || res.Usage == nil || res.Usage.InputTokens != 5 {
		t.Fatalf("结果不对: %+v", res)
	}
	if len(fake.req.Tools.Allow) != 1 || fake.req.Tools.Allow[0] != "read" {
		t.Fatalf("工具范围 = %+v", fake.req.Tools)
	}
	foundDeny := false
	for _, d := range fake.req.Tools.Deny {
		if d == "subagent" {
			foundDeny = true
		}
	}
	if !foundDeny {
		t.Fatalf("递归工具应默认 deny: %+v", fake.req.Tools)
	}
	if fake.req.ParentSessionID == "" || fake.req.Depth != 1 || fake.req.Model != "fast" {
		t.Fatalf("请求字段不对: %+v", fake.req)
	}
	if !strings.Contains(string(res.Content[0].Text), "截断") {
		t.Fatalf("摘要应按 10 runes 截断: %q", res.Content[0].Text)
	}
	var details struct {
		Subagent struct {
			ChildSessionID string `json:"childSessionId"`
			Agent          string `json:"agent"`
			Truncated      bool   `json:"truncated"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details.Subagent.ChildSessionID != "child-1" || details.Subagent.Agent != "explore" || !details.Subagent.Truncated {
		t.Fatalf("details 不对: %+v", details)
	}
}

func TestToolRejectsUnknownProfileAndTool(t *testing.T) {
	fake := &fakeBackend{name: "fake"}
	app, tr := newApp(t, map[string]any{
		"defaultAgent": "explore",
		"agents": map[string]any{
			"explore": map[string]any{"tools": map[string]any{"allow": []any{"nosuch"}}},
		},
	}, fake)
	ctx := parentCtx(t, app)
	res, _ := tr.Invoke(ctx, tools.CallInfo{Name: "subagent", Args: json.RawMessage(`{"prompt":"x","agent":"missing"}`)})
	if res.Status != tools.StatusError {
		t.Fatalf("未知档案应拒绝: %+v", res)
	}
	res, _ = tr.Invoke(ctx, tools.CallInfo{Name: "subagent", Args: json.RawMessage(`{"prompt":"x"}`)})
	if res.Status != tools.StatusError {
		t.Fatalf("未知工具应拒绝: %+v", res)
	}
}

func TestInjectsUsagePrompt(t *testing.T) {
	app, _ := newApp(t, map[string]any{
		"defaultAgent": "explore",
		"agents": map[string]any{
			"explore": map[string]any{"description": "只读探索"},
		},
	}, &fakeBackend{name: "fake"})
	raw, err := app.Root().Service("prompts")
	if err != nil {
		t.Fatal(err)
	}
	pr := raw.(*prompts.Engine)
	asm, err := pr.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	var body string
	for _, s := range asm.Sections {
		if s.Key == "subagent" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatalf("没有注入 subagent 提示: %+v", asm.Sections)
	}
	for _, want := range []string{"什么时候用", "什么时候不用", "prompt 必须自包含", "explore", "子代理只回摘要"} {
		if !strings.Contains(body, want) {
			t.Fatalf("提示缺少 %q:\n%s", want, body)
		}
	}
}

func TestPromptCanBeDisabled(t *testing.T) {
	app, _ := newApp(t, map[string]any{
		"injectPrompt": false,
		"agents": map[string]any{
			"explore": map[string]any{"description": "只读探索"},
		},
	}, &fakeBackend{name: "fake"})
	raw, _ := app.Root().Service("prompts")
	asm, err := raw.(*prompts.Engine).Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range asm.Sections {
		if s.Key == "subagent" {
			t.Fatalf("injectPrompt=false 时不应注册: %+v", s)
		}
	}
}
