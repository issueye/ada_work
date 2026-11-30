package subagentlocal_test

// 端到端:父 agent 调 subagent 工具 → subagent-local 跑子会话 →
// 子代理用受控工具 → 父只收到摘要与 usage;子会话不写进父事件。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestSubagentEndToEnd(t *testing.T) {
	steps := []replay.Step{
		{Response: llm.Response{ // 父第 1 步:委派
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "委派"}}},
			ToolCalls: []llm.ToolCall{{ID: "s1", Name: "subagent",
				Args: json.RawMessage(`{"description":"查函数","prompt":"找 foo","agent":"explore"}`)}},
			Finish: llm.FinishToolCalls,
			Usage:  llm.Usage{InputTokens: 10, OutputTokens: 2},
		}},
		{Response: llm.Response{ // 子第 1 步:用受控工具
			Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "查"}}},
			ToolCalls: []llm.ToolCall{{ID: "s2", Name: "child_tool"}},
			Finish:    llm.FinishToolCalls,
			Usage:     llm.Usage{InputTokens: 20, OutputTokens: 3},
		}},
		{Response: llm.Response{ // 子第 2 步:结论
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "子代理结论"}}},
			Finish:  llm.FinishStop,
			Usage:   llm.Usage{InputTokens: 30, OutputTokens: 4},
		}},
		{Response: llm.Response{ // 父第 2 步:汇总
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "父结论"}}},
			Finish:  llm.FinishStop,
			Usage:   llm.Usage{InputTokens: 40, OutputTokens: 5},
		}},
	}
	app := kernel.New(kernel.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk := builtins.Plugins()[id]
		if mk == nil {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), kernel.NewConfig(cfg))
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
	mount("seam-llm", nil)
	mount("llm-replay", map[string]any{
		"steps": steps, "defaultModel": "replay",
		"models": []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
	})
	mount("seam-tools", nil)
	// 子代理档案允许的测试工具。
	if _, err := app.Plugin(kernel.Func("test-child-tool", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		return reg.Register(tools.ToolDef{Name: "child_tool", Summary: "child only",
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "child tool ok"}}}, nil
			}})
	}).WithInject("tools"), kernel.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	mount("seam-subagent", nil)
	mount("agent-loop", map[string]any{"model": "replay"})
	mount("subagent-local", map[string]any{"maxDepth": 1})
	mount("subagent-helper", map[string]any{
		"defaultAgent": "explore",
		"agents": map[string]any{
			"explore": map[string]any{
				"prompt": "你是只读探索子代理。",
				"tools":  map[string]any{"allow": []any{"child_tool"}},
			},
		},
	})

	raw, _ := app.Root().Service("agent")
	ag := raw.(*agentloop.Agent)
	parent, err := ag.Open(context.Background(), session.Meta{Title: "父", Workspace: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(context.Background(), parent, "帮我查 foo")
	if err != nil {
		t.Fatalf("父轮失败: %v", err)
	}
	if res.Text != "父结论" || res.Steps != 2 {
		t.Fatalf("父结果 = %+v", res)
	}
	// 用量包含子代理的两步(20/3、30/4)与父两步。
	if res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 14 {
		t.Fatalf("父轮用量未累加子代理: %+v", res.Usage)
	}

	evs, _ := parent.Events(0, 0)
	var subResult tools.Result
	for _, ev := range evs {
		if ev.Type != session.TypeToolResult {
			continue
		}
		var p struct {
			Call   tools.CallInfo `json:"call"`
			Result tools.Result   `json:"result"`
		}
		if json.Unmarshal(ev.Data, &p) == nil && p.Call.Name == "subagent" {
			subResult = p.Result
		}
	}
	if subResult.Status != tools.StatusOK || len(subResult.Content) == 0 ||
		!strings.Contains(subResult.Content[0].Text, "子代理结论") {
		t.Fatalf("父没有拿到子代理摘要: %+v", subResult)
	}
	var details struct {
		Subagent struct {
			ChildSessionID string `json:"childSessionId"`
			Agent          string `json:"agent"`
			Transcript     []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
				Name string `json:"name"`
			} `json:"transcript"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(subResult.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details.Subagent.ChildSessionID == "" || details.Subagent.Agent != "explore" {
		t.Fatalf("details 缺子会话: %+v", details)
	}
	kinds := map[string]bool{}
	for _, e := range details.Subagent.Transcript {
		kinds[e.Kind] = true
	}
	if !kinds["user"] || !kinds["assistant"] || !kinds["tool"] {
		t.Fatalf("transcript 缺少用户/助手/工具条目: %+v", details.Subagent.Transcript)
	}
	// 子会话事件不能写进父会话:父只有 subagent 这一个工具调用/结果。
	calls, results := 0, 0
	for _, ev := range evs {
		switch ev.Type {
		case session.TypeToolCall:
			calls++
		case session.TypeToolResult:
			results++
		}
	}
	if calls != 1 || results != 1 {
		t.Fatalf("子会话事件串进了父会话: calls=%d results=%d", calls, results)
	}
}
