package agentloop_test

// 机器人主轮工具面收窄(C)整轮守卫:默认面不含写/shell/
// tool_exec、含派发/计划/问答/只读与声明工具;声明短任务
// 后下一步展开全集;下一轮恢复默认面;AGENT 与子代理面不变。

import (
	"context"
	"encoding/json"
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

// mountFaceAgent 装配最小 agent:注册一组代表工具并捕获
// 每步请求的工具面名单。
func mountFaceAgent(t *testing.T, steps []replay.Step) (*agentloop.Agent, *[][]string) {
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
	var faces [][]string
	app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			names := make([]string, 0, len(req.Tools))
			for _, tool := range req.Tools {
				names = append(names, tool.Name)
			}
			faces = append(faces, names)
		}
		return next(input)
	})
	return kernaltest.Service[*agentloop.Agent](t, app, "agent"), &faces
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
	ag, faces := mountFaceAgent(t, []replay.Step{
		faceCallStep("c1", "declare_short_task", `{"reason":"改一行配置,还剩 1 步","remainingSteps":1}`),
		faceCallStep("c2", "write_file", `{"path":"a.txt","content":"x"}`),
		finalStep("done", 1, 1),
		finalStep("next turn", 1, 1),
	})
	ctx := context.Background()
	sess, err := ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := ag.Run(ctx, sess, "改一行配置"); err != nil {
		t.Fatal(err)
	}
	if len(*faces) != 3 {
		t.Fatalf("应捕获 3 步请求面,实际 %d:%v", len(*faces), *faces)
	}
	assertRobotDefaultFace(t, (*faces)[0])
	// 声明后下一步展开全集(含写/shell/tool_exec/未知插件)。
	for _, want := range []string{"declare_short_task", "write_file", "run_shell", "tool_exec", "plugin_unknown", "subagent"} {
		if !faceHas((*faces)[1], want) {
			t.Errorf("展开面应含 %s,实际 %v", want, (*faces)[1])
		}
	}
	// 下一轮恢复默认面。
	if _, err := ag.Run(ctx, sess, "再看看"); err != nil {
		t.Fatal(err)
	}
	if len(*faces) != 4 {
		t.Fatalf("下一轮应再捕获 1 步,实际 %v", *faces)
	}
	assertRobotDefaultFace(t, (*faces)[3])
}

func TestAgentAndSubagentToolFaceUnchanged(t *testing.T) {
	for _, meta := range []session.Meta{
		{ExecMode: "agent", Kind: "main"},
		{ExecMode: "robot", Kind: "main", Agent: "execute", Parent: "p", Depth: 1},
		{ExecMode: "robot", Kind: "task"},
	} {
		ag, faces := mountFaceAgent(t, []replay.Step{finalStep("done", 1, 1)})
		sess, err := ag.Open(context.Background(), meta)
		kernaltest.NoErr(t, err)
		if _, err := ag.Run(context.Background(), sess, "hi"); err != nil {
			t.Fatal(err)
		}
		if len(*faces) != 1 {
			t.Fatalf("meta %+v 应捕获 1 步,实际 %v", meta, *faces)
		}
		face := (*faces)[0]
		for _, want := range []string{"write_file", "run_shell", "tool_exec", "plugin_unknown", "subagent"} {
			if !faceHas(face, want) {
				t.Errorf("meta %+v 工具面应含 %s(不变),实际 %v", meta, want, face)
			}
		}
		if faceHas(face, "declare_short_task") {
			t.Errorf("meta %+v 不应多声明工具,实际 %v", meta, face)
		}
	}
}

func TestRobotSideChatToolFaceNarrowed(t *testing.T) {
	ag, faces := mountFaceAgent(t, []replay.Step{finalStep("done", 1, 1)})
	sess, err := ag.Open(context.Background(), session.Meta{ExecMode: "robot", Kind: "side"})
	kernaltest.NoErr(t, err)
	if _, err := ag.Run(context.Background(), sess, "旁聊问一句"); err != nil {
		t.Fatal(err)
	}
	if len(*faces) != 1 {
		t.Fatalf("应捕获 1 步,实际 %v", *faces)
	}
	assertRobotDefaultFace(t, (*faces)[0])
}
