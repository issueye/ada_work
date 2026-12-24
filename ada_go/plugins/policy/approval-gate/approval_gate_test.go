package approvalgate_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"
	"time"

	approvalgate "github.com/issueye/ada_go_v2/plugins/policy/approval-gate"
	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type approver struct {
	name  string
	allow bool
}

func (a approver) Name() string { return a.name }
func (a approver) Approve(context.Context, seamapproval.Request) (seamapproval.Decision, error) {
	return seamapproval.Decision{Allow: a.allow, Approver: a.name, Reason: "test"}, nil
}

// captureApprover 记录 gate 传给审批人的请求。
type captureApprover struct {
	req seamapproval.Request
}

func (a *captureApprover) Name() string { return "capture" }
func (a *captureApprover) Approve(_ context.Context, req seamapproval.Request) (seamapproval.Decision, error) {
	a.req = req
	return seamapproval.Decision{Allow: true, Approver: a.Name()}, nil
}

func setup(t *testing.T, allow *bool, withApproval bool) (*kernaltest.App, *seamtools.Registry, *int32) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	// 手工挂载顺序:tools → approval → gate,避免测试依赖 preset。
	if _, err := app.Plugin(seamtools.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	if withApproval {
		if _, err := app.Plugin(seamapproval.Plugin(), contract.NewConfig(nil)); err != nil {
			t.Fatal(err)
		}
		reg, err := contract.Service[*seamapproval.Registry](app.Root(), "approval")
		if err != nil {
			t.Fatal(err)
		}
		ok := false
		if allow != nil {
			ok = *allow
		}
		if _, err := reg.Register(approver{name: "test", allow: ok}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Plugin(approvalgate.Plugin(), contract.NewConfig(map[string]any{"tools": []string{"danger"}})); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	var calls int32
	_, err = reg.Register(seamtools.ToolDef{
		Name: "danger",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			calls++
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return app, reg, &calls
}

func TestApprovalGateAllowDeny(t *testing.T) {
	ctx := contract.WithPrincipal(context.Background(), "p")
	allow := true
	app, reg, calls := setup(t, &allow, true)
	defer func() { _ = app.Stop(context.Background()) }()
	res, err := reg.Invoke(ctx, seamtools.CallInfo{Name: "danger"})
	if err != nil || res.Status != seamtools.StatusOK || *calls != 1 {
		t.Fatalf("批准后应执行: %+v %v calls=%d", res, err, *calls)
	}

	deny := false
	app2, reg2, calls2 := setup(t, &deny, true)
	defer func() { _ = app2.Stop(context.Background()) }()
	res, _ = reg2.Invoke(ctx, seamtools.CallInfo{Name: "danger"})
	if res.Status != seamtools.StatusDenied || *calls2 != 0 {
		t.Fatalf("拒绝后不应执行: %+v calls=%d", res, *calls2)
	}
}

func TestApprovalGateFailClosedWithoutService(t *testing.T) {
	app, reg, calls := setup(t, nil, false)
	defer func() { _ = app.Stop(context.Background()) }()
	res, _ := reg.Invoke(contract.WithPrincipal(context.Background(), "p"), seamtools.CallInfo{Name: "danger"})
	if res.Status != seamtools.StatusDenied || *calls != 0 {
		t.Fatalf("无 approval 服务应拒绝: %+v calls=%d", res, *calls)
	}
}

func TestApprovalGatePassesSessionDetails(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	if _, err := app.Plugin(seamtools.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Plugin(seamapproval.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*seamapproval.Registry](app.Root(), "approval")
	if err != nil {
		t.Fatal(err)
	}
	capture := &captureApprover{}
	if _, err := reg.Register(capture); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Plugin(approvalgate.Plugin(), contract.NewConfig(map[string]any{"tools": []string{"danger"}})); err != nil {
		t.Fatal(err)
	}
	toolsReg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := toolsReg.Register(seamtools.ToolDef{
		Name: "danger",
		Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
			return seamtools.Result{Status: seamtools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := toolsReg.Invoke(context.Background(), seamtools.CallInfo{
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
}

// blockingApprover 模拟需要用户回答的慢审批:Approve 一直等到 release。
type blockingApprover struct {
	started chan struct{}
	release chan struct{}
}

func (a *blockingApprover) Name() string { return "blocking" }
func (a *blockingApprover) Approve(ctx context.Context, _ seamapproval.Request) (seamapproval.Decision, error) {
	close(a.started)
	select {
	case <-a.release:
		return seamapproval.Decision{Allow: true, Approver: a.Name()}, nil
	case <-ctx.Done():
		return seamapproval.Decision{Allow: false, Approver: a.Name()}, ctx.Err()
	}
}

// TestApprovalGateDoesNotBlockOtherTools 守住审批等待不阻塞无关工具。gate 是 Go
// handler,每次 waterfall 调用由内核独立 goroutine 执行;审批等人可以很慢。
// 若把 gate 放进单 worker 的 JS waterfall,在途审批会把 safe 的 pre-execute 一起堵到
// 2s 监听超时(ETIMEOUT),所以这里用时间上界守住。
func TestApprovalGateDoesNotBlockOtherTools(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	if _, err := app.Plugin(seamtools.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Plugin(seamapproval.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	areg, err := contract.Service[*seamapproval.Registry](app.Root(), "approval")
	if err != nil {
		t.Fatal(err)
	}
	slow := &blockingApprover{started: make(chan struct{}), release: make(chan struct{})}
	if _, err := areg.Register(slow); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Plugin(approvalgate.Plugin(), contract.NewConfig(map[string]any{
		"tools": []string{"danger"}, "timeoutMs": 5000,
	})); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	ok := seamtools.Result{Status: seamtools.StatusOK}
	if _, err := reg.Register(seamtools.ToolDef{Name: "danger", Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
		return ok, nil
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(seamtools.ToolDef{Name: "safe", Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
		return ok, nil
	}}); err != nil {
		t.Fatal(err)
	}

	done := make(chan seamtools.Result, 1)
	go func() {
		res, _ := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "danger"})
		done <- res
	}()
	select {
	case <-slow.started:
	case <-time.After(time.Second):
		t.Fatal("审批没开始")
	}
	start := time.Now()
	safe, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "safe"})
	if err != nil || safe.Status != seamtools.StatusOK {
		close(slow.release)
		t.Fatalf("在途审批不能阻塞无关工具: %+v %v", safe, err)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		close(slow.release)
		t.Fatalf("无关工具被审批拖慢了 %v", d)
	}
	close(slow.release)
	select {
	case res := <-done:
		if res.Status != seamtools.StatusOK {
			t.Fatalf("批准后 danger 应执行: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("审批释放后 danger 未返回")
	}
}
