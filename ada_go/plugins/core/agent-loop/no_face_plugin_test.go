package agentloop_test

// 循环通用性守卫：core/agent-loop 自身不再内置机器人模式工具面收窄——
// 未挂载 policy/robot-tool-face 时，即便会话 Meta.ExecMode=robot，模型请求
// 也带完整 compact 工具面且不多 declare_short_task。

import (
	"context"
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

func TestAgentLoopDoesNotNarrowWithoutFacePlugin(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), id, nil)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        []replay.Step{finalStep("done", 1, 1)},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	for _, def := range []tools.ToolDef{{Name: "write_file"}, {Name: "tool_exec"}, {Name: "read_file", ReadOnly: true}} {
		def.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
		}
		if _, err := reg.Register(def); err != nil {
			t.Fatal(err)
		}
	}
	var gotTools []string
	app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			for _, s := range req.Tools {
				gotTools = append(gotTools, s.Name)
			}
		}
		return next(input)
	})
	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := ag.Run(ctx, sess, "hi"); err != nil {
		t.Fatal(err)
	}
	has := func(name string) bool {
		for _, n := range gotTools {
			if n == name {
				return true
			}
		}
		return false
	}
	if !has("write_file") || !has("tool_exec") || has("declare_short_task") {
		t.Fatalf("未挂工具面策略插件时循环不应收窄或合成工具: %v", gotTools)
	}
}
