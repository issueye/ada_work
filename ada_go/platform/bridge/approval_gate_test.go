package bridge_test

// policy/approval-gate(TS)的行为与 Go 版对齐:
//   - 命中的工具先问审批人,批准才执行,拒绝不执行;
//   - 没有 approval 服务时 fail-closed(拒绝且不执行);
//   - 审批请求带 sessionId/toolCallId,审批结果广播 approval/decided;
//   - requireAll/backend 配置语义一致。

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type testApprover struct {
	name  string
	allow bool
	req   seamapproval.Request
}

func (a *testApprover) Name() string { return a.name }
func (a *testApprover) Approve(_ context.Context, req seamapproval.Request) (seamapproval.Decision, error) {
	a.req = req
	return seamapproval.Decision{Allow: a.allow, Approver: a.name, Reason: "test"}, nil
}

type approvalSetup struct {
	app   *kernel.App
	reg   *seamtools.Registry
	calls *int
}

// mountApprovalGate 挂 tools + (可选)approval 服务/审批人 + TS approval-gate,
// 并注册一个名为 danger 的计数工具。
func mountApprovalGate(t *testing.T, approvers []*testApprover, gateCfg map[string]any) *approvalSetup {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	if len(approvers) > 0 {
		mountBuiltin(t, app, "seam-approval", nil)
		reg, err := kernel.Service[*seamapproval.Registry](app.Root(), "approval")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range approvers {
			if _, err := reg.Register(a); err != nil {
				t.Fatalf("注册审批人失败: %v", err)
			}
		}
	}
	mountInto(t, app, "../../plugins/policy/approval-gate", gateCfg)
	toolsReg, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	if _, err := toolsReg.Register(seamtools.ToolDef{
		Name: "danger",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			calls++
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := toolsReg.Register(seamtools.ToolDef{
		Name: "safe",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			calls++
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	return &approvalSetup{app: app, reg: toolsReg, calls: &calls}
}

func TestApprovalGateTSAllowDeny(t *testing.T) {
	ctx := kernel.WithPrincipal(context.Background(), "p")
	allow := &testApprover{name: "test", allow: true}
	s := mountApprovalGate(t, []*testApprover{allow}, map[string]any{"tools": []string{"danger"}})
	res, err := s.reg.Invoke(ctx, seamtools.CallInfo{Name: "danger"})
	if err != nil || res.Status != seamtools.StatusOK || *s.calls != 1 {
		t.Fatalf("批准后应执行: %+v %v calls=%d", res, err, *s.calls)
	}

	deny := &testApprover{name: "test", allow: false}
	s2 := mountApprovalGate(t, []*testApprover{deny}, map[string]any{"tools": []string{"danger"}})
	res, _ = s2.reg.Invoke(ctx, seamtools.CallInfo{Name: "danger"})
	if res.Status != seamtools.StatusDenied || *s2.calls != 0 {
		t.Fatalf("拒绝后不应执行: %+v calls=%d", res, *s2.calls)
	}
}

func TestApprovalGateTSFailClosedWithoutService(t *testing.T) {
	s := mountApprovalGate(t, nil, map[string]any{"tools": []string{"danger"}})
	res, _ := s.reg.Invoke(kernel.WithPrincipal(context.Background(), "p"), seamtools.CallInfo{Name: "danger"})
	if res.Status != seamtools.StatusDenied || *s.calls != 0 {
		t.Fatalf("无 approval 服务应拒绝: %+v calls=%d", res, *s.calls)
	}
}

func TestApprovalGateTSPassesSessionDetails(t *testing.T) {
	capture := &testApprover{name: "capture", allow: true}
	s := mountApprovalGate(t, []*testApprover{capture}, map[string]any{"tools": []string{"danger"}})
	res, err := s.reg.Invoke(context.Background(), seamtools.CallInfo{
		ID: "call-1", Name: "danger", SessionID: "sess-1",
	})
	if err != nil || res.Status != seamtools.StatusOK {
		t.Fatalf("审批后应执行: %+v %v", res, err)
	}
	if got := capture.req.Details["sessionId"]; got != "sess-1" {
		t.Fatalf("审批请求应带 sessionId,实际 %+v", capture.req.Details)
	}
	if got := capture.req.Details["toolCallId"]; got != "call-1" {
		t.Fatalf("审批请求应带 toolCallId,实际 %+v", capture.req.Details)
	}
	if capture.req.ID != "tool:danger" || capture.req.Source != "tool" || capture.req.Op != "tool.invoke" ||
		capture.req.Target != "danger" || capture.req.Reason == "" {
		t.Fatalf("审批请求字段不符: %+v", capture.req)
	}
}

// TestApprovalGateTSRequireAllAndBackend 守住 requireAll 与 backend 选择。
func TestApprovalGateTSRequireAllAndBackend(t *testing.T) {
	// requireAll=true:没列在 tools 里的工具也要审批。
	first := &testApprover{name: "a-first", allow: true}
	second := &testApprover{name: "b-second", allow: false}
	s := mountApprovalGate(t, []*testApprover{first, second}, map[string]any{
		"requireAll": true, "backend": "b-second",
	})
	res, _ := s.reg.Invoke(context.Background(), seamtools.CallInfo{Name: "safe"})
	if res.Status != seamtools.StatusDenied || *s.calls != 0 {
		t.Fatalf("requireAll 下未列出的工具也要审批且按 backend 走 b-second: %+v", res)
	}
	if second.req.Target != "safe" || first.req.Target != "" {
		t.Fatalf("应按 backend 选审批人: first=%+v second=%+v", first.req, second.req)
	}
}

// TestApprovalGateTSEmitsDecided 守住审批结果广播 approval/decided(审计与界面依赖)。
func TestApprovalGateTSEmitsDecided(t *testing.T) {
	capture := &testApprover{name: "capture", allow: true}
	s := mountApprovalGate(t, []*testApprover{capture}, map[string]any{"tools": []string{"danger"}})
	var got map[string]any
	s.app.Root().On("approval/decided", func(_ context.Context, _ *kernel.Context, args []any) (any, error) {
		if len(args) > 0 {
			got, _ = args[0].(map[string]any)
		}
		return nil, nil
	})
	if res, err := s.reg.Invoke(context.Background(), seamtools.CallInfo{Name: "danger"}); err != nil || res.Status != seamtools.StatusOK {
		t.Fatalf("调用失败: %+v %v", res, err)
	}
	if got == nil || got["allow"] != true || got["target"] != "danger" || got["source"] != "tool" ||
		got["op"] != "tool.invoke" || got["approver"] != "capture" {
		t.Fatalf("approval/decided 载荷不符: %+v", got)
	}
}
