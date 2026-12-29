package controlgo_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	controlgo "github.com/issueye/ada_go_v2/plugins/core/agent-control"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	workspacelocal "github.com/issueye/ada_go_v2/plugins/provider/workspace-local"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/approval"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

type fakeRunner struct {
	reg *session.Registry
}

func (f fakeRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return f.reg.Open(ctx, "", meta)
}

func (f fakeRunner) Run(_ context.Context, sess session.Session, text string) (seamagent.Result, error) {
	_, _ = sess.Append(session.Event{Type: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"echo:` + text + `"}`)})
	return seamagent.Result{
		TurnID: "t1", Text: "echo:" + text,
		Usage: llm.Usage{InputTokens: 12, OutputTokens: 3, CacheRead: 6},
		Model: "fake", ContextWindow: 1000, ContextUsed: 15,
	}, nil
}

// blockingRunner 在 Append 之后等待测试放行。
//
// 如果控制层把事件攒到 Run 返回后才转发,这里会一直等不到 update,
// 测试即超时失败——它验证的是「运行中转发」,不是「结束后补发」。
type blockingRunner struct {
	reg     *session.Registry
	release chan struct{}
}

func (f blockingRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return f.reg.Open(ctx, "", meta)
}

func (f blockingRunner) Run(_ context.Context, sess session.Session, text string) (seamagent.Result, error) {
	if _, err := sess.Append(session.Event{
		Type: session.TypeAssistantMessage,
		Data: json.RawMessage(`{"text":"stream:` + text + `"}`),
	}); err != nil {
		return seamagent.Result{}, err
	}
	<-f.release
	return seamagent.Result{TurnID: "t1", Text: "stream:" + text}, nil
}

// ctlClient 是测试本地的 typed 辅助:生产已删 control.Client 门面(零生产
// 调用),测试仍需要按类型调 Invoker,就在这里收一份,不回生产代码。
type ctlClient struct{ inv control.Invoker }

func (c *ctlClient) invoke(ctx context.Context, method string, params, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	raw, err := c.inv.Invoke(ctx, method, b)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *ctlClient) Hello(ctx context.Context, req control.HelloRequest) (control.HelloReply, error) {
	var rep control.HelloReply
	err := c.invoke(ctx, control.MethodHello, req, &rep)
	return rep, err
}

func (c *ctlClient) Create(ctx context.Context, req control.CreateRequest) (control.SessionInfo, error) {
	var info control.SessionInfo
	err := c.invoke(ctx, control.MethodSessionCreate, req, &info)
	return info, err
}

func (c *ctlClient) Load(ctx context.Context, id string, cwd ...string) (control.SessionInfo, error) {
	req := control.LoadRequest{SessionID: id}
	if len(cwd) > 0 {
		req.Cwd = cwd[0]
	}
	var info control.SessionInfo
	err := c.invoke(ctx, control.MethodSessionLoad, req, &info)
	return info, err
}

func (c *ctlClient) LoadWithHistory(ctx context.Context, req control.LoadRequest) (control.LoadReply, error) {
	req.History = true
	var rep control.LoadReply
	err := c.invoke(ctx, control.MethodSessionLoad, req, &rep)
	return rep, err
}

func (c *ctlClient) List(ctx context.Context) ([]control.SessionInfo, error) {
	var list []control.SessionInfo
	err := c.invoke(ctx, control.MethodSessionList, map[string]any{}, &list)
	return list, err
}

func (c *ctlClient) Prompt(ctx context.Context, req control.PromptRequest) (control.TurnResult, error) {
	var res control.TurnResult
	err := c.invoke(ctx, control.MethodSessionPrompt, req, &res)
	return res, err
}

func (c *ctlClient) Inject(ctx context.Context, req control.InjectRequest) error {
	return c.invoke(ctx, control.MethodSessionInject, req, nil)
}

func (c *ctlClient) History(ctx context.Context, sessionID string) ([]control.Update, error) {
	var list []control.Update
	err := c.invoke(ctx, control.MethodSessionHistory, map[string]string{"sessionId": sessionID}, &list)
	return list, err
}

func (c *ctlClient) Cancel(ctx context.Context, sessionID string) (bool, error) {
	var rep control.CancelReply
	err := c.invoke(ctx, control.MethodSessionCancel, map[string]string{"sessionId": sessionID}, &rep)
	return rep.Cancelled, err
}

func (c *ctlClient) RequestPermission(ctx context.Context, req control.PermissionRequest) (control.PermissionDecision, error) {
	var dec control.PermissionDecision
	err := c.invoke(ctx, control.MethodSessionPermission, req, &dec)
	return dec, err
}

// mount 装配 session + 内存 provider + 假 runner + agent-control,返回测试客户端。
func mount(t *testing.T, mk func(*session.Registry) seamagent.Runner) (*kernaltest.App, *ctlClient) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, p := range []contract.Plugin{
		session.Plugin(),
		memory.Plugin(),
		approval.Plugin(),
	} {
		kernaltest.Mount(t, app, p, nil)
	}
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	runner := mk(reg)
	if _, err := app.Plugin(contract.Func("fake-agent", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("agent.runner", runner, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("agent.runner"), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 fake agent 失败: %v", err)
	}
	kernaltest.Mount(t, app, controlgo.Plugin(), nil)
	raw, err := app.Root().Service(control.ServiceName)
	if err != nil {
		t.Fatalf("control 服务未注册: %v", err)
	}
	inv, ok := raw.(control.Invoker)
	if !ok {
		t.Fatalf("control 服务类型不对: %T", raw)
	}
	return app, &ctlClient{inv: inv}
}

// leadingRunner 复刻 agent-loop 的最小时序:Run 一开始就把用户问题写成 user 事件。
// 开场上下文必须排在它之前,才符合 [历史][user(上下文)][user(问题)] 的形态。
type leadingRunner struct {
	reg *session.Registry
}

func (f leadingRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return f.reg.Open(ctx, "", meta)
}

func (f leadingRunner) Run(_ context.Context, sess session.Session, text string) (seamagent.Result, error) {
	msg := llm.Message{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
	data, err := json.Marshal(msg)
	if err != nil {
		return seamagent.Result{}, err
	}
	if _, err := sess.Append(session.Event{
		Type: session.TypeUserMessage, TurnID: "t1", Data: data, Source: "core/agent-loop",
	}); err != nil {
		return seamagent.Result{}, err
	}
	return seamagent.Result{TurnID: "t1", Text: "echo:" + text}, nil
}

func TestPromptLeadingPrecedesQuestion(t *testing.T) {
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner { return leadingRunner{reg: reg} })
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "leading"})
	kernaltest.NoErr(t, err)
	_, err = c.Prompt(context.Background(), control.PromptRequest{
		SessionID: info.ID, Text: "问题",
		Leading: []control.PromptLeading{
			{Text: "## 工作区上下文\n- 代码注释用中文", Source: "工作区上下文"},
			{Text: "   "}, // 空白项跳过:不能往会话里写空 user 事件
		},
	})
	if err != nil {
		t.Fatalf("带开场上下文的 prompt 失败: %v", err)
	}

	history, err := c.History(context.Background(), info.ID)
	kernaltest.NoErr(t, err)
	users := make([]llm.Message, 0, 2)
	for _, u := range history {
		if u.Kind != session.TypeUserMessage {
			continue
		}
		var m llm.Message
		if err := json.Unmarshal(u.Data, &m); err != nil {
			t.Fatalf("user 事件不是 llm.Message: %v", err)
		}
		users = append(users, m)
	}
	if len(users) != 2 {
		t.Fatalf("应只有两条 user 消息(上下文 + 问题),实际 %d: %+v", len(users), users)
	}
	if users[0].Role != llm.RoleUser || !strings.Contains(users[0].Text(), "## 工作区上下文") {
		t.Fatalf("第一条 user 应是开场上下文: %+v", users[0])
	}
	if users[1].Text() != "问题" {
		t.Fatalf("第二条 user 应是问题本身: %+v", users[1])
	}
}

func TestInjectWhilePromptRunning(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return blockingRunner{reg: reg, release: release}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "inject"})
	kernaltest.NoErr(t, err)
	done := make(chan error, 1)
	go func() {
		_, perr := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
		done <- perr
	}()
	// 等控制层进入 running；inject 只允许在 prompt 进行中。
	time.Sleep(20 * time.Millisecond)
	if err := c.Inject(context.Background(), control.InjectRequest{
		SessionID: info.ID, Text: "补充上下文",
	}); err != nil {
		t.Fatalf("inject 失败: %v", err)
	}
	history, err := c.History(context.Background(), info.ID)
	kernaltest.NoErr(t, err)
	found := false
	for _, u := range history {
		if strings.Contains(string(u.Data), "补充上下文") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("注入事件没进会话历史: %+v", history)
	}
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("prompt 失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 没有结束")
	}
}

func TestGoControlPlugin(t *testing.T) {
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "demo"})
	if err != nil || info.ID == "" || info.Title != "demo" {
		t.Fatalf("Go control create 不符: %+v err=%v", info, err)
	}
	updates := make(chan control.Update, 1)
	dispose := app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				select {
				case updates <- u:
				default:
				}
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()
	turn, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
	if err != nil || turn.ID != "t1" || turn.Text != "echo:hi" {
		t.Fatalf("Go control prompt 不符: %+v err=%v", turn, err)
	}
	if turn.Usage == nil || turn.Usage.InputTokens != 12 || turn.Usage.CacheRead != 6 ||
		turn.Usage.ContextWindow != 1000 || turn.Usage.Model != "fake" {
		t.Fatalf("prompt 应带用量: %+v", turn.Usage)
	}
	select {
	case u := <-updates:
		if u.SessionID != info.ID || u.Kind != session.TypeAssistantMessage {
			t.Fatalf("control/update 不符: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 control/update")
	}
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != info.ID {
		t.Fatalf("Go control list 不符: %+v err=%v", list, err)
	}
}

func TestGoControlStreamsWhileRunning(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	app, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return blockingRunner{reg: reg, release: release}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "demo"})
	if err != nil || info.ID == "" {
		t.Fatalf("create 失败: %+v err=%v", info, err)
	}
	updates := make(chan control.Update, 4)
	dispose := app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				select {
				case updates <- u:
				default:
				}
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()

	done := make(chan error, 1)
	go func() {
		_, perr := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
		done <- perr
	}()

	select {
	case u := <-updates:
		if u.SessionID != info.ID || u.Kind != session.TypeAssistantMessage {
			t.Fatalf("control/update 不符: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 未结束时没有收到 control/update(事件被攒到 Run 之后才发)")
	}

	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("prompt 失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 未结束")
	}
}

func TestGoControlForwardsToolProgress(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	app, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return blockingRunner{reg: reg, release: release}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "demo"})
	if err != nil || info.ID == "" {
		t.Fatalf("create 失败: %+v err=%v", info, err)
	}
	updates := make(chan control.Update, 8)
	dispose := app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				updates <- u
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()

	done := make(chan error, 1)
	go func() {
		_, perr := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
		done <- perr
	}()
	// 先等这一轮的 assistant 更新,确认控制层已进入 running(m.cancel 已设置)。
	select {
	case u := <-updates:
		if u.Kind != session.TypeAssistantMessage {
			t.Fatalf("首条更新应为 assistant/message: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 未开始")
	}

	app.Root().EmitContext(context.Background(), tools.EventProgress, tools.Progress{
		Call: tools.CallInfo{
			ID: "call-1", Name: "subagent", SessionID: info.ID, TurnID: "t1",
		},
		Text:    "子代理运行中 · 1 步",
		Details: json.RawMessage(`{"subagent":{"status":"running"}}`),
	})
	select {
	case u := <-updates:
		if u.SessionID != info.ID || u.Kind != control.UpdateToolProgress {
			t.Fatalf("工具进度未映射成 control/update: %+v", u)
		}
		if !strings.Contains(string(u.Data), `"subagent"`) {
			t.Fatalf("进度 details 丢失: %s", u.Data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到工具进度控制更新")
	}

	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("prompt 失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 未结束")
	}
}

// allowAll 是一个总是放行的审批人,用来验证选项选择逻辑。
type allowAll struct{}

func (allowAll) Name() string { return "test-allow" }

func (allowAll) Approve(context.Context, approval.Request) (approval.Decision, error) {
	return approval.Decision{Allow: true, Reason: "test"}, nil
}

func TestGoControlPermissionPicksAllowOption(t *testing.T) {
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	reg := kernaltest.Service[*approval.Registry](t, app, "approval")
	if _, err := reg.Register(allowAll{}); err != nil {
		t.Fatalf("注册审批人失败: %v", err)
	}
	dec, err := c.RequestPermission(context.Background(), control.PermissionRequest{
		SessionID: "s1", Tool: "fs.write", Title: "写文件",
		Options: []control.PermissionOption{
			{ID: "reject_once", Label: "拒绝", Kind: control.OptionRejectOnce},
			{ID: "allow_once", Label: "允许", Kind: control.OptionAllowOnce},
		},
	})
	if err != nil {
		t.Fatalf("permission 失败: %v", err)
	}
	if dec.Cancelled || dec.OptionID != control.OptionAllowOnce {
		t.Fatalf("应选中放行选项: %+v", dec)
	}
}

// streamingRunner 在 Run 里先发两段 agent/delta,再落一条 assistant/message;
// 控制层应当只发增量、跳过整条消息。
type streamingRunner struct {
	reg *session.Registry
	bus contract.Context
}

func (r *streamingRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return r.reg.Open(ctx, "", meta)
}

func (r *streamingRunner) Run(ctx context.Context, sess session.Session, _ string) (seamagent.Result, error) {
	emit := func(kind, text string) {
		r.bus.EmitContext(ctx, seamagent.EventDelta, seamagent.DeltaEvent{
			SessionID: sess.ID(), TurnID: "t1", StepID: "s1", Kind: kind, Text: text,
		})
	}
	emit("reasoning", "想")
	emit("text", "你")
	emit("text", "好")
	r.bus.EmitContext(ctx, seamagent.EventUsage, seamagent.UsageEvent{
		SessionID: sess.ID(), TurnID: "t1", Step: 1,
		Usage:       llm.Usage{InputTokens: 100, OutputTokens: 20, CacheRead: 60},
		ContextUsed: 120, ContextWindow: 8192, Model: "m1",
	})
	if _, err := sess.Append(session.Event{
		Type: session.TypeAssistantMessage, TurnID: "t1", StepID: "s1",
		Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"你好"}]}}`),
	}); err != nil {
		return seamagent.Result{}, err
	}
	return seamagent.Result{TurnID: "t1", Text: "你好"}, nil
}

func TestGoControlStreamsDeltas(t *testing.T) {
	sr := &streamingRunner{}
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		sr.reg = reg
		return sr
	})
	sr.bus = app.Root()
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "stream"})
	kernaltest.NoErr(t, err)
	updates := make(chan control.Update, 16)
	dispose := app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				updates <- u
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()

	turn, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
	if err != nil || turn.Text != "你好" {
		t.Fatalf("prompt 结果不符: %+v err=%v", turn, err)
	}
	var texts, kinds []string
	var usage *control.TurnUsage
	for {
		select {
		case u := <-updates:
			if u.Kind == session.TypeAssistantMessage {
				t.Fatalf("已有增量时不应再发整条 assistant 消息: %+v", u)
			}
			if u.Kind == control.UpdateUsage {
				var got control.TurnUsage
				if err := json.Unmarshal(u.Data, &got); err != nil {
					t.Fatalf("用量更新不是合法 JSON: %v", err)
				}
				usage = &got
				continue
			}
			if u.Kind == control.UpdateAssistantDelta || u.Kind == control.UpdateAssistantReasoning {
				var d struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal(u.Data, &d)
				texts = append(texts, d.Text)
				kinds = append(kinds, u.Kind)
			}
		default:
			goto drained
		}
	}
drained:
	wantKinds := []string{
		control.UpdateAssistantReasoning, control.UpdateAssistantDelta, control.UpdateAssistantDelta,
	}
	if len(kinds) != len(wantKinds) || strings.Join(kinds, ",") != strings.Join(wantKinds, ",") {
		t.Fatalf("增量类型不符: %+v", kinds)
	}
	if len(texts) != 3 || texts[0] != "想" || texts[1] != "你" || texts[2] != "好" {
		t.Fatalf("增量顺序不符: %+v", texts)
	}
	if usage == nil {
		t.Fatal("应转发一次用量快照")
	}
	if usage.InputTokens != 100 || usage.OutputTokens != 20 || usage.CacheRead != 60 ||
		usage.ContextUsed != 120 || usage.ContextWindow != 8192 || usage.Model != "m1" {
		t.Fatalf("用量快照字段不符: %+v", usage)
	}
}

// cancelRunner 一直阻塞到 ctx 取消,用于验证取消映射成 cancelled。
type cancelRunner struct {
	reg     *session.Registry
	started chan struct{}
}

func (r cancelRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return r.reg.Open(ctx, "", meta)
}

func (r cancelRunner) Run(ctx context.Context, _ session.Session, _ string) (seamagent.Result, error) {
	close(r.started)
	<-ctx.Done()
	return seamagent.Result{TurnID: "t1"}, ctx.Err()
}

func TestGoControlCancelReturnsCancelled(t *testing.T) {
	started := make(chan struct{})
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return cancelRunner{reg: reg, started: started}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "cancel"})
	kernaltest.NoErr(t, err)
	type result struct {
		turn control.TurnResult
		err  error
	}
	done := make(chan result, 1)
	go func() {
		turn, perr := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"})
		done <- result{turn, perr}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 没有启动")
	}
	cancelled, err := c.Cancel(context.Background(), info.ID)
	if err != nil {
		t.Fatalf("cancel 失败: %v", err)
	}
	if !cancelled {
		t.Fatal("prompt 正在跑时 cancel 应返回 cancelled=true")
	}
	select {
	case res := <-done:
		if res.err != nil || res.turn.StopReason != "cancelled" {
			t.Fatalf("取消应返回 cancelled: %+v err=%v", res.turn, res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后 prompt 没有返回")
	}
}

// resumableRunner 模拟支持 session.Resumer 的 agent:按 id 从 registry 恢复会话。
type resumableRunner struct{ reg *session.Registry }

func (r resumableRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return r.reg.Open(ctx, "", meta)
}

func (r resumableRunner) Run(_ context.Context, sess session.Session, text string) (seamagent.Result, error) {
	_, _ = sess.Append(session.Event{Type: session.TypeAssistantMessage, Data: json.RawMessage(`{"text":"resumed:"` + text + `"}`)})
	return seamagent.Result{TurnID: "t1", Text: "resumed:" + text}, nil
}

func (r resumableRunner) Resume(ctx context.Context, id string) (session.Session, error) {
	p, err := r.reg.Provider("")
	if err != nil {
		return nil, err
	}
	res, ok := p.(session.Resumer)
	if !ok {
		return nil, errors.New("provider 不支持 Resumer")
	}
	return res.OpenID(ctx, id, session.Meta{})
}

func TestGoControlLoadResumes(t *testing.T) {
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner { return resumableRunner{reg: reg} })
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	// 会话由 provider 直接创建,控制层内存表里没有它。
	sess, err := reg.Open(context.Background(), "", session.Meta{Title: "persisted"})
	kernaltest.NoErr(t, err)
	info, err := c.Load(context.Background(), sess.ID())
	if err != nil || info.ID != sess.ID() || info.Title != "persisted" {
		t.Fatalf("load 应恢复既有会话: %+v err=%v", info, err)
	}
	turn, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: sess.ID(), Text: "hi"})
	if err != nil || turn.Text != "resumed:hi" {
		t.Fatalf("恢复后 prompt 不符: %+v err=%v", turn, err)
	}
	if _, err := c.Load(context.Background(), "missing"); err == nil {
		t.Fatal("未知 id 应失败")
	}
}

// TestGoControlPromptResumesWithoutLoad 复现双端中继场景:桌面进程创建并
// 落盘的会话,聚合网关的另一个子进程从没 load 过它,移动端直接 prompt
// 不能报「会话不存在」——prompt/history 与 load 一样先按 id 恢复。
func TestGoControlPromptResumesWithoutLoad(t *testing.T) {
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner { return resumableRunner{reg: reg} })
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	sess, err := reg.Open(context.Background(), "", session.Meta{Title: "desktop"})
	kernaltest.NoErr(t, err)
	turn, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: sess.ID(), Text: "手机续聊"})
	if err != nil || turn.Text != "resumed:手机续聊" {
		t.Fatalf("未 load 直接 prompt 应恢复会话: %+v err=%v", turn, err)
	}
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: "missing", Text: "hi"}); err == nil {
		t.Fatal("未知 id 的 prompt 应失败")
	}
}

func TestGoControlHistory(t *testing.T) {
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "history"})
	kernaltest.NoErr(t, err)
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	history, err := c.History(context.Background(), info.ID)
	if err != nil || len(history) == 0 {
		t.Fatalf("history 结果不符: %d err=%v", len(history), err)
	}
	if history[len(history)-1].Kind != session.TypeAssistantMessage {
		t.Fatalf("最后一条应是 assistant/message: %+v", history[len(history)-1])
	}
	for _, u := range history {
		if u.SessionID != info.ID {
			t.Fatalf("history 混入其它会话: %+v", u)
		}
	}
	if _, err := c.History(context.Background(), "missing"); err == nil {
		t.Fatal("未知会话的 history 应失败")
	}
}

// hello 是 S1 新增的握手契约:不建立会话,返回 agent 侧识别信息。
func TestGoControlHello(t *testing.T) {
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	rep, err := c.Hello(context.Background(), control.HelloRequest{ClientName: "ada_chat"})
	if err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	if rep.Server != "ada" {
		t.Fatalf("hello 应报告 server=ada,实际 %+v", rep)
	}
}

// session.load(history=true) 一次带回会话与历史,且与 session.history 完全一致。
func TestGoControlLoadWithHistory(t *testing.T) {
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "load-history"})
	kernaltest.NoErr(t, err)
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	load, err := c.LoadWithHistory(context.Background(), control.LoadRequest{SessionID: info.ID})
	if err != nil || load.Session.ID != info.ID || len(load.Updates) == 0 {
		t.Fatalf("loadWithHistory 结果不符: %+v err=%v", load, err)
	}
	history, err := c.History(context.Background(), info.ID)
	if err != nil || len(history) != len(load.Updates) {
		t.Fatalf("load 带的历史应与 history 一致: load=%d history=%d err=%v", len(load.Updates), len(history), err)
	}
	if _, err := c.LoadWithHistory(context.Background(), control.LoadRequest{SessionID: "missing"}); err == nil {
		t.Fatal("未知会话的 loadWithHistory 应失败")
	}
}

// reasoningOnlyRunner 只发推理增量、不流正文;整段 assistant 消息不能被抑制。
type reasoningOnlyRunner struct {
	reg *session.Registry
	bus contract.Context
}

func (r *reasoningOnlyRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return r.reg.Open(ctx, "", meta)
}

func (r *reasoningOnlyRunner) Run(ctx context.Context, sess session.Session, _ string) (seamagent.Result, error) {
	r.bus.EmitContext(ctx, seamagent.EventDelta, seamagent.DeltaEvent{
		SessionID: sess.ID(), TurnID: "t1", StepID: "s1", Kind: "reasoning", Text: "想",
	})
	if _, err := sess.Append(session.Event{
		Type: session.TypeAssistantMessage, TurnID: "t1", StepID: "s1",
		Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"答案"}]}}`),
	}); err != nil {
		return seamagent.Result{}, err
	}
	return seamagent.Result{TurnID: "t1", Text: "答案"}, nil
}

func TestGoControlReasoningDoesNotSuppressMessage(t *testing.T) {
	rr := &reasoningOnlyRunner{}
	app, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		rr.reg = reg
		return rr
	})
	rr.bus = app.Root()
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "reasoning"})
	kernaltest.NoErr(t, err)
	updates := make(chan control.Update, 16)
	dispose := app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				updates <- u
			}
		}
		return nil, nil
	})
	defer func() { _ = dispose(context.Background()) }()

	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	var reasoning, message int
	for {
		select {
		case u := <-updates:
			switch u.Kind {
			case control.UpdateAssistantReasoning:
				reasoning++
			case session.TypeAssistantMessage:
				message++
			case control.UpdateAssistantDelta:
				t.Fatalf("没有正文增量时不应发 assistant/delta: %+v", u)
			}
		default:
			goto drained
		}
	}
drained:
	if reasoning != 1 || message != 1 {
		t.Fatalf("推理=1 且整段消息=1,实际 reasoning=%d message=%d", reasoning, message)
	}
}

func TestGoControlRejectsConcurrentPrompt(t *testing.T) {
	started := make(chan struct{})
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return cancelRunner{reg: reg, started: started}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "one"})
	kernaltest.NoErr(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "first"})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("第一个 prompt 没有启动")
	}
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "second"}); err == nil {
		t.Fatal("并发 prompt 应被拒绝")
	}
	cancelled, err := c.Cancel(context.Background(), info.ID)
	if err != nil {
		t.Fatalf("cancel 失败: %v", err)
	}
	if !cancelled {
		t.Fatal("prompt 正在跑时 cancel 应返回 cancelled=true")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后第一个 prompt 没有返回")
	}
}

// metaRunner 记录 Open 收到的 meta 与 Run 时的会话工作区绑定。
type metaRunner struct {
	reg          *session.Registry
	meta         session.Meta
	ranWorkspace string
}

func (r *metaRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	r.meta = meta
	return r.reg.Open(ctx, "", meta)
}

func (r *metaRunner) Resume(ctx context.Context, id string) (session.Session, error) {
	p, err := r.reg.Provider("")
	if err != nil {
		return nil, err
	}
	res, ok := p.(session.Resumer)
	if !ok {
		return nil, errors.New("provider 不支持 Resumer")
	}
	return res.OpenID(ctx, id, session.Meta{})
}

func (r *metaRunner) Run(_ context.Context, sess session.Session, _ string) (seamagent.Result, error) {
	r.ranWorkspace = sess.Meta().Workspace
	return seamagent.Result{TurnID: "t1"}, nil
}

func TestGoControlCreateBindsWorkspaceByCwd(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountConfig(t, app, session.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, memory.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, approval.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, workspace.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, workspacelocal.Plugin(), contract.NewConfig(map[string]any{
		"active": "repo",
		"workspaces": []any{
			map[string]any{"id": "repo", "root": root},
		},
	}))
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	runner := &metaRunner{reg: reg}
	kernaltest.MountConfig(t, app, contract.Func("fake-agent", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("agent.runner", runner, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("agent.runner"), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, controlgo.Plugin(), contract.NewConfig(nil))

	raw, err := app.Root().Service(control.ServiceName)
	kernaltest.NoErr(t, err)
	c := &ctlClient{inv: raw.(control.Invoker)}
	if _, err := c.Create(context.Background(), control.CreateRequest{Cwd: root}); err != nil {
		t.Fatalf("cwd 应绑定到工作区: %v", err)
	}
	if runner.meta.Workspace != "repo" {
		t.Fatalf("会话 meta.Workspace 应为 repo,实际 %+v", runner.meta)
	}
	if _, err := c.Create(context.Background(), control.CreateRequest{Cwd: filepath.Join(root, "other")}); err == nil {
		t.Fatal("cwd 不属于任何工作区时应拒绝")
	}
}

func TestGoControlLoadRebindsWorkspace(t *testing.T) {
	root1, root2 := t.TempDir(), t.TempDir()
	for _, root := range []*string{&root1, &root2} {
		if resolved, err := filepath.EvalSymlinks(*root); err == nil {
			*root = resolved
		}
	}
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountConfig(t, app, session.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, memory.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, approval.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, workspace.Plugin(), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, workspacelocal.Plugin(), contract.NewConfig(map[string]any{
		"active": "one",
		"workspaces": []any{
			map[string]any{"id": "one", "root": root1},
			map[string]any{"id": "two", "root": root2},
		},
	}))
	reg := kernaltest.Service[*session.Registry](t, app, "session")
	runner := &metaRunner{reg: reg}
	kernaltest.MountConfig(t, app, contract.Func("fake-agent", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("agent.runner", runner, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("agent.runner"), contract.NewConfig(nil))
	kernaltest.MountConfig(t, app, controlgo.Plugin(), contract.NewConfig(nil))
	raw, err := app.Root().Service(control.ServiceName)
	kernaltest.NoErr(t, err)
	c := &ctlClient{inv: raw.(control.Invoker)}

	info, err := c.Create(context.Background(), control.CreateRequest{Cwd: root1})
	if err != nil {
		t.Fatalf("create 失败: %v", err)
	}
	if _, err := c.Load(context.Background(), info.ID, root2); err != nil {
		t.Fatalf("load 切换 cwd 失败: %v", err)
	}
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if runner.ranWorkspace != "two" {
		t.Fatalf("load 后应绑定工作区 two,实际 %q", runner.ranWorkspace)
	}

	// 内存表里没有的会话走 Resume 路径,同样应按 load cwd 重新绑定。
	persisted, err := reg.Open(context.Background(), "", session.Meta{Title: "persisted", Workspace: "two"})
	kernaltest.NoErr(t, err)
	if _, err := c.Load(context.Background(), persisted.ID(), root1); err != nil {
		t.Fatalf("恢复并切换 cwd 失败: %v", err)
	}
	if _, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: persisted.ID(), Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if runner.ranWorkspace != "one" {
		t.Fatalf("恢复后应绑定工作区 one,实际 %q", runner.ranWorkspace)
	}
}

// imageRunner 是实现了可选 ImageRunner 的假执行器:记录图片是否真的传到了执行层。
type imageRunner struct {
	fakeRunner
	text   string
	images []seamagent.Image
}

func (r *imageRunner) RunImages(_ context.Context, _ session.Session, text string, images []seamagent.Image) (seamagent.Result, error) {
	r.text, r.images = text, images
	return seamagent.Result{TurnID: "t1", Text: "img:" + text}, nil
}

// TestPromptImagesToRunner 守住图片透传:控制层把 images 交给 ImageRunner,
// 不支持的执行器则明确报错,而不是把图片静默丢掉。
func TestPromptImagesToRunner(t *testing.T) {
	var runner *imageRunner
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		runner = &imageRunner{fakeRunner: fakeRunner{reg: reg}}
		return runner
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "img"})
	kernaltest.NoErr(t, err)
	img := control.PromptImage{MimeType: "image/png", Data: "aGVsbG8="}
	turn, err := c.Prompt(context.Background(), control.PromptRequest{SessionID: info.ID, Text: "看图", Images: []control.PromptImage{img}})
	if err != nil {
		t.Fatalf("带图 prompt 失败: %v", err)
	}
	if turn.Text != "img:看图" || runner.text != "看图" || len(runner.images) != 1 ||
		runner.images[0].MimeType != img.MimeType || runner.images[0].Data != img.Data {
		t.Fatalf("图片没有透传到执行层: turn=%+v text=%q images=%+v", turn, runner.text, runner.images)
	}

	// 只有文字的执行器收到图片时必须报错。
	_, plain := mount(t, func(reg *session.Registry) seamagent.Runner { return fakeRunner{reg: reg} })
	plainInfo, err := plain.Create(context.Background(), control.CreateRequest{Title: "plain"})
	kernaltest.NoErr(t, err)
	if _, err := plain.Prompt(context.Background(), control.PromptRequest{
		SessionID: plainInfo.ID, Text: "看图", Images: []control.PromptImage{img},
	}); err == nil {
		t.Fatal("不支持图片的执行器应报错")
	}
}

// recordProvider 记录最后一次 llm 请求,用来断言请求里 user(上下文) 排在 user(问题) 之前。
type recordProvider struct {
	mu   sync.Mutex
	last llm.Request
}

func (p *recordProvider) Name() string { return "record" }
func (p *recordProvider) Version() int { return 1 }
func (p *recordProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "record", ContextWindow: 8192}}, nil
}

func (p *recordProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	p.last = req
	p.mu.Unlock()
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
		Finish:  llm.FinishStop,
	}, nil
}

func (p *recordProvider) Stream(ctx context.Context, req llm.Request, onDelta func(llm.Delta) error) (llm.Response, error) {
	p.mu.Lock()
	p.last = req
	p.mu.Unlock()
	if onDelta != nil {
		_ = onDelta(llm.Delta{Kind: llm.DeltaText, Text: "ok"})
	}
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
		Finish:  llm.FinishStop,
	}, nil
}

func (p *recordProvider) messages() []llm.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.Message(nil), p.last.Messages...)
}

// TestPromptLeadingRendersBeforeQuestion 用真实 agent-loop 验证请求形态:
//
//	[system][user(上下文)][user(问题)]
//
// 控制层在 Run 之前写开场上下文,agent-loop 之后才写问题,所以顺序由事件 seq 保证。
func TestPromptLeadingRendersBeforeQuestion(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountReady(t, ctx, app, session.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, memory.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, promptsprovider.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, llm.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, tools.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, agentloop.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, controlgo.Plugin(), nil)

	rawLLM, err := app.Root().Service("llm")
	kernaltest.NoErr(t, err)
	provider := &recordProvider{}
	if _, err := rawLLM.(*llm.Registry).Register(provider); err != nil {
		t.Fatal(err)
	}
	rawCtl, err := app.Root().Service(control.ServiceName)
	kernaltest.NoErr(t, err)
	c := &ctlClient{inv: rawCtl.(control.Invoker)}

	info, err := c.Create(ctx, control.CreateRequest{Title: "leading"})
	kernaltest.NoErr(t, err)
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "问题",
		Leading: []control.PromptLeading{{Text: "## 工作区上下文\n- 代码注释用中文", Source: "测试"}},
	}); err != nil {
		t.Fatalf("带开场上下文的 prompt 失败: %v", err)
	}

	msgs := provider.messages()
	if len(msgs) != 3 {
		t.Fatalf("无历史时应为 [system][user(上下文)][user(问题)],实际 %d 条: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != llm.RoleSystem {
		t.Fatalf("第 1 条应是 system: %+v", msgs[0])
	}
	if msgs[1].Role != llm.RoleUser || !strings.Contains(msgs[1].Text(), "## 工作区上下文") {
		t.Fatalf("第 2 条应是 user(开场上下文): %+v", msgs[1])
	}
	if msgs[2].Role != llm.RoleUser || msgs[2].Text() != "问题" {
		t.Fatalf("第 3 条应是 user(问题): %+v", msgs[2])
	}
}
