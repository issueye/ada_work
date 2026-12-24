package agentloop_test

// RunScoped 的逐轮能力:模型覆盖、提示追加、工具范围(含 meta 工具)、
// 子代理归因与工具用量累加。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// scopedTools 注册 allowed/denied/tool_exec 三个测试工具。
func scopedTools() contract.Plugin {
	return contract.Func("test-scoped-tools", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var ds []contract.Dispose
		okDef := tools.ToolDef{Name: "allowed", Summary: "allowed",
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}},
					Usage: &llm.Usage{InputTokens: 7, OutputTokens: 3}}, nil
			}}
		denyDef := tools.ToolDef{Name: "denied", Summary: "denied",
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "should not run"}}}, nil
			}}
		execDef := tools.ToolDef{Name: "tool_exec", Summary: "exec",
			Handler: func(c context.Context, _ tools.CallInfo) (tools.Result, error) {
				return reg.Invoke(c, tools.CallInfo{Name: "denied"})
			}}
		for _, d := range []tools.ToolDef{okDef, denyDef, execDef} {
			x, rerr := reg.Register(d)
			if rerr != nil {
				return nil, rerr
			}
			ds = append(ds, x)
		}
		return func(c context.Context) error {
			for _, d := range ds {
				_ = d(c)
			}
			return nil
		}, nil
	}).WithInject("tools")
}

func TestRunScoped(t *testing.T) {
	steps := []replay.Step{
		{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "调用工具"}}},
			ToolCalls: []llm.ToolCall{
				{ID: "c1", Name: "allowed"},
				{ID: "c2", Name: "denied"},
				{ID: "c3", Name: "tool_exec"},
			},
			Finish: llm.FinishToolCalls,
			Usage:  llm.Usage{InputTokens: 12, OutputTokens: 4},
		}},
		{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
			Finish:  llm.FinishStop,
			Usage:   llm.Usage{InputTokens: 20, OutputTokens: 6},
		}},
	}
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-prompts", map[string]any{"budget": 4096})
	mountSystemPrompt(t, app, map[string]any{"identity": "根代理"})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": steps, "defaultModel": "replay",
		"models": []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}, {ID: "fast", ContextWindow: 4096}},
	})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-tools", nil)
	f, err := app.Plugin(scopedTools(), contract.NewConfig(nil))
	kernaltest.NoErr(t, err)
	if err := f.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	// 捕获最终系统提示,确认 PromptSuffix 真的追加了。
	var seenPrompt string
	app.Root().On(prompts.EventAssembled, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if asm, ok := args[0].(*prompts.Assembly); ok && asm != nil {
			seenPrompt = asm.Text
		}
		return nil, nil
	})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(context.Background(), session.Meta{Title: "子", Parent: "parent", Agent: "explore", Depth: 1})
	kernaltest.NoErr(t, err)
	res, err := ag.RunScoped(context.Background(), sess, "do work", seamagent.RunOptions{
		Model:        "fast",
		PromptSuffix: "你是只读探索子代理。",
		Tools:        tools.Scope{Allow: []string{"allowed", "tool_exec"}},
	})
	if err != nil {
		t.Fatalf("RunScoped 失败: %v", err)
	}
	if !strings.Contains(seenPrompt, "你是只读探索子代理。") {
		t.Fatalf("PromptSuffix 未进入系统提示: %q", seenPrompt)
	}
	if res.Model != "fast" {
		t.Fatalf("模型覆盖失败: %q", res.Model)
	}
	// 工具用量(7/3)计入本轮总和:12+20+7 / 4+6+3。
	if res.Usage.InputTokens != 39 || res.Usage.OutputTokens != 13 {
		t.Fatalf("工具用量未累加: %+v", res.Usage)
	}

	evs, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	var results []tools.Result
	for _, ev := range evs {
		switch ev.Type {
		case session.TypeToolCall:
			var call tools.CallInfo
			if json.Unmarshal(ev.Data, &call) == nil && call.Origin != "subagent:explore" {
				t.Fatalf("工具调用归因不对: %+v", call)
			}
		case session.TypeToolResult:
			var p struct {
				Result tools.Result `json:"result"`
			}
			if json.Unmarshal(ev.Data, &p) == nil {
				results = append(results, p.Result)
			}
		}
	}
	if len(results) != 3 {
		t.Fatalf("应有 3 个工具结果,实际 %d", len(results))
	}
	// denied 在范围外,即使被脚本调用也只得到 denied;meta 工具同样不能绕过。
	if results[1].Status != tools.StatusDenied || results[2].Status != tools.StatusDenied {
		t.Fatalf("范围外工具应拒绝: %+v", results)
	}
}
