package subagentlocal_test

// 端到端:父 agent 调 subagent 工具 → subagent-local 跑子会话 →
// 子代理用受控工具 → 父只收到摘要与 usage;子会话不写进父事件。

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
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
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "host-modules", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": steps, "defaultModel": "replay",
		"models": []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
	})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-tools", nil)
	// 子代理档案允许的测试工具。
	if _, err := app.Plugin(contract.Func("test-child-tool", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		return reg.Register(tools.ToolDef{Name: "child_tool", Summary: "child only",
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "child tool ok"}}}, nil
			}})
	}).WithInject("tools"), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "seam-subagent", nil)
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})
	kernaltest.MountByIDReady(t, context.Background(), app, builtins.Plugins(), "subagent-local", map[string]any{"maxDepth": 1})
	mountTS := func(dir string, cfg map[string]any) {
		t.Helper()
		manifest, err := plugin.Load(dir)
		if err != nil {
			t.Fatalf("读取清单 %s: %v", dir, err)
		}
		p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
		if err != nil {
			t.Fatalf("构造 %s: %v", dir, err)
		}
		f := kernaltest.Mount(t, app, p, cfg)
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("等待 %s: %v", dir, err)
		}
	}
	mountTS("../../tool/subagent-helper", map[string]any{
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
	kernaltest.NoErr(t, err)
	// 运行期进度:子代理还没结束时,父工具卡片就应该能拿到一份 running 快照。
	progress := make(chan tools.Progress, 32)
	disposeProgress := app.Root().On(tools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if p, ok := args[0].(tools.Progress); ok {
				select {
				case progress <- p:
				default:
				}
			}
		}
		return nil, nil
	})
	defer func() { _ = disposeProgress(context.Background()) }()
	res, err := ag.Run(context.Background(), parent, "帮我查 foo")
	if err != nil {
		t.Fatalf("父轮失败: %v", err)
	}
	if res.Text != "父结论" || res.Steps != 2 {
		t.Fatalf("父结果 = %+v", res)
	}
	// 进度事件是同步广播,但子代理的收尾与 token 增量可能晚于父轮返回:
	// 用带超时的等待收集,避免把调度时序当成契约。
	var liveRunning bool
	var liveKinds map[string]bool
	var seen []string
	deadline := time.After(2 * time.Second)
	for liveKinds == nil || (!liveKinds["assistant"] && !liveKinds["tool"]) {
		select {
		case p := <-progress:
			var d struct {
				Subagent struct {
					Status     string `json:"status"`
					Transcript []struct {
						Kind string `json:"kind"`
					} `json:"transcript"`
				} `json:"subagent"`
			}
			if json.Unmarshal(p.Details, &d) != nil {
				continue
			}
			seen = append(seen, fmt.Sprintf("%s/%d", d.Subagent.Status, len(d.Subagent.Transcript)))
			if d.Subagent.Status == "running" {
				liveRunning = true
				if len(d.Subagent.Transcript) > 0 {
					liveKinds = map[string]bool{}
					for _, e := range d.Subagent.Transcript {
						liveKinds[e.Kind] = true
					}
				}
			}
		case <-deadline:
			// 至少应看到一条带 transcript 的 running 快照;具体条目取决于事件顺序。
			t.Fatalf("没有拿到带内容的子代理运行期快照: running=%v kinds=%v events=%v", liveRunning, liveKinds, seen)
		}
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
