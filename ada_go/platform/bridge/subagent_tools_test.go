package bridge_test

// subagent-helper 已迁到 TS:ada:subagent.run 负责父会话/范围/实时进度,
// 脚本负责档案选择与结果格式化。这里守住结果、details、进度与边界。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeSubagent 回放一段运行期更新并返回固定结果;hook 可替换默认更新序列。
type fakeSubagent struct {
	req  subagent.Request
	hook func(req subagent.Request)
}

func (f *fakeSubagent) Name() string { return "fake" }
func (f *fakeSubagent) Run(_ context.Context, req subagent.Request) (subagent.Result, error) {
	f.req = req
	if f.hook != nil {
		f.hook(req)
	} else {
		for _, u := range []subagent.Update{
			{Kind: "start", ChildSessionID: "child-1", Model: "fast"},
			{Kind: "user", Text: "任务"},
			{Kind: "step", Step: 1},
			{Kind: "tool", Name: "read_file", Args: `{"path":"a.go"}`, Status: "running"},
			{Kind: "tool", Name: "read_file", Args: `{"path":"a.go"}`, Status: "ok", Text: "package a"},
			{Kind: "step", Step: 2},
		} {
			if req.OnUpdate != nil {
				req.OnUpdate(u)
			}
		}
	}
	return subagent.Result{
		ChildSessionID: "child-1", Status: seamtools.StatusOK, Summary: "结论",
		Model: "fast", Steps: 2, ToolCalls: 1,
		Usage: llm.Usage{InputTokens: 3, OutputTokens: 2},
		Transcript: []subagent.TranscriptEntry{
			{Kind: "user", Text: "任务"},
			{Kind: "tool", Name: "read_file", Args: `{"path":"a.go"}`, Status: "ok", Text: "package a"},
			{Kind: "assistant", Text: "结论"},
		},
		Started: time.Now().UTC().Add(-time.Second), Ended: time.Now().UTC(),
	}, nil
}

func mountSubagentHelper(t *testing.T, cfg map[string]any, fake *fakeSubagent) (*kernaltest.App, *seamtools.Registry, *session.Registry, *subagent.Registry) {
	t.Helper()
	return mountSubagentHelperWith(t, cfg, fake)
}

func mountSubagentHelperWith(t *testing.T, cfg map[string]any, backend subagent.Backend) (*kernaltest.App, *seamtools.Registry, *session.Registry, *subagent.Registry) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountOK(t, app, session.Plugin(), nil)
	mountOK(t, app, memory.Plugin(), nil)
	mountOK(t, app, seamtools.Plugin(), nil)
	mountOK(t, app, promptsprovider.Plugin(), nil)
	mountOK(t, app, subagent.Plugin(), nil)

	subs := kernaltest.Service[*subagent.Registry](t, app, subagent.ServiceName)
	if _, err := subs.Register(backend); err != nil {
		t.Fatal(err)
	}
	reg := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	if _, err := reg.Register(seamtools.ToolDef{
		Name: "read_file", Summary: "读文件", ReadOnly: true,
		Input: schema.FromMap(map[string]any{"type": "object"}),
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			return seamtools.Result{Status: seamtools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "package a"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	manifest, err := plugin.Load("../../plugins/tool/subagent-helper")
	if err != nil {
		t.Fatalf("读取 subagent-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 subagent-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, cfg)
	sessions := kernaltest.Service[*session.Registry](t, app, "session")
	return app, reg, sessions, subs
}

func subagentConfig() map[string]any {
	return map[string]any{
		"defaultAgent": "explore",
		"agents": map[string]any{
			"explore": map[string]any{
				"description": "只读探索", "prompt": "只读", "model": "fast",
				"timeoutSeconds": 60,
				"tools":          map[string]any{"allow": []any{"read_file"}},
			},
		},
	}
}

// 说明注入走 ada:prompt.section:注册进 prompts 引擎(Order 30),不是 llm/request
// waterfall(子代理运行期间同一运行时正忙,waterfall 会撞监听上限)。
// 这条链路是「JS 模块 → 宿主回调 → 内核 effect」,只断言「没报错」会漏掉静默失败:
// 模块源码漏声明 host 时,异常正好被插件自己的 try 吞掉,section 始终没进引擎。
func TestSubagentHelperPromptSection(t *testing.T) {
	app, _, _, _ := mountSubagentHelper(t, subagentConfig(), &fakeSubagent{})

	engine := kernaltest.Service[prompts.Prompts](t, app, "prompts")
	asm, err := engine.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatalf("组装提示失败: %v", err)
	}
	for _, s := range asm.Sections {
		if s.Title != "Subagent" {
			continue
		}
		if s.Order != 30 {
			t.Fatalf("section 顺序不对: %d", s.Order)
		}
		for _, want := range []string{"subagent", "explore"} {
			if !strings.Contains(s.Body, want) {
				t.Fatalf("section 正文缺少 %q: %s", want, s.Body)
			}
		}
		return
	}
	t.Fatalf("没有注册 Subagent section(说明注入静默失败),已有 section: %+v", asm.Sections)
}

func TestJSSubagentTool(t *testing.T) {
	fake := &fakeSubagent{}
	app, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)

	var mu sync.Mutex
	var progress []seamtools.Progress
	app.Root().On(seamtools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if p, ok := args[0].(seamtools.Progress); ok {
				mu.Lock()
				progress = append(progress, p)
				mu.Unlock()
			}
		}
		return nil, nil
	})

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub", Workspace: "ws"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	res, err := reg.Invoke(ctx, seamtools.CallInfo{
		ID: "call-sub", Name: "subagent", SessionID: sess.ID(), TurnID: "t1", StepID: "s1",
		Args: json.RawMessage(`{"description":"查 a","prompt":"找 a.go","context":"只看 a.go"}`),
	})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusOK {
		t.Fatalf("结果状态不对: %+v", res)
	}
	text := res.Content[0].Text
	for _, want := range []string{"[ok] explore · 2 步 / 1 次工具", "子会话 child-1", "结论"} {
		if !strings.Contains(text, want) {
			t.Fatalf("结果文本缺少 %q:\n%s", want, text)
		}
	}

	// 宿主请求:父坐标、深度、工作区、工具范围(含强制 deny subagent)。
	req := fake.req
	if req.ParentSessionID != sess.ID() || req.ParentTurnID != "t1" || req.ParentStepID != "s1" ||
		req.ParentToolCallID != "call-sub" || req.Agent != "explore" || req.Depth != 1 ||
		req.Workspace != "ws" || req.Timeout != 60*time.Second {
		t.Fatalf("宿主请求字段不对: %+v", req)
	}
	if len(req.Tools.Allow) != 1 || req.Tools.Allow[0] != "read_file" {
		t.Fatalf("工具范围不对: %+v", req.Tools)
	}
	denied := false
	for _, d := range req.Tools.Deny {
		if d == "subagent" {
			denied = true
		}
	}
	if !denied {
		t.Fatalf("嵌套 subagent 应默认 deny: %+v", req.Tools)
	}
	if !strings.Contains(req.Prompt, "找 a.go") || !strings.Contains(req.Prompt, "补充上下文") {
		t.Fatalf("prompt 没有合并 context: %q", req.Prompt)
	}

	// details:UI 抽屉依赖的字段齐全。
	var details struct {
		Subagent struct {
			ChildSessionID string                     `json:"childSessionId"`
			Agent          string                     `json:"agent"`
			Status         string                     `json:"status"`
			Steps          int                        `json:"steps"`
			ToolCalls      int                        `json:"toolCalls"`
			Transcript     []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatalf("details 不是 JSON: %v", err)
	}
	if details.Subagent.ChildSessionID != "child-1" || details.Subagent.Status != "ok" ||
		details.Subagent.Steps != 2 || details.Subagent.ToolCalls != 1 ||
		len(details.Subagent.Transcript) != 3 {
		t.Fatalf("details 内容不对: %+v", details.Subagent)
	}

	// 用量进父轮。
	if res.Usage == nil || res.Usage.InputTokens != 3 || res.Usage.OutputTokens != 2 {
		t.Fatalf("usage 没有透传: %+v", res.Usage)
	}

	// 运行期进度:running 快照带步数/工具数与回放。
	mu.Lock()
	defer mu.Unlock()
	if len(progress) == 0 {
		t.Fatal("没有运行期进度")
	}
	var last struct {
		Subagent struct {
			Status     string                     `json:"status"`
			Steps      int                        `json:"steps"`
			ToolCalls  int                        `json:"toolCalls"`
			Transcript []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(progress[len(progress)-1].Details, &last); err != nil {
		t.Fatal(err)
	}
	if last.Subagent.Status != "running" || last.Subagent.Steps != 2 || last.Subagent.ToolCalls != 1 {
		t.Fatalf("进度快照不对: %+v", last.Subagent)
	}
	sawTool := false
	for _, e := range last.Subagent.Transcript {
		if e.Kind == "tool" && e.Name == "read_file" && e.Status == "ok" {
			sawTool = true
		}
	}
	if !sawTool {
		t.Fatalf("进度回放缺少工具结果: %+v", last.Subagent.Transcript)
	}
}

// TestJSSubagentLiveWindowSlides 守住运行期窗口:早期大结果吃满预算后,
// 最新一步仍要在快照里(与旧 Go 实现同一语义)。
func TestJSSubagentLiveWindowSlides(t *testing.T) {
	big := strings.Repeat("甲", 46<<10)
	late := strings.Repeat("乙", 20<<10)
	fake := &fakeSubagent{hook: func(req subagent.Request) {
		emit := func(u subagent.Update) {
			if req.OnUpdate != nil {
				req.OnUpdate(u)
			}
		}
		emit(subagent.Update{Kind: "user", Text: "任务:审查 UI"})
		emit(subagent.Update{Kind: "step", Step: 1})
		for i := 0; i < 8; i++ {
			emit(subagent.Update{Kind: "tool", Name: "read_file", Args: `{"path":"big.go"}`, Status: "ok", Text: big})
		}
		emit(subagent.Update{Kind: "step", Step: 2})
		emit(subagent.Update{Kind: "tool", Name: "read_file", Args: `{"path":"late.go"}`, Status: "ok", Text: late})
		emit(subagent.Update{Kind: "step", Step: 3})
		emit(subagent.Update{Kind: "tool", Name: "todo_write", Args: `{"step":"review"}`, Status: "ok", Text: "完成"})
	}}
	app, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)

	var mu sync.Mutex
	var progress []seamtools.Progress
	app.Root().On(seamtools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if p, ok := args[0].(seamtools.Progress); ok {
				mu.Lock()
				progress = append(progress, p)
				mu.Unlock()
			}
		}
		return nil, nil
	})
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub"})
	kernaltest.NoErr(t, err)
	if _, err := reg.Invoke(session.WithSession(context.Background(), sess), seamtools.CallInfo{
		ID: "call-live", Name: "subagent", SessionID: sess.ID(), TurnID: "t1", StepID: "s1",
		Args: json.RawMessage(`{"description":"审查","prompt":"看 UI"}`),
	}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(progress) == 0 {
		t.Fatal("没有运行期进度")
	}
	var snap struct {
		Subagent struct {
			Steps      int                        `json:"steps"`
			Transcript []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(progress[len(progress)-1].Details, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Subagent.Steps != 3 {
		t.Fatalf("最后一条进度应带最新步数: %+v", snap.Subagent)
	}
	if len(snap.Subagent.Transcript) == 0 {
		t.Fatal("窗口为空")
	}
	first := snap.Subagent.Transcript[0]
	if first.Kind != "user" || first.Text != "任务:审查 UI" {
		t.Fatalf("任务说明应固定保留: %+v", first)
	}
	var sawLate, sawLast bool
	processChars := 0
	for _, e := range snap.Subagent.Transcript[1:] {
		processChars += utf8.RuneCountInString(e.Text) + utf8.RuneCountInString(e.Args)
		if e.Name == "read_file" && strings.Contains(e.Args, "late.go") {
			sawLate = true
		}
		if e.Name == "todo_write" {
			sawLast = true
		}
		if n := utf8.RuneCountInString(e.Text); n > (8<<10)+1 {
			t.Fatalf("单条正文未截断: %d", n)
		}
	}
	if !sawLate || !sawLast {
		t.Fatalf("最新记录被早期大结果挤出窗口: late=%v last=%v", sawLate, sawLast)
	}
	if processChars > 48<<10 {
		t.Fatalf("窗口超出字符预算: %d", processChars)
	}
}

func TestJSSubagentToolErrors(t *testing.T) {
	fake := &fakeSubagent{}
	_, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	invoke := func(args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			ID: "call-err", Name: "subagent", SessionID: sess.ID(), Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用失败: %v", err)
		}
		return res
	}

	// 未知档案由 handler 拒绝并明示可用清单(批1 去 enum,
	// executor 误填走别名映射,不再 schema 层硬拒)。
	res := invoke(`{"description":"x","prompt":"y","agent":"missing"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(res.Content[0].Text, "可用档案") {
		t.Fatalf("未知档案应被拒绝: %+v", res)
	}
	res = invoke(`{"description":"x","prompt":"   "}`)
	if res.Status != seamtools.StatusError || !strings.Contains(res.Content[0].Text, "prompt 不能为空") {
		t.Fatalf("空 prompt 应报错: %+v", res)
	}
	// 档案 allow 引用父不可见工具:宿主拒绝。
	cfg := subagentConfig()
	cfg["agents"].(map[string]any)["explore"].(map[string]any)["tools"] = map[string]any{"allow": []any{"nosuch"}}
	_, reg2, sessions2, _ := mountSubagentHelper(t, cfg, fake)
	sess2, err := sessions2.Open(context.Background(), "", session.Meta{Title: "sub2"})
	kernaltest.NoErr(t, err)
	res2, err := reg2.Invoke(session.WithSession(context.Background(), sess2), seamtools.CallInfo{
		ID: "call-err2", Name: "subagent", SessionID: sess2.ID(),
		Args: json.RawMessage(`{"description":"x","prompt":"y"}`),
	})
	kernaltest.NoErr(t, err)
	if res2.Status != seamtools.StatusError || !strings.Contains(res2.Content[0].Text, "不在父可见集合") {
		t.Fatalf("越界 allow 应报错: %+v", res2)
	}
}

// 派单带契约条目与预期产出:prompt 里明示,details 里留痕供汇报追溯。
func TestJSSubagentBriefAndExpectedOutput(t *testing.T) {
	fake := &fakeSubagent{}
	_, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub-brief", Workspace: "ws"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	res, err := reg.Invoke(ctx, seamtools.CallInfo{
		ID: "call-brief", Name: "subagent", SessionID: sess.ID(), TurnID: "t1", StepID: "s1",
		Args: json.RawMessage(`{"description":"查护栏","prompt":"查 token 校验","briefRefs":["a1","D1","bogus"],"expectedOutput":"结论+文件:行证据"}`),
	})
	if err != nil || res.Status != seamtools.StatusOK {
		t.Fatalf("调用失败: %v %+v", err, res)
	}
	for _, want := range []string{"【契约条目】", "A1、D1", "【预期产出】结论+文件:行证据"} {
		if !strings.Contains(fake.req.Prompt, want) {
			t.Fatalf("子任务 prompt 缺 %q: %q", want, fake.req.Prompt)
		}
	}
	if strings.Contains(fake.req.Prompt, "bogus") {
		t.Fatalf("非法 briefRefs 不应进 prompt: %q", fake.req.Prompt)
	}
	var details struct {
		Subagent struct {
			BriefRefs      []string `json:"briefRefs"`
			ExpectedOutput string   `json:"expectedOutput"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(res.Details, &details); err != nil {
		t.Fatal(err)
	}
	if len(details.Subagent.BriefRefs) != 2 || details.Subagent.ExpectedOutput != "结论+文件:行证据" {
		t.Fatalf("details 应留契约/预期产出: %+v", details.Subagent)
	}
}

// role 归一:大小写变体可用且 details 记归一值;非法 role 明示
// 报错不静默降级;分工模型未配置时结果明示降级。
func TestJSSubagentRoleNormalize(t *testing.T) {
	fake := &fakeSubagent{}
	_, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub-role"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	invoke := func(args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			ID: "call-role", Name: "subagent", SessionID: sess.ID(), Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用失败: %v", err)
		}
		return res
	}
	res := invoke(`{"description":"x","prompt":"y","role":" Planner "}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("role 大小写变体应归一可用: %+v", res)
	}
	if !strings.Contains(string(res.Details), `"role":"planner"`) {
		t.Fatalf("details 应记归一 role: %s", res.Details)
	}
	if !strings.Contains(res.Content[0].Text, "分工模型未配置") {
		t.Fatalf("分工未配置应明示降级: %q", res.Content[0].Text)
	}
	res = invoke(`{"description":"x","prompt":"y","role":"reviewer"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(res.Content[0].Text, "role 不合法") {
		t.Fatalf("非法 role 应明示报错: %+v", res)
	}
}

// 批3 异步派发:async=true 立即返回 running 句柄不阻塞父轮,
// 活跃注册表可查、排队 steer 先排入;后台完成经进度事件回送
// final details,注销注册表。
func TestJSSubagentAsyncDispatch(t *testing.T) {
	release := make(chan struct{})
	backend := &gatedAsyncBackend{release: release}
	app, reg, sessions, subs := mountSubagentHelperWith(t, subagentConfig(), backend)

	var mu sync.Mutex
	var progress []seamtools.Progress
	app.Root().On(seamtools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if p, ok := args[0].(seamtools.Progress); ok {
				mu.Lock()
				progress = append(progress, p)
				mu.Unlock()
			}
		}
		return nil, nil
	})

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub-async"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	start := time.Now()
	res, err := reg.Invoke(ctx, seamtools.CallInfo{
		ID: "call-async", Name: "subagent", SessionID: sess.ID(), TurnID: "t1",
		Args: json.RawMessage(`{"description":"查 a","prompt":"找 a.go","async":true}`),
	})
	if err != nil {
		t.Fatalf("异步调用失败: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("异步派发不应阻塞等待子代理完成")
	}
	if res.Status != seamtools.StatusOK || !strings.Contains(res.Content[0].Text, "不要等待") {
		t.Fatalf("异步应立即回 ok 句柄(details 标 running): %+v", res)
	}
	// 句柄以工具调用 id 为基底唯一化(调用 id 跨轮可重复,
	// 直接当句柄撞号丢登记):details.handle 带唯一后缀,
	// 宿主认它寻址,不认卡片 id。
	if !strings.Contains(string(res.Details), `"async":true`) ||
		!strings.Contains(string(res.Details), `"handle":"call-async#`) {
		t.Fatalf("details 应标 async+唯一 handle: %s", res.Details)
	}
	active := subs.Active(sess.ID())
	if len(active) != 1 || !active[0].Async || !strings.HasPrefix(active[0].HandleID, "call-async#") {
		t.Fatalf("活跃注册表不对: %+v", active)
	}
	handle := active[0].HandleID
	// 子会话未建(fake 后端不 BindChild):steer 排入不假送达。
	delivery, err := subs.Steer(handle, "", "补充一句")
	if err != nil || delivery != subagent.SteerQueued {
		t.Fatalf("排队 steer = %q %v", delivery, err)
	}

	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		var final *seamtools.Progress
		for i := range progress {
			if strings.Contains(string(progress[i].Details), `"final":true`) {
				final = &progress[i]
			}
		}
		mu.Unlock()
		if final != nil {
			if !strings.Contains(string(final.Details), `"status":"ok"`) ||
				!strings.Contains(string(final.Details), "异步结论") {
				t.Fatalf("final details 不对: %s", final.Details)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("异步完成未回送 final 进度")
		}
		time.Sleep(10 * time.Millisecond)
	}
	deadline = time.Now().Add(5 * time.Second)
	for len(subs.Active(sess.ID())) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("完成后应注销活跃注册表")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := subs.Steer(handle, "", "迟到"); err == nil {
		t.Fatal("完成后 steer 应明示失败")
	}
}

type gatedAsyncBackend struct {
	release chan struct{}
}

func (g *gatedAsyncBackend) Name() string { return "gated-async" }
func (g *gatedAsyncBackend) Run(ctx context.Context, req subagent.Request) (subagent.Result, error) {
	if req.OnUpdate != nil {
		req.OnUpdate(subagent.Update{Kind: "start", ChildSessionID: "child-async", Model: "fast"})
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return subagent.Result{ChildSessionID: "child-async", Status: "stopped"}, ctx.Err()
	}
	return subagent.Result{
		ChildSessionID: "child-async", Status: seamtools.StatusOK, Summary: "异步结论",
		Model: "fast", Steps: 1, Started: time.Now().UTC(), Ended: time.Now().UTC(),
	}, nil
}

// 派发修复批1:executor 误填 agent 映射 execute;写意图派只读
// 档案自动改派 execute;无 execute 时派发前拒绝;未知档案明示清单。
func TestJSSubagentExecuteProfile(t *testing.T) {
	cfg := subagentConfig()
	cfg["agents"].(map[string]any)["execute"] = map[string]any{
		"description": "可写执行", "prompt": "执行", "timeoutSeconds": 60,
		"tools": map[string]any{"allow": []any{"read_file"}},
	}
	fake := &fakeSubagent{}
	_, reg, sessions, _ := mountSubagentHelper(t, cfg, fake)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub-exec"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	invoke := func(args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			ID: "call-exec", Name: "subagent", SessionID: sess.ID(), Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用失败: %v", err)
		}
		return res
	}
	res := invoke(`{"description":"克隆 go_dao","prompt":"git clone 仓库并验证","agent":"executor","role":"executor"}`)
	if res.Status != seamtools.StatusOK || fake.req.Agent != "execute" {
		t.Fatalf("executor 应映射 execute: %+v req=%+v", res, fake.req)
	}
	res = invoke(`{"description":"克隆 go_dao","prompt":"克隆仓库到工作区"}`)
	if res.Status != seamtools.StatusOK || fake.req.Agent != "execute" ||
		!strings.Contains(res.Content[0].Text, "只读档案") {
		t.Fatalf("写意图派默认只读应改派 execute 并明示: %+v req=%+v", res, fake.req)
	}
	res = invoke(`{"description":"x","prompt":"y","agent":"nosuch"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(res.Content[0].Text, "可用档案") {
		t.Fatalf("未知档案应明示清单: %+v", res)
	}

	// 无 execute 档案:写任务派只读派发前拒绝,不后台空跑。
	fake2 := &fakeSubagent{}
	_, reg2, sessions2, _ := mountSubagentHelper(t, subagentConfig(), fake2)
	sess2, err := sessions2.Open(context.Background(), "", session.Meta{Title: "sub-exec2"})
	kernaltest.NoErr(t, err)
	res, err = reg2.Invoke(session.WithSession(context.Background(), sess2), seamtools.CallInfo{
		ID: "call-exec2", Name: "subagent", SessionID: sess2.ID(),
		Args: json.RawMessage(`{"description":"克隆","prompt":"克隆仓库"}`),
	})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusError || !strings.Contains(res.Content[0].Text, "只读档案") {
		t.Fatalf("无 execute 时写任务应拒绝: %+v", res)
	}
}

// 真机 bug 回归:同一工具调用 id 两次异步派发(模型 id 跨轮
// 重复)必须登记两条活跃运行、句柄互不相同,先结束不注销
// 后者——旧口径句柄=调用 id 时后者 Track 撞号被丢,steer
// 报 EINVAL「该子代理不在运行中」而卡片仍显示运行中。
func TestJSSubagentAsyncSameCallIDTwice(t *testing.T) {
	release := make(chan struct{})
	backend := &gatedAsyncBackend{release: release}
	_, reg, sessions, subs := mountSubagentHelperWith(t, subagentConfig(), backend)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "sub-async-dup"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)
	for i := 0; i < 2; i++ {
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			ID: "call_synth_1", Name: "subagent", SessionID: sess.ID(), TurnID: "t1",
			Args: json.RawMessage(`{"description":"查 a","prompt":"找 a.go","async":true}`),
		})
		if err != nil || res.Status != seamtools.StatusOK {
			t.Fatalf("第 %d 次异步派发失败: %v %+v", i+1, err, res)
		}
	}
	active := subs.Active(sess.ID())
	if len(active) != 2 || active[0].HandleID == active[1].HandleID {
		t.Fatalf("同调用 id 应登记两条且句柄不同: %+v", active)
	}
	for _, run := range active {
		if d, err := subs.Steer(run.HandleID, "", "当前完成情况"); err != nil || d != subagent.SteerQueued {
			t.Fatalf("steer %s 应排入: %q %v", run.HandleID, d, err)
		}
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for len(subs.Active(sess.ID())) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("完成后应注销两条活跃注册表")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
