package agentloop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// 投影存在且超过 contextBudget 时,agent 必须返回 ECONTEXT,而不是把超长请求发给模型。
func TestContextBudgetReturnsECONTEXT(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	mountSessionStats(t, app)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
			Finish:  llm.FinishStop,
		}}},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay", "contextBudget": 1})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	_, err = ag.Run(ctx, sess, "hello")
	if !seamerr.Is(err, seamerr.ErrContext) {
		t.Fatalf("应返回 ECONTEXT,实际 %v", err)
	}
}

// 超预算时 agent 应调用 compaction 服务,压缩后继续请求,而不是直接拒绝。
func TestCompactionFitsBudget(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	mountSessionStats(t, app)
	mountCompactionBasic(t, app, map[string]any{"keepRecent": 4, "maxSummaryRune": 512})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
			Finish:  llm.FinishStop,
		}}},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay", "contextBudget": 300})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	long := strings.Repeat("x", 200)
	for i := 0; i < 12; i++ {
		data, _ := json.Marshal(llm.Message{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: long}}})
		if _, err := sess.Append(session.Event{
			Type: session.TypeUserMessage,
			Data: data,
		}); err != nil {
			t.Fatalf("预置历史失败: %v", err)
		}
	}
	res, err := ag.Run(ctx, sess, "short")
	if err != nil {
		t.Fatalf("压缩后应继续,实际 %v", err)
	}
	if res.Text != "done" {
		t.Fatalf("回复不正确: %+v", res)
	}
}

// 未配置绝对 contextBudget 时，按模型窗口的 compactThreshold 百分比自动压缩：
// 首次响应真实用量 650 达到 1000×50%=500，下一次调用前应写入 compact/summary 并继续完成。
func TestAutoCompactionAtModelWindowThreshold(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	mountSessionStats(t, app)
	mountCompactionBasic(t, app, map[string]any{"keepRecent": 4, "maxSummaryRune": 512})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{
			toolStep("c1", "ghost", 600, 50),
			finalStep("done-after-compress", 10, 2),
		},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 1000}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay", "compactThreshold": 50})
	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{Title: "auto-compact"})
	kernaltest.NoErr(t, err)
	// 自动压缩必须上报 agent/compacted:宿主据此清记忆注入哈希、
	// 下一轮重注入常驻记忆(早期块已被折叠)。
	var compacted []seamagent.CompactedEvent
	app.Root().On(seamagent.EventCompacted, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if ev, ok := args[0].(seamagent.CompactedEvent); ok {
				compacted = append(compacted, ev)
			}
		}
		return nil, nil
	})
	res, err := ag.Run(ctx, sess, "go")
	if err != nil || res.Text != "done-after-compress" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("达到阈值应自动压缩后继续: res=%+v err=%v", res, err)
	}
	evs, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	summaries := 0
	for _, e := range evs {
		if e.Type == session.TypeCompactSummary {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("应在第二次模型调用前自动写入 1 条摘要，实际 %d", summaries)
	}
	if len(compacted) != 1 || compacted[0].SessionID != sess.ID() || compacted[0].UpTo == 0 {
		t.Fatalf("自动压缩应上报 1 次 agent/compacted(带会话与新边界): %+v", compacted)
	}
}

// 同一步的多个工具调用必须并行;串行实现会在 barrier 处超时。
func TestParallelTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	app := kernaltest.NewApp(t, kernaltest.Options{})

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	barrier := contract.Func("barrier-tools", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		return reg.Register(tools.ToolDef{
			Name: "barrier",
			Handler: func(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
				started <- struct{}{}
				select {
				case <-release:
					return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
				case <-ctx.Done():
					return tools.Result{}, ctx.Err()
				}
			},
		})
	}).WithInject("tools")

	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	fiber := kernaltest.Mount(t, app, barrier, nil)
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("barrier 未就绪: %v", err)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{
			{Response: llm.Response{
				Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "run"}}},
				ToolCalls: []llm.ToolCall{
					{ID: "c1", Name: "barrier"},
					{ID: "c2", Name: "barrier"},
				},
				Finish: llm.FinishToolCalls,
			}},
			{Response: llm.Response{
				Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
				Finish:  llm.FinishStop,
			}},
		},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay", "maxParallelTools": 2})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	done := make(chan error, 1)
	go func() { _, err := ag.Run(ctx, sess, "start"); done <- err }()

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			close(release)
			t.Fatalf("工具调用没有并行: 只收到 %d 个开始信号", i)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("并行执行失败: %v", err)
	}
}

// 没有步数上限:模型连续调用工具超过旧的 8 步仍能继续,直到模型自己停止。
func TestNoStepLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	noop := contract.Func("noop-tools", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		return reg.Register(tools.ToolDef{
			Name: "noop",
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			},
		})
	}).WithInject("tools")

	steps := make([]replay.Step, 0, 11)
	for i := 0; i < 10; i++ {
		steps = append(steps, replay.Step{Response: llm.Response{
			Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "step"}}},
			ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("c%d", i), Name: "noop"}},
			Finish:    llm.FinishToolCalls,
		}})
	}
	// 10 次工具零写入零 plan 属探索型回合,完成核对只明示不打回,
	// 一次收尾;步数上限本身不存在。
	for i := 0; i < 1; i++ {
		steps = append(steps, replay.Step{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
			Finish:  llm.FinishStop,
		}})
	}

	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	fiber, err := app.Plugin(noop, contract.NewConfig(nil))
	kernaltest.NoErr(t, err)
	if err := fiber.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps":        steps,
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "keep going")
	if err != nil {
		t.Fatalf("无限步运行失败: %v", err)
	}
	if res.Steps != 11 || res.ToolCalls != 10 || !strings.HasPrefix(res.Text, "done") {
		t.Fatalf("步数/工具/结束不正确: %+v", res)
	}
}

func TestTurnWithReplayAndTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := kernaltest.NewApp(t, kernaltest.Options{})

	steps := []replay.Step{
		{Response: llm.Response{
			Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "我先读文件"}}},
			ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "read_file", Args: json.RawMessage(`{"path":"a.txt"}`)}},
			Finish:    llm.FinishToolCalls,
			Usage:     llm.Usage{InputTokens: 12, OutputTokens: 4},
		}},
		{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "文件内容是 hello"}}},
			Finish:  llm.FinishStop,
			Usage:   llm.Usage{InputTokens: 20, OutputTokens: 6},
		}},
	}
	model := []llm.ModelInfo{{ID: "replay", ContextWindow: 8192, MaxOutput: 1024}}

	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", map[string]any{"budget": 4096})
	mountSystemPrompt(t, app, map[string]any{"identity": "你是测试助手", "rules": []string{"只读工作区"}})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{"steps": steps, "models": model, "defaultModel": "replay"})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-fs", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "fs-local", map[string]any{"workspace": workspace})
	mountToolText(t, app)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatalf("取 agent 服务失败: %v", err)
	}
	agent, ok := raw.(*agentloop.Agent)
	if !ok {
		t.Fatalf("agent 服务类型不对: %T", raw)
	}

	sess, err := agent.Open(ctx, session.Meta{Title: "e2e"})
	kernaltest.NoErr(t, err)
	res, err := agent.Run(ctx, sess, "读取 a.txt 并总结")
	if err != nil {
		t.Fatalf("跑一轮失败: %v", err)
	}
	if res.Text != "文件内容是 hello" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("结果不对: %+v", res)
	}

	evs, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	want := []string{
		session.TypeTurnStart, session.TypeUserMessage, session.TypeStepStart,
		session.TypeAssistantMessage, session.TypeToolCall, session.TypeToolResult,
		session.TypeStepEnd, session.TypeStepStart, session.TypeAssistantMessage,
		session.TypeStepEnd, session.TypeTurnEnd,
	}
	if len(evs) != len(want) {
		t.Fatalf("事件数 %d,期望 %d", len(evs), len(want))
	}
	for i, typ := range want {
		if evs[i].Type != typ {
			t.Fatalf("第 %d 条事件 %s,期望 %s", i+1, evs[i].Type, typ)
		}
	}

	var toolPayload struct {
		Call   tools.CallInfo `json:"call"`
		Result tools.Result   `json:"result"`
	}
	if err := json.Unmarshal(evs[5].Data, &toolPayload); err != nil {
		t.Fatal(err)
	}
	if toolPayload.Result.Status != tools.StatusOK || len(toolPayload.Result.Content) == 0 || toolPayload.Result.Content[0].Text != "hello" {
		t.Fatalf("工具结果不对: %+v", toolPayload.Result)
	}
}

// 工作区绑定必须从 session.Meta 进入调用 ctx,工具能读到同一绑定。
func TestWorkspaceBindingPropagates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	app := kernaltest.NewApp(t, kernaltest.Options{})

	got := make(chan workspace.Binding, 1)
	capture := contract.Func("capture-workspace", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		return reg.Register(tools.ToolDef{
			Name: "capture",
			Handler: func(ctx context.Context, _ tools.CallInfo) (tools.Result, error) {
				b, _ := workspace.BindingFrom(ctx)
				got <- b
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			},
		})
	}).WithInject("tools")

	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	fiber := kernaltest.Mount(t, app, capture, nil)
	if err := fiber.Ready(ctx); err != nil {
		t.Fatalf("capture 未就绪: %v", err)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{
			{Response: llm.Response{
				Message:   llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "run"}}},
				ToolCalls: []llm.ToolCall{{ID: "c1", Name: "capture"}},
				Finish:    llm.FinishToolCalls,
			}},
			{Response: llm.Response{
				Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "done"}}},
				Finish:  llm.FinishStop,
			}},
		},
		"models":       []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}},
		"defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{Workspace: "beta"})
	kernaltest.NoErr(t, err)
	if _, err := ag.Run(ctx, sess, "start"); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	select {
	case b := <-got:
		if b.Workspace != "beta" || b.SessionID != sess.ID() {
			t.Fatalf("绑定未正确传播: %+v", b)
		}
	default:
		t.Fatalf("工具没有收到绑定")
	}
}

// TestRunImagesRecordsImageBlock 守住带图的一轮:user 消息里既有文字块,
// 也有 image 块(MimeType + base64 Resource),而不是把图片降级成文字。
func TestRunImagesRecordsImageBlock(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-session", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "session-memory", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-prompts", map[string]any{"budget": 4096})
	mountSystemPrompt(t, app, map[string]any{"identity": "你是测试助手"})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-llm", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": []replay.Step{{Response: llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}},
			Finish:  llm.FinishStop,
		}}},
		"models": []llm.ModelInfo{{ID: "replay", ContextWindow: 8192, MaxOutput: 1024}}, "defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "seam-tools", nil)
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})

	runner, err := app.Root().Service("agent.runner")
	kernaltest.NoErr(t, err)
	if _, ok := runner.(seamagent.ImageRunner); !ok {
		t.Fatalf("agent.runner 必须实现 ImageRunner: %T", runner)
	}
	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{})
	kernaltest.NoErr(t, err)
	img := seamagent.Image{MimeType: "image/png", Data: "aGVsbG8="}
	res, err := ag.RunImages(ctx, sess, "看图", []seamagent.Image{img})
	if err != nil {
		t.Fatalf("带图运行失败: %v", err)
	}
	if res.Text != "ok" {
		t.Fatalf("回复不正确: %+v", res)
	}

	events, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	found := false
	for _, ev := range events {
		if ev.Type != session.TypeUserMessage {
			continue
		}
		var msg llm.Message
		if err := json.Unmarshal(ev.Data, &msg); err != nil {
			t.Fatalf("解析 user 消息失败: %v", err)
		}
		found = true
		if len(msg.Content) != 2 {
			t.Fatalf("user 消息应有文字+图片两块: %+v", msg.Content)
		}
		if msg.Content[0].Kind != llm.BlockText || msg.Content[0].Text != "看图" {
			t.Fatalf("文字块不正确: %+v", msg.Content[0])
		}
		if msg.Content[1].Kind != llm.BlockImage || msg.Content[1].MimeType != "image/png" || msg.Content[1].Resource != img.Data {
			t.Fatalf("图片块不正确: %+v", msg.Content[1])
		}
	}
	if !found {
		t.Fatal("会话里没有 user 消息")
	}
}
