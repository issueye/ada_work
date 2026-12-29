package toolexposure_test

// 暴露裁剪端到端守卫(下沉批D):挂真实 agent-loop 验证三态——
// ①等价:tool-exposure 在场+toolsCompact 开,面=名单+逃生口,
// 与 robot-tool-face 组合时机器人默认面/展开面与下沉前一致;
// ②降级:插件缺失=全暴露(宿主降级登记明示,见 ada_chat);
// ③显式关闭:toolsCompact=false 全暴露不裁剪。
// 另守逃生口不变量:更高优先级插件删掉 tool_exec 后仍补齐。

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

func callStep(id, name, args string) replay.Step {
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

type exposureHarness struct {
	ag    *agentloop.Agent
	app   *kernaltest.App
	faces [][]string
}

// mountExposureAgent 装配最小 agent 与代表工具;exposureCfg 为
// nil 表示不挂 tool-exposure(降级态),withFace 挂 robot-tool-face。
func mountExposureAgent(t *testing.T, steps []replay.Step, exposureCfg map[string]any, withFace bool) *exposureHarness {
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
		{Name: "bot_send"},
		{Name: "plan_set"},
		{Name: "ask_user"},
		{Name: "read_file", ReadOnly: true},
		{Name: "plugin_lookup", ReadOnly: true},
		{Name: "tool_find", ReadOnly: true},
		{Name: "write_file", Tags: []string{tools.TagWrite}},
		{Name: "run_shell"},
		{Name: "tool_exec"},
		{Name: "http_request"},
	}
	for _, def := range defs {
		def.Handler = func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
		}
		if _, err := reg.Register(def); err != nil {
			t.Fatal(err)
		}
	}
	if exposureCfg != nil {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "tool-exposure", exposureCfg)
	}
	if withFace {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "robot-tool-face", nil)
	}
	h := &exposureHarness{app: app}
	app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			names := make([]string, 0, len(req.Tools))
			for _, s := range req.Tools {
				names = append(names, s.Name)
			}
			h.faces = append(h.faces, names)
		}
		return next(input)
	}, contract.WithPriority(1))
	h.ag = kernaltest.Service[*agentloop.Agent](t, app, "agent")
	return h
}

func faceHas(face []string, name string) bool {
	for _, n := range face {
		if n == name {
			return true
		}
	}
	return false
}

func runOnce(t *testing.T, h *exposureHarness, meta session.Meta) []string {
	t.Helper()
	ctx := context.Background()
	sess, err := h.ag.Open(ctx, meta)
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(ctx, sess, "hi"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) == 0 {
		t.Fatal("未捕获请求工具面")
	}
	return h.faces[len(h.faces)-1]
}

var compactCfg = map[string]any{
	"toolsCompact": true,
	// 名单故意不写 tool_find/tool_exec:逃生口靠补齐不变量。
	"toolsExpose": []string{"subagent", "plan_set", "ask_user", "read_file", "write_file", "run_shell"},
}

// TestExposureCompactEquivalent 等价态:裁剪面=名单+逃生口,
// 名单外只读/派发工具(plugin_lookup/bot_send/http_request)不进面。
func TestExposureCompactEquivalent(t *testing.T) {
	h := mountExposureAgent(t, []replay.Step{finalStep("done")}, compactCfg, false)
	face := runOnce(t, h, session.Meta{ExecMode: "agent", Kind: "main"})
	for _, want := range []string{"subagent", "plan_set", "ask_user", "read_file", "write_file", "run_shell", "tool_find", "tool_exec"} {
		if !faceHas(face, want) {
			t.Errorf("裁剪面应含 %s,实际 %v", want, face)
		}
	}
	for _, banned := range []string{"bot_send", "plugin_lookup", "http_request"} {
		if faceHas(face, banned) {
			t.Errorf("裁剪面不应含名单外 %s,实际 %v", banned, face)
		}
	}
}

// TestExposureMissingIsFullExposure 降级态:插件缺失=全暴露,
// 不静默裁剪也不锁死;明示由宿主降级登记承担。
func TestExposureMissingIsFullExposure(t *testing.T) {
	h := mountExposureAgent(t, []replay.Step{finalStep("done")}, nil, false)
	face := runOnce(t, h, session.Meta{ExecMode: "agent", Kind: "main"})
	for _, want := range []string{"bot_send", "plugin_lookup", "http_request", "tool_find", "tool_exec"} {
		if !faceHas(face, want) {
			t.Errorf("缺失降级应全暴露含 %s,实际 %v", want, face)
		}
	}
}

// TestExposureCompactOffIsFullExposure 显式关闭态:插件在场但
// toolsCompact=false,全暴露且不注册裁剪。
func TestExposureCompactOffIsFullExposure(t *testing.T) {
	h := mountExposureAgent(t, []replay.Step{finalStep("done")},
		map[string]any{"toolsCompact": false, "toolsExpose": []string{"read_file"}}, false)
	face := runOnce(t, h, session.Meta{ExecMode: "agent", Kind: "main"})
	if !faceHas(face, "http_request") || !faceHas(face, "bot_send") {
		t.Fatalf("显式关闭应全暴露,实际 %v", face)
	}
}

// TestExposureComposesWithRobotToolFace 同层组合等价:先裁剪
// (205)再收窄(200),机器人默认面不含名单外只读/派发工具,
// declare 展开后是裁剪面全集(含 tool_exec)而非全量面。
func TestExposureComposesWithRobotToolFace(t *testing.T) {
	h := mountExposureAgent(t, []replay.Step{
		callStep("c1", "declare_short_task", `{"reason":"改一行,还剩 1 步","remainingSteps":1}`),
		finalStep("done"),
	}, compactCfg, true)
	ctx := context.Background()
	sess, err := h.ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	if _, err := h.ag.Run(ctx, sess, "改一行"); err != nil {
		t.Fatal(err)
	}
	if len(h.faces) != 2 {
		t.Fatalf("应捕获 2 步请求面,实际 %v", h.faces)
	}
	def, expanded := h.faces[0], h.faces[1]
	if len(def) == 0 || def[0] != "declare_short_task" {
		t.Fatalf("默认面首位应为 declare_short_task,实际 %v", def)
	}
	for _, want := range []string{"subagent", "plan_set", "ask_user", "read_file", "tool_find"} {
		if !faceHas(def, want) {
			t.Errorf("机器人默认面应含 %s,实际 %v", want, def)
		}
	}
	for _, banned := range []string{"write_file", "run_shell", "tool_exec", "bot_send", "plugin_lookup", "http_request"} {
		if faceHas(def, banned) {
			t.Errorf("机器人默认面不应含 %s,实际 %v", banned, def)
		}
	}
	for _, want := range []string{"write_file", "run_shell", "tool_exec"} {
		if !faceHas(expanded, want) {
			t.Errorf("展开面应含裁剪面内 %s,实际 %v", want, expanded)
		}
	}
	for _, banned := range []string{"bot_send", "plugin_lookup", "http_request"} {
		if faceHas(expanded, banned) {
			t.Errorf("展开面是裁剪面全集,不应含名单外 %s,实际 %v", banned, expanded)
		}
	}
}

// TestExposureEscapeHatchSurvivesUpstreamDelete 逃生口不变量
// 端到端:更高优先级(300)插件把 tool_find/tool_exec 从请求
// 删掉,tool-exposure(205)仍补齐,隐藏工具入口不锁死。
func TestExposureEscapeHatchSurvivesUpstreamDelete(t *testing.T) {
	h := mountExposureAgent(t, []replay.Step{finalStep("done")}, compactCfg, false)
	h.app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			kept := req.Tools[:0]
			for _, s := range req.Tools {
				if s.Name != "tool_find" && s.Name != "tool_exec" {
					kept = append(kept, s)
				}
			}
			req.Tools = kept
		}
		return next(input)
	}, contract.WithPriority(300))
	face := runOnce(t, h, session.Meta{ExecMode: "agent", Kind: "main"})
	if !faceHas(face, "tool_find") || !faceHas(face, "tool_exec") {
		t.Fatalf("逃生口被上游删除后应补齐,实际 %v", face)
	}
}
