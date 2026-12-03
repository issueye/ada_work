package subagenthelper_test

// tool/subagent-helper 的档案解析、工具交集、结果裁剪与 details。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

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
	// run 在返回结果前回放运行期更新,用来验证实时快照的聚合。
	run func(subagent.Request)
}

func (f *fakeBackend) Name() string { return f.name }
func (f *fakeBackend) Run(_ context.Context, req subagent.Request) (subagent.Result, error) {
	f.req = req
	if f.run != nil {
		f.run(req)
	}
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

// TestLiveWindowKeepsLatestTool 守住运行期快照的滑动窗口:前面一条大结果吃掉
// 字符预算后,后续步骤仍要进窗口。旧实现「放不下就不收」,抽屉会停在最初几步,
// 看上去就是「子代理没有实时更新」。
func TestLiveWindowKeepsLatestTool(t *testing.T) {
	huge := strings.Repeat("甲", 46<<10)
	late := strings.Repeat("乙", 20<<10)
	var mu sync.Mutex
	var progress []tools.Progress
	fake := &fakeBackend{name: "fake", run: func(req subagent.Request) {
		if req.OnUpdate == nil {
			return // 没有订阅就没有运行期快照,下面的断言会给出原因。
		}
		for _, u := range []subagent.Update{
			{Kind: "user", Text: "任务:审查 UI 渲染层"},
			{Kind: "step", Step: 1},
			{Kind: "tool", Name: "list_dir", Args: `{"path":"."}`, Status: "running"},
			{Kind: "tool", Name: "list_dir", Args: `{"path":"."}`, Status: "ok", Text: "a.go\nb.go"},
			{Kind: "tool", Name: "read_file", Args: `{"path":"huge.go"}`, Status: "running"},
			{Kind: "tool", Name: "read_file", Args: `{"path":"huge.go"}`, Status: "ok", Text: huge},
			{Kind: "step", Step: 2},
			{Kind: "tool", Name: "read_file", Args: `{"path":"late.go"}`, Status: "running"},
			{Kind: "tool", Name: "read_file", Args: `{"path":"late.go"}`, Status: "ok", Text: late},
			{Kind: "step", Step: 3},
			{Kind: "tool", Name: "todo_write", Args: `{"step":"review"}`, Status: "running"},
			{Kind: "tool", Name: "todo_write", Args: `{"step":"review"}`, Status: "ok", Text: "3 步完成"},
		} {
			req.OnUpdate(u)
		}
	}}
	app, tr := newApp(t, map[string]any{
		"defaultAgent": "explore",
		"agents":       map[string]any{"explore": map[string]any{}},
	}, fake)
	app.Root().On(tools.EventProgress, func(_ context.Context, _ *kernel.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if p, ok := args[0].(tools.Progress); ok {
			mu.Lock()
			progress = append(progress, p)
			mu.Unlock()
		}
		return nil, nil
	})
	ctx := parentCtx(t, app)
	parent, ok := session.FromContext(ctx)
	if !ok || parent == nil {
		t.Fatal("缺少父会话上下文")
	}
	if _, err := tr.Invoke(ctx, tools.CallInfo{
		Name: "subagent", ID: "call-sub-live", SessionID: parent.ID(), TurnID: "t", StepID: "s",
		Args: json.RawMessage(`{"description":"审查","prompt":"看 UI 渲染层"}`),
	}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(progress) == 0 {
		t.Fatal("没有运行期进度")
	}
	var sawStepStart bool
	for _, p := range progress {
		var step struct {
			Subagent struct {
				Steps     int `json:"steps"`
				ToolCalls int `json:"toolCalls"`
			} `json:"subagent"`
		}
		if json.Unmarshal(p.Details, &step) != nil {
			continue
		}
		// 新一步开始时应立即上报,而不是等下一次工具事件顺带刷新。
		if step.Subagent.Steps == 1 && step.Subagent.ToolCalls == 0 {
			sawStepStart = true
		}
	}
	if !sawStepStart {
		t.Fatal("进入新一步后没有立即更新步数")
	}
	var snap struct {
		Subagent struct {
			Status     string                     `json:"status"`
			Steps      int                        `json:"steps"`
			ToolCalls  int                        `json:"toolCalls"`
			Transcript []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(progress[len(progress)-1].Details, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Subagent.Status != "running" || snap.Subagent.Steps != 3 {
		t.Fatalf("最后一条进度应带最新步数: %+v", snap.Subagent)
	}
	if len(snap.Subagent.Transcript) == 0 {
		t.Fatal("运行期快照丢了整段回放")
	}
	first := snap.Subagent.Transcript[0]
	if first.Kind != "user" || first.Text != "任务:审查 UI 渲染层" {
		t.Fatalf("任务说明应固定保留在窗口开头: %+v", first)
	}
	var sawLate bool
	processChars := 0
	for _, e := range snap.Subagent.Transcript[1:] {
		processChars += utf8.RuneCountInString(e.Text) + utf8.RuneCountInString(e.Args)
		if e.Name == "read_file" && strings.Contains(e.Args, "late.go") {
			sawLate = true
		}
		// 单条超过上限的结果不能占满窗口,否则后续记录又会被挤掉。
		if n := utf8.RuneCountInString(e.Text); n > (8<<10)+1 {
			t.Fatalf("单条正文未按上限截断: %d", n)
		}
		if n := utf8.RuneCountInString(e.Args); n > (2<<10)+1 {
			t.Fatalf("单条参数未按上限截断: %d", n)
		}
	}
	if !sawLate {
		t.Fatal("最新一步的工具被早期大结果挤出窗口")
	}
	if last := snap.Subagent.Transcript[len(snap.Subagent.Transcript)-1]; last.Name != "todo_write" {
		t.Fatalf("窗口末尾应是最新记录: %+v", last)
	}
	if processChars > 48<<10 {
		t.Fatalf("运行期窗口超出字符预算: %d", processChars)
	}
	if len(snap.Subagent.Transcript) > 64 {
		t.Fatalf("运行期窗口超出条数预算: %d", len(snap.Subagent.Transcript))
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
