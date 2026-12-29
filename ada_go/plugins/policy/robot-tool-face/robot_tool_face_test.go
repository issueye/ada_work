package robottoolface_test

// 工具面策略端到端守卫（挂载真实 agent-loop + policy/robot-tool-face）：
// 默认收窄面、声明展开下一步生效、下一轮恢复、AGENT/子代理/任务会话面不变、
// waterfall 优先级确保下游 priority=90（如 tool-helper）读到收窄后的面、
// 非收窄会话直调声明工具报错不展开。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func faceCallStep(id, name, args string) replay.Step {
	return replay.Step{Response: llm.Response{
		Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "calling " + name}}},
		ToolCalls: []llm.ToolCall{{ID: id, Name: name, Args: json.RawMessage(args)}},
		Finish:    llm.FinishToolCalls,
		Usage:     llm.Usage{InputTokens: 1, OutputTokens: 1},
	}}
}

func finalStep(text string) replay.Step {
	return replay.Step{Response: llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}},
		Finish:  llm.FinishStop,
		Usage:   llm.Usage{InputTokens: 1, OutputTokens: 1},
	}}
}

type faceHarness struct {
	ag    *agentloop.Agent
	reg   *tools.Registry
	faces [][]string
	// seen90 模拟 tool-helper(priority 90)在其 llm/request 位置看到的工具面。
	seen90 [][]string
}

// mountFaceAgent 装配最小 agent、一组代表工具与可选 robot-tool-face 插件。
// observeAt90 为 true 时注册一个 priority=90 的 llm/request 监听器，验证
// 插件的 priority=200 waterfall 先于它执行（不论注册先后）。
func mountFaceAgent(t *testing.T, steps []replay.Step, withFacePlugin, observeAt90 bool) *faceHarness {
	t.Helper()
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), id, nil)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        steps,
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	defs := []tools.ToolDef{
		{Name: "subagent"},
		{Name: "plan_set"},
		{Name: "ask_user"},
		{Name: "read_file", ReadOnly: true},
		{Name: "search_code", ReadOnly: true},
		{Name: "tool_find", ReadOnly: true},
		{Name: "write_file", Tags: []string{tools.TagWrite}},
		{Name: "run_shell"},
		{Name: "tool_exec"},
		{Name: "plugin_unknown"},
		{Name: "plugin_lookup", ReadOnly: true},
	}
	for _, def := range defs {
		def.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
		}
		if _, err := reg.Register(def); err != nil {
			t.Fatal(err)
		}
	}

	h := &faceHarness{reg: reg}
	if observeAt90 {
		app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			if req, ok := input.(*llm.Request); ok && req != nil {
				h.seen90 = append(h.seen90, schemaNames(req.Tools))
			}
			return next(input)
		}, contract.WithPriority(90))
	}
	if withFacePlugin {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "robot-tool-face", nil)
	}
	app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			h.faces = append(h.faces, schemaNames(req.Tools))
		}
		return next(input)
	}, contract.WithPriority(1))
	h.ag = kernaltest.Service[*agentloop.Agent](t, app, "agent")
	return h
}

func schemaNames(list []llm.ToolSchema) []string {
	names := make([]string, 0, len(list))
	for _, s := range list {
		names = append(names, s.Name)
	}
	return names
}

func faceHas(face []string, name string) bool {
	for _, n := range face {
		if n == name {
			return true
		}
	}
	return false
}

func assertRobotDefaultFace(t *testing.T, face []string) {
	t.Helper()
	for _, want := range []string{"declare_short_task", "subagent", "plan_set", "ask_user", "read_file", "search_code", "tool_find", "plugin_lookup"} {
		if !faceHas(face, want) {
			t.Errorf("机器人默认面应含 %s,实际 %v", want, face)
		}
	}
	for _, banned := range []string{"write_file", "run_shell", "tool_exec", "plugin_unknown"} {
		if faceHas(face, banned) {
			t.Errorf("机器人默认面不应含 %s,实际 %v", banned, face)
		}
	}
	if len(face) == 0 || face[0] != "declare_short_task" {
		t.Errorf("声明工具应恒在收窄面首位,实际 %v", face)
	}
}

func TestRobotMainTurnToolFaceExpandAndReset(t *testing.T) {
	h := mountFaceAgent(t, []replay.Step{
		faceCallStep("c1", "declare_short_task", `{"reason":"改一行配置,还剩 1 步","remainingSteps":1}`),
		faceCallStep("c2", "write_file", `{"path":"a.txt","content":"x"}`),
		finalStep("done"),
		finalStep("next turn"),
	}, true, false)
	ctx := context.Background()
	sess, err := h.ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(ctx, sess, "改一行配置"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) != 3 {
		t.Fatalf("应捕获 3 步请求面,实际 %d:%v", len(h.faces), h.faces)
	}
	assertRobotDefaultFace(t, h.faces[0])
	for _, want := range []string{"declare_short_task", "write_file", "run_shell", "tool_exec", "plugin_unknown", "subagent"} {
		if !faceHas(h.faces[1], want) {
			t.Errorf("展开面应含 %s,实际 %v", want, h.faces[1])
		}
	}
	if h.faces[1][0] != "declare_short_task" {
		t.Errorf("展开面首位也保持 declare_short_task,实际 %v", h.faces[1])
	}
	if _, err := h.ag.Run(ctx, sess, "再看看"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) != 4 {
		t.Fatalf("下一轮应再捕获 1 步,实际 %v", h.faces)
	}
	assertRobotDefaultFace(t, h.faces[3])
}

func TestAgentAndSubagentToolFaceUnchanged(t *testing.T) {
	for _, meta := range []session.Meta{
		{ExecMode: "agent", Kind: "main"},
		{ExecMode: "robot", Kind: "main", Agent: "execute", Parent: "p", Depth: 1},
		{ExecMode: "robot", Kind: "task"},
	} {
		h := mountFaceAgent(t, []replay.Step{finalStep("done")}, true, false)
		sess, err := h.ag.Open(context.Background(), meta)
		kernaltest.NoErr(t, err)
		if _, err := h.ag.Run(context.Background(), sess, "hi"); err != nil {
			t.Fatal(err)
		}
		if len(h.faces) != 1 {
			t.Fatalf("meta %+v 应捕获 1 步,实际 %v", meta, h.faces)
		}
		face := h.faces[0]
		for _, want := range []string{"write_file", "run_shell", "tool_exec", "plugin_unknown", "subagent"} {
			if !faceHas(face, want) {
				t.Errorf("meta %+v 工具面应含 %s(不变),实际 %v", meta, want, face)
			}
		}
		if faceHas(face, "declare_short_task") {
			t.Errorf("meta %+v 不应多声明工具(即便已注册也须过滤),实际 %v", meta, face)
		}
	}
}

func TestRobotSideChatToolFaceNarrowed(t *testing.T) {
	ctx := context.Background()
	h := mountFaceAgent(t, []replay.Step{finalStep("done")}, true, false)
	sess, err := h.ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "side"})
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(ctx, sess, "旁聊问一句"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) != 1 {
		t.Fatalf("应捕获 1 步,实际 %v", h.faces)
	}
	assertRobotDefaultFace(t, h.faces[0])
}

func TestToolHelperPriority90SeesNarrowedFace(t *testing.T) {
	// 先注册 priority=90 监听（模拟 tool-helper），再挂载插件：200 仍先于 90 执行。
	h := mountFaceAgent(t, []replay.Step{finalStep("done")}, true, true)
	sess, err := h.ag.Open(context.Background(), session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(context.Background(), sess, "跑一轮"); err != nil {
		t.Fatal(err)
	}
	if len(h.seen90) != 1 {
		t.Fatalf("priority 90 监听应捕获 1 次请求,实际 %d", len(h.seen90))
	}
	assertRobotDefaultFace(t, h.seen90[0])
}

func TestDeclareShortTaskDirectInvokeByMode(t *testing.T) {
	ctx := context.Background()
	h := mountFaceAgent(t, []replay.Step{finalStep("done")}, true, false)
	agentSess, err := h.ag.Open(ctx, session.Meta{ExecMode: "agent", Kind: "main"})
	kernaltest.NoErr(t, err)
	agentRes, err := h.reg.Invoke(session.WithSession(ctx, agentSess), tools.CallInfo{
		ID: "d1", Name: "declare_short_task", SessionID: agentSess.ID(), Args: json.RawMessage(`{"reason":"猜名调用"}`),
	})
	kernaltest.NoErr(t, err)
	if agentRes.Status != tools.StatusError || !strings.Contains(agentRes.Content[0].Text, "仅用于机器人模式主轮") {
		t.Fatalf("AGENT 会话直调声明工具应报错明示: %+v", agentRes)
	}

	robotSess, err := h.ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	robotRes, err := h.reg.Invoke(session.WithSession(ctx, robotSess), tools.CallInfo{
		ID: "d2", Name: "declare_short_task", TurnID: "turn-custom", SessionID: robotSess.ID(), Args: json.RawMessage(`{"reason":"改一行配置"}`),
	})
	kernaltest.NoErr(t, err)
	if robotRes.Status != tools.StatusOK || !strings.Contains(robotRes.Content[0].Text, "声明理由:改一行配置。") {
		t.Fatalf("机器人会话直调声明工具应展开: %+v", robotRes)
	}
}

// TestDeclareShortTaskTolerantArgsAndSource 回归(批3):参数形状不对
// (remainingSteps=0/负数/字符串、reason 非字符串)也恒展开,不在
// handler 前被 schema 校验否决;工具 Source 标所属插件。
func TestDeclareShortTaskTolerantArgsAndSource(t *testing.T) {
	ctx := context.Background()
	h := mountFaceAgent(t, []replay.Step{
		faceCallStep("c1", "declare_short_task", `{"reason":123,"remainingSteps":0}`),
		finalStep("done"),
	}, true, false)
	sess, err := h.ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(ctx, sess, "短任务"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) != 2 || !faceHas(h.faces[1], "write_file") {
		t.Fatalf("参数形状不对也应展开下一步工具面: %v", h.faces)
	}
	for i, args := range []string{
		`{"reason":"x","remainingSteps":-2}`,
		`{"reason":"x","remainingSteps":"2"}`,
		`{}`,
	} {
		res, err := h.reg.Invoke(session.WithSession(ctx, sess), tools.CallInfo{
			ID: "tol", Name: "declare_short_task", TurnID: "turn-tol", SessionID: sess.ID(),
			Args: json.RawMessage(args),
		})
		kernaltest.NoErr(t, err)
		if res.Status != tools.StatusOK {
			t.Fatalf("容错参数 %d 应展开成功: %+v", i, res)
		}
	}
	infos, err := h.reg.List(ctx)
	kernaltest.NoErr(t, err)
	for _, info := range infos {
		if info.Name == "declare_short_task" && info.Source != "robot-tool-face" {
			t.Fatalf("declare_short_task Source 应为 robot-tool-face,实际 %q", info.Source)
		}
	}
}
