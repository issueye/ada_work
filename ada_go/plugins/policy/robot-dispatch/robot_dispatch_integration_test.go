package robotdispatch_test

// 集成测试：真实挂载 seam 契约 + session-memory + tools + agent-loop + agent-control
// + policy/robot-dispatch，验证宿主经 session.prompt 声明 execMode 后：
//   - Meta 刷新对插件可见（第 1 步模型请求尾部已带快速派发纪律）；
//   - 主轮连跑非子代理工具超步数阈值后，后续步请求尾部带转后台软提醒；
//   - context/injected（来源「转后台」）经 control/update 广播给宿主；
//   - AGENT 会话全程不注入纪律与软提醒。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	controlgo "github.com/issueye/ada_go_v2/plugins/core/agent-control"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	robotdispatch "github.com/issueye/ada_go_v2/plugins/policy/robot-dispatch"
	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// scriptProvider 每个 (sessionID,turnID) 前 4 次请求返回一次 read_file 工具调用，
// 第 5 次返回最终文本结束；记录所有模型请求供断言。
type scriptProvider struct {
	mu    sync.Mutex
	steps map[string]int
	calls []llm.Request
}

func newScriptProvider() *scriptProvider {
	return &scriptProvider{steps: map[string]int{}}
}

func (p *scriptProvider) Name() string { return "script" }
func (p *scriptProvider) Version() int { return 1 }
func (p *scriptProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "script", ContextWindow: 8192}}, nil
}
func (p *scriptProvider) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	return p.Stream(ctx, req, nil)
}
func (p *scriptProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta) error) (llm.Response, error) {
	p.mu.Lock()
	key := req.SessionID + "|" + req.TurnID
	p.steps[key]++
	step := p.steps[key]
	p.calls = append(p.calls, req)
	p.mu.Unlock()
	if step <= 4 {
		return llm.Response{
			Message: llm.Message{Role: llm.RoleAssistant},
			ToolCalls: []llm.ToolCall{
				{ID: string(rune('a' + step)), Name: "read_file", Args: json.RawMessage(`{}`)},
			},
			Finish: llm.FinishToolCalls,
		}, nil
	}
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "已完成"}}},
		Finish:  llm.FinishStop,
	}, nil
}

func (p *scriptProvider) forSession(sessionID string) []llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []llm.Request
	for _, r := range p.calls {
		if r.SessionID == sessionID {
			out = append(out, r)
		}
	}
	return out
}

func userTailContains(req llm.Request, needle string) bool {
	for _, m := range req.Messages {
		if m.Role == llm.RoleUser && strings.Contains(m.Text(), needle) {
			return true
		}
	}
	return false
}

func TestEndToEndAgentControlRobotTurnDispatch(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	kernaltest.MountReady(t, ctx, app, session.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, memory.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, promptsprovider.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, llm.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, tools.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, agentloop.Plugin(), map[string]any{"model": "script"})
	kernaltest.MountReady(t, ctx, app, controlgo.Plugin(), nil)
	kernaltest.MountReady(t, ctx, app, robotdispatch.Plugin(), nil)

	prov := newScriptProvider()
	rawLLM, err := app.Root().Service("llm")
	kernaltest.NoErr(t, err)
	_, err = rawLLM.(*llm.Registry).Register(prov)
	kernaltest.NoErr(t, err)

	rawTools, err := app.Root().Service("tools")
	kernaltest.NoErr(t, err)
	_, err = rawTools.(*tools.Registry).Register(tools.ToolDef{
		Name: "read_file", Summary: "读文件", ReadOnly: true,
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "file body"}}}, nil
		},
	})
	kernaltest.NoErr(t, err)

	type reportItem struct {
		sessionID string
		in        control.ContextInjected
	}
	var repMu sync.Mutex
	var reports []reportItem
	app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if u, ok := control.CoerceUpdate(args[0]); ok && u.Kind == control.UpdateContext {
			var in control.ContextInjected
			if json.Unmarshal(u.Data, &in) == nil {
				repMu.Lock()
				reports = append(reports, reportItem{sessionID: u.SessionID, in: in})
				repMu.Unlock()
			}
		}
		return nil, nil
	})

	rawCtl, err := app.Root().Service(control.ServiceName)
	kernaltest.NoErr(t, err)
	inv := rawCtl.(control.Invoker)

	runTurn := func(mode string) string {
		t.Helper()
		createRaw, err := inv.Invoke(ctx, control.MethodSessionCreate, mustJSON(t, control.CreateRequest{
			Title: "t", ExecMode: mode, Kind: "main",
		}))
		kernaltest.NoErr(t, err)
		var info control.SessionInfo
		kernaltest.NoErr(t, json.Unmarshal(createRaw, &info))
		_, err = inv.Invoke(ctx, control.MethodSessionPrompt, mustJSON(t, control.PromptRequest{
			SessionID: info.ID, Text: "分析并修改代码", ExecMode: mode, Kind: "main", TurnID: "host-turn-1",
		}))
		kernaltest.NoErr(t, err)
		return info.ID
	}

	robotSID := runTurn("robot")
	robotReqs := prov.forSession(robotSID)
	if len(robotReqs) != 5 {
		t.Fatalf("机器人轮应有 5 次模型请求(4 次工具+1 次收尾),实际 %d", len(robotReqs))
	}
	if !userTailContains(robotReqs[0], "【主会话快速派发纪律】") {
		t.Fatal("第 1 次模型请求尾部应已带快速派发纪律(Meta 刷新先于插件读取)")
	}
	// 第 4 次请求前已完成 3 个 read_file,应触发 3 步软提醒;第 5 次前已完成 4 个(未达 6 步),仍保留第 1 档提醒。
	if !userTailContains(robotReqs[3], "【转后台】") || !userTailContains(robotReqs[3], "已跑 3 个非子代理工具") {
		t.Fatalf("第 4 次请求应带 3 步转后台软提醒,尾消息: %+v", robotReqs[3].Messages)
	}
	if !userTailContains(robotReqs[4], "【转后台】") {
		t.Fatal("第 5 次请求应继续保留已触发的软提醒")
	}

	repMu.Lock()
	robotReports := 0
	for _, r := range reports {
		if r.sessionID == robotSID && r.in.Source == "转后台" && strings.Contains(r.in.Text, "已跑 3 个非子代理工具") {
			robotReports++
		}
	}
	repMu.Unlock()
	if robotReports != 1 {
		t.Fatalf("机器人轮应向宿主上报一次来源「转后台」的 context/injected,实际 %d", robotReports)
	}

	// AGENT 会话同样跑 4 个工具:既不注入纪律,也不触发转后台软提醒与上报。
	agentSID := runTurn("agent")
	for i, r := range prov.forSession(agentSID) {
		if userTailContains(r, "主会话快速派发纪律") || userTailContains(r, "【转后台】") {
			t.Fatalf("AGENT 会话第 %d 次请求不应带机器人纪律或转后台提醒", i+1)
		}
	}
	repMu.Lock()
	defer repMu.Unlock()
	for _, r := range reports {
		if r.sessionID == agentSID {
			t.Fatalf("AGENT 会话不应产生转后台 context/injected 上报: %+v", r)
		}
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	kernaltest.NoErr(t, err)
	return b
}
