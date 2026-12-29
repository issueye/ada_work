package tooldiscipline

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

type fakeControl struct{ sessions []control.SessionInfo }

func (f *fakeControl) Invoke(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	if method != control.MethodSessionList {
		return nil, control.Unimplemented("fakeControl 不支持 " + method)
	}
	return json.Marshal(f.sessions)
}

func mount(t *testing.T, cfg map[string]any, infos []control.SessionInfo) *kernaltest.App {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	ctx := context.Background()
	if infos != nil {
		fc := &fakeControl{sessions: infos}
		prov := contract.Func("fake-control-provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			_, err := ctx.Provide("control", control.Invoker(fc))
			return nil, err
		}).WithProvide("control")
		kernaltest.MountReady(t, ctx, app, prov, nil)
	}
	kernaltest.MountReady(t, ctx, app, Plugin(), cfg)
	return app
}

func request(t *testing.T, app *kernaltest.App, ctx context.Context, sessionID, system string) *llm.Request {
	t.Helper()
	req := &llm.Request{Model: "m", SessionID: sessionID, TurnID: "t1", Messages: []llm.Message{
		{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: system}}},
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "问题"}}},
	}}
	v, err := app.Root().Waterfall(ctx, llm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall: %v", err)
	}
	return v.(*llm.Request)
}

func allText(req *llm.Request) string {
	var parts []string
	for _, m := range req.Messages {
		parts = append(parts, string(m.Role)+":"+m.Text())
	}
	return strings.Join(parts, "\n---\n")
}

// 模式分流:机器人变体带机器人验证口径且不重复 dispatch 的
// 派发口径(去重);AGENT 变体可 background_wait;未知按 AGENT。
func TestVariantByMode(t *testing.T) {
	app := mount(t, nil, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
		{ID: "s-agent", ExecMode: control.ExecModeAgent},
		{ID: "s-task", ExecMode: control.ExecModeRobot, Kind: control.SessionKindTask},
	})
	robot := allText(request(t, app, context.Background(), "s-robot", "sys"))
	for _, want := range []string{"工具纪律(行为契约):", "机器人主轮不要 background_wait",
		"explore=只读探索", "人格与记忆分开"} {
		if !strings.Contains(robot, want) {
			t.Fatalf("机器人变体缺 %q:\n%s", want, robot)
		}
	}
	for _, banned := range []string{"主轮只管派发", "派发失败不下场", "declare_short_task"} {
		if strings.Contains(robot, banned) {
			t.Fatalf("机器人变体不应重复 dispatch 纪律 %q:\n%s", banned, robot)
		}
	}
	agent := allText(request(t, app, context.Background(), "s-agent", "sys"))
	if !strings.Contains(agent, "可 background_wait 等结果") ||
		strings.Contains(agent, "机器人主轮不要 background_wait") {
		t.Fatalf("AGENT 变体验证口径不对:\n%s", agent)
	}
	task := allText(request(t, app, context.Background(), "s-task", "sys"))
	if strings.Contains(task, "机器人主轮不要 background_wait") {
		t.Fatalf("任务会话不应拿机器人变体:\n%s", task)
	}
	unknown := allText(request(t, app, context.Background(), "s-none", "sys"))
	if !strings.Contains(unknown, "工具纪律(行为契约):") {
		t.Fatalf("未知模式应带通用纪律不静默缺席:\n%s", unknown)
	}
	// 头部位置:纪律在第一条 system 之后、user 之前。
	req := request(t, app, context.Background(), "s-robot-2", "sys")
	_ = req
	app2 := mount(t, nil, []control.SessionInfo{{ID: "s-robot", ExecMode: control.ExecModeRobot}})
	req = request(t, app2, context.Background(), "s-robot", "sys")
	if len(req.Messages) != 3 || req.Messages[0].Text() != "sys" ||
		req.Messages[1].Role != llm.RoleSystem ||
		!strings.HasPrefix(req.Messages[1].Text(), "工具纪律(行为契约):") ||
		req.Messages[2].Role != llm.RoleUser {
		t.Fatalf("纪律应插在首条 system 之后:%s", allText(req))
	}
}

// 子代理分流:execute 带 plan/验证条目,explore 只读变体不
// 宣称 plan_set/background_run 等不存在的工具。
func TestVariantSubagent(t *testing.T) {
	app := mount(t, nil, nil)
	mkCtx := func(id, agent string) context.Context {
		sess := &fakeSession{id: id, meta: session.Meta{Agent: agent, Parent: "p", Depth: 1}}
		return session.WithSession(context.Background(), sess)
	}
	exec := allText(request(t, app, mkCtx("c-exec", "execute"), "c-exec", "sys"))
	for _, want := range []string{"先 plan 后探索", "完成前验证", "验证分级"} {
		if !strings.Contains(exec, want) {
			t.Fatalf("execute 变体缺 %q:\n%s", want, exec)
		}
	}
	if strings.Contains(exec, "派 subagent") || strings.Contains(exec, "人格与记忆分开") {
		t.Fatalf("execute 变体不应带派发/记忆条目:\n%s", exec)
	}
	ro := allText(request(t, app, mkCtx("c-explore", "explore"), "c-explore", "sys"))
	for _, banned := range []string{"plan_set", "background_run", "memory_write", "派 subagent"} {
		if strings.Contains(ro, banned) {
			t.Fatalf("只读变体不应宣称工具 %q:\n%s", banned, ro)
		}
	}
	if !strings.Contains(ro, "回报带证据") {
		t.Fatalf("只读变体应带证据回报:\n%s", ro)
	}
}

// 存量旧段双注入处理:Instruction 里的旧纪律段剥离后只剩
// 现行版一份,段外自写内容保留;重复注入幂等字节不变。
func TestStripLegacyBlockNoDoubleInject(t *testing.T) {
	app := mount(t, nil, []control.SessionInfo{{ID: "s1", ExecMode: control.ExecModeAgent}})
	legacy := "你是研究员。\n\n工具纪律(行为契约):\n1. 旧条目一\n2. 旧条目二\n\n用户自写段:称呼老板。"
	req := request(t, app, context.Background(), "s1", legacy)
	text := allText(req)
	if strings.Count(text, "工具纪律(行为契约):") != 1 {
		t.Fatalf("纪律段应只有一份:\n%s", text)
	}
	if strings.Contains(text, "旧条目") || !strings.Contains(text, "先 plan 后探索") {
		t.Fatalf("旧段应被现行版替换:\n%s", text)
	}
	if !strings.Contains(text, "你是研究员。") || !strings.Contains(text, "用户自写段:称呼老板。") {
		t.Fatalf("段外自写内容应保留:\n%s", text)
	}
	// 幂等:同一请求再过一遍 waterfall 字节不变(缓存口径)。
	before := allText(req)
	v, err := app.Root().Waterfall(context.Background(), llm.EventRequest, req)
	if err != nil {
		t.Fatal(err)
	}
	if after := allText(v.(*llm.Request)); after != before {
		t.Fatalf("重复注入应幂等:\n%s\n---\n%s", before, after)
	}
	// 旧版带监听表述的标题同样剥离。
	req2 := request(t, app, context.Background(), "s2",
		"职责。\n\n工具纪律(行为契约,监听会按此核对):\n1. 旧")
	if strings.Contains(allText(req2), "监听会按此核对") {
		t.Fatalf("旧版标题段应剥离:\n%s", allText(req2))
	}
}

// 变体按会话冻结:模式投影中途变化不改头部(前缀缓存)。
func TestVariantFrozenPerSession(t *testing.T) {
	fc := &fakeControl{sessions: []control.SessionInfo{{ID: "s1", ExecMode: control.ExecModeRobot}}}
	app := kernaltest.NewApp(t, kernaltest.Options{})
	ctx := context.Background()
	prov := contract.Func("fake-control-provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("control", control.Invoker(fc))
		return nil, err
	}).WithProvide("control")
	kernaltest.MountReady(t, ctx, app, prov, nil)
	kernaltest.MountReady(t, ctx, app, Plugin(), nil)
	first := allText(request(t, app, ctx, "s1", "sys"))
	fc.sessions[0].ExecMode = control.ExecModeAgent
	second := allText(request(t, app, ctx, "s1", "sys"))
	if first != second {
		t.Fatalf("同会话变体应冻结:\n%s\n---\n%s", first, second)
	}
}

// inject=false:不注入也不剥离存量旧段。
func TestInjectDisabled(t *testing.T) {
	app := mount(t, map[string]any{"inject": false}, nil)
	req := request(t, app, context.Background(), "s1", "职责。\n\n工具纪律(行为契约):\n1. 旧")
	if !strings.Contains(allText(req), "1. 旧") || strings.Contains(allText(req), "先 plan") {
		t.Fatalf("关闭时应原样:\n%s", allText(req))
	}
}

type fakeSession struct {
	id   string
	meta session.Meta
}

func (s *fakeSession) ID() string         { return s.id }
func (s *fakeSession) Meta() session.Meta { return s.meta }
func (s *fakeSession) Append(...session.Event) ([]uint64, error) {
	return nil, nil
}
func (s *fakeSession) Events(uint64, int) ([]session.Event, error) { return nil, nil }
func (s *fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, nil
}
func (s *fakeSession) Turn() session.TurnInfo { return session.TurnInfo{} }
func (s *fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return nil, nil, nil
}
func (s *fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (s *fakeSession) Project(string) (any, error)                          { return nil, nil }
