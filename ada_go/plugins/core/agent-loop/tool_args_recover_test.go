package agentloop_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// 端到端复现：模型先返回一次无法解析/被截断的工具参数（provider 已包装为安全 JSON），
// 回合不应中断；工具层把原因作为普通工具错误回给模型，模型下一轮正常给出回答。
func TestInvalidToolArgsRecoversWithinTurn(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})

	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	badArgs := llm.WrapInvalidToolArgs("参数被 max_tokens 截断，本次未执行，请缩小单次编辑内容后重试")
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{
			{Response: llm.Response{
				Message:   llm.Message{Role: llm.RoleAssistant},
				ToolCalls: []llm.ToolCall{{ID: "call-bad", Name: "echo_write", Args: badArgs}},
				Finish:    llm.FinishToolCalls,
			}},
			{Response: llm.Response{
				Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "已拆分为小编辑并重新提交"}}},
				Finish:  llm.FinishStop,
			}},
		},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	rawTools, err := app.Root().Service("tools")
	kernaltest.NoErr(t, err)
	reg := rawTools.(*tools.Registry)
	var writes atomic.Int32
	if _, err := reg.Register(tools.ToolDef{
		Name: "echo_write", Summary: "测试写入",
		Handler: func(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
			writes.Add(1)
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "written"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	rawAgent, err := app.Root().Service("agent")
	kernaltest.NoErr(t, err)
	ag := rawAgent.(*agentloop.Agent)
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "修改文件")
	if err != nil {
		t.Fatalf("残缺工具参数不应中断整轮：%v", err)
	}
	if !strings.Contains(res.Text, "已拆分为小编辑") {
		t.Fatalf("模型应在第二轮继续回答，实际 %+v", res)
	}
	if writes.Load() != 0 {
		t.Fatalf("残缺参数绝不能执行写入工具，实际执行 %d 次", writes.Load())
	}
	if res.ToolCalls != 1 {
		t.Fatalf("包装参数应作为一次工具结果回给模型，实际 ToolCalls=%d", res.ToolCalls)
	}
}
