package agentloop_test

// 身份守卫(下沉批0):llm/request waterfall 插件改写
// SessionID/TurnID/StepID/Metadata 不生效,provider 看到的
// 仍是宿主组装的坐标;未知模型窗口报 0 不伪造 8192。

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

type captureProvider struct {
	got    llm.Request
	models []llm.ModelInfo
}

func (p *captureProvider) Name() string { return "aaa-capture" }
func (p *captureProvider) Version() int { return 1 }
func (p *captureProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return p.models, nil
}
func (p *captureProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.got = req
	return llm.Response{Message: llm.Message{Role: llm.RoleAssistant,
		Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}}, nil
}
func (p *captureProvider) Stream(ctx context.Context, req llm.Request, _ func(llm.Delta) error) (llm.Response, error) {
	return p.Complete(ctx, req)
}

func TestLLMRequestIdentityRestoredAndUnknownWindow(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), id, nil)
	}
	// 模型清单里没有配置的模型:窗口未知(0),不伪造 8192。
	prov := &captureProvider{models: []llm.ModelInfo{{ID: "other", ContextWindow: 4096}}}
	reg := kernaltest.Service[*llm.Registry](t, app, "llm")
	if _, err := reg.Register(prov); err != nil {
		t.Fatal(err)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop",
		map[string]any{"model": "unknown-model"})
	app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		if req, ok := input.(*llm.Request); ok && req != nil {
			req.SessionID = "forged-session"
			req.TurnID = "forged-turn"
			req.StepID = "forged-step"
			req.Metadata = map[string]string{"source": "forged"}
		}
		return next(input)
	})
	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{Kind: "main"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if prov.got.SessionID != sess.ID() || prov.got.TurnID == "forged-turn" ||
		prov.got.StepID == "forged-step" || len(prov.got.Metadata) != 0 {
		t.Fatalf("身份字段应恢复真值,provider 看到 %+v(会话 %s)", prov.got, sess.ID())
	}
	if res.ContextWindow != 0 {
		t.Fatalf("未知模型窗口应为 0(未知),实际 %d", res.ContextWindow)
	}
}
