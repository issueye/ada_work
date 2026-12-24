package computerguard_test

import (
	"context"
	"errors"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	computerguard "github.com/issueye/ada_go_v2/plugins/policy/computer-guard"
	sandboxnone "github.com/issueye/ada_go_v2/plugins/provider/sandbox-none"
	seamapproval "github.com/issueye/ada_go_v2/plugins/seam/approval"
	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
	seamerr "github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
)

type fakeScreen struct {
	captures int
	monitors int
}

func (f *fakeScreen) Capture(_ context.Context, req seamcomputer.Request) (seamcomputer.Capture, error) {
	f.captures++
	return seamcomputer.Capture{Image: seamcomputer.Image{MimeType: "image/png", Data: []byte("png"), Width: 1, Height: 1}}, nil
}

func (f *fakeScreen) Monitors(context.Context) ([]seamcomputer.Monitor, error) {
	f.monitors++
	return []seamcomputer.Monitor{{Index: 0, Primary: true}}, nil
}

// recorder 是可编程的审批人:记下每个请求,按配置放行、拒绝、报错或拖到超时。
type recorder struct {
	allow bool
	err   error
	block bool
	reqs  []seamapproval.Request
}

func (r *recorder) Name() string { return "recorder" }
func (r *recorder) Approve(ctx context.Context, req seamapproval.Request) (seamapproval.Decision, error) {
	r.reqs = append(r.reqs, req)
	if r.block {
		<-ctx.Done()
		return seamapproval.Decision{}, ctx.Err()
	}
	if r.err != nil {
		return seamapproval.Decision{}, r.err
	}
	return seamapproval.Decision{Allow: r.allow, Reason: "recorder 的决定"}, nil
}

// fakeSession 只提供 id:guard 只用到它。
type fakeSession struct{ id string }

func (s fakeSession) ID() string                                    { return s.id }
func (s fakeSession) Meta() seamsession.Meta                        { return seamsession.Meta{} }
func (s fakeSession) Turn() seamsession.TurnInfo                    { return seamsession.TurnInfo{} }
func (s fakeSession) Project(string) (any, error)                   { return nil, nil }
func (s fakeSession) Append(...seamsession.Event) ([]uint64, error) { return nil, nil }
func (s fakeSession) Events(uint64, int) ([]seamsession.Event, error) {
	return nil, nil
}
func (s fakeSession) Subscribe(uint64) (<-chan seamsession.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (s fakeSession) Fork(uint64) (seamsession.Session, contract.Dispose, error) {
	return nil, nil, errors.New("fakeSession 不支持 Fork")
}
func (s fakeSession) Compact(context.Context, uint64, seamsession.Event) error { return nil }

// setup 装配 guard:有沙箱(给定模式)或没有,有审批人或没有。
func setup(opt computerguard.Options, mode *seamsandbox.Mode, approver seamapproval.Approver) (seamcomputer.Screen, *fakeScreen) {
	inner := &fakeScreen{}
	opt.Inner = inner
	if mode != nil {
		impl, _ := sandboxnone.New(*mode)
		registry := seamsandbox.NewRegistry()
		_, _ = registry.Register("none", impl)
		opt.Sandbox = registry
	}
	if approver != nil {
		registry := seamapproval.NewRegistry()
		_, _ = registry.Register(approver)
		opt.Approval = registry
	}
	return computerguard.New(opt), inner
}

func withSession(id string) context.Context {
	return seamsession.WithSession(context.Background(), fakeSession{id: id})
}

func wantDenied(t *testing.T, err error, source string) {
	t.Helper()
	if !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("应返回 EDENIED,实际 %v", err)
	}
	if !strings.Contains(err.Error(), "[source="+source+"]") {
		t.Fatalf("拒绝来源应是 %s,实际 %v", source, err)
	}
}

// 1. never:不问,直接截。
func TestNever(t *testing.T) {
	screen, inner := setup(computerguard.Options{Mode: computerguard.ApprovalNever}, nil, nil)
	for i := 0; i < 2; i++ {
		if _, err := screen.Capture(context.Background(), seamcomputer.Request{}); err != nil {
			t.Fatalf("never 模式应放行: %v", err)
		}
	}
	if inner.captures != 2 {
		t.Fatalf("应触底 2 次,实际 %d", inner.captures)
	}
}

// 2. danger-full-access 不问;开了 askInDanger 才问。
func TestDangerSkipsApproval(t *testing.T) {
	danger := seamsandbox.ModeDanger
	screen, inner := setup(computerguard.Options{}, &danger, nil)
	if _, err := screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
		t.Fatalf("danger 档没有审批服务也应放行: %v", err)
	}
	if inner.captures != 1 {
		t.Fatalf("应触底 1 次,实际 %d", inner.captures)
	}

	rec := &recorder{allow: true}
	screen, inner = setup(computerguard.Options{AskInDanger: true}, &danger, rec)
	if _, err := screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
		t.Fatalf("askInDanger 下审批允许后应放行: %v", err)
	}
	if len(rec.reqs) != 1 || inner.captures != 1 {
		t.Fatalf("askInDanger 应询问 1 次(实际 %d)并触底 1 次(实际 %d)", len(rec.reqs), inner.captures)
	}
}

// 3. 需要询问而没有审批服务:fail-closed,沙箱有或没有都一样。
func TestNoApprovalFailsClosed(t *testing.T) {
	readOnly := seamsandbox.ModeReadOnly
	for _, mode := range []*seamsandbox.Mode{&readOnly, nil} {
		screen, inner := setup(computerguard.Options{}, mode, nil)
		_, err := screen.Capture(withSession("s1"), seamcomputer.Request{})
		wantDenied(t, err, "approval")
		if inner.captures != 0 {
			t.Fatalf("被拒绝的截屏不应触底")
		}
	}
}

// 4. session:同一会话只问一次,请求里带足定位信息;换会话再问。
func TestSessionAsksOnce(t *testing.T) {
	rec := &recorder{allow: true}
	screen, inner := setup(computerguard.Options{}, nil, rec)
	ctx := seamcomputer.WithCall(withSession("s1"), "call-1", "computer_screenshot")

	if _, err := screen.Capture(ctx, seamcomputer.Request{Monitor: 2}); err != nil {
		t.Fatalf("审批允许后应放行: %v", err)
	}
	if _, err := screen.Capture(seamcomputer.WithCall(withSession("s1"), "call-2", "computer_screenshot"), seamcomputer.Request{}); err != nil {
		t.Fatalf("同会话第二次应直接放行: %v", err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("同会话应只问 1 次,实际 %d", len(rec.reqs))
	}
	req := rec.reqs[0]
	if req.Source != "computer" || req.Op != "computer.capture" {
		t.Fatalf("请求来源/操作 = %s/%s", req.Source, req.Op)
	}
	if req.Target != "显示器 2" || req.Reason == "" {
		t.Fatalf("请求标题/理由 = %q/%q", req.Target, req.Reason)
	}
	if req.Timeout != computerguard.DefaultApprovalTimeout {
		t.Fatalf("请求超时 = %v", req.Timeout)
	}
	if got := req.Details["sessionId"]; got != "s1" {
		t.Fatalf("sessionId = %v", got)
	}
	if got := req.Details["toolCallId"]; got != "call-1" {
		t.Fatalf("toolCallId = %v", got)
	}
	if got := req.Details["toolName"]; got != "computer_screenshot" {
		t.Fatalf("toolName = %v", got)
	}

	// 另一个会话没有授权过,要再问;默认超时落在 DefaultApprovalTimeout。
	if _, err := screen.Capture(withSession("s2"), seamcomputer.Request{}); err != nil {
		t.Fatalf("第二个会话审批允许后应放行: %v", err)
	}
	if len(rec.reqs) != 2 {
		t.Fatalf("第二个会话应再问 1 次,实际共 %d 次", len(rec.reqs))
	}
	if inner.captures != 3 {
		t.Fatalf("应触底 3 次,实际 %d", inner.captures)
	}
}

// 5. always:每次都问;没有会话身份时记不住授权,也每次都问。
func TestAlwaysAndNoSession(t *testing.T) {
	rec := &recorder{allow: true}
	screen, _ := setup(computerguard.Options{Mode: computerguard.ApprovalAlways}, nil, rec)
	ctx := withSession("s1")
	for i := 0; i < 3; i++ {
		if _, err := screen.Capture(ctx, seamcomputer.Request{}); err != nil {
			t.Fatalf("always 第 %d 次: %v", i+1, err)
		}
	}
	if len(rec.reqs) != 3 {
		t.Fatalf("always 应每次都问,实际 %d", len(rec.reqs))
	}

	rec = &recorder{allow: true}
	screen, _ = setup(computerguard.Options{}, nil, rec)
	for i := 0; i < 2; i++ {
		if _, err := screen.Capture(context.Background(), seamcomputer.Request{}); err != nil {
			t.Fatalf("无会话第 %d 次: %v", i+1, err)
		}
	}
	if len(rec.reqs) != 2 {
		t.Fatalf("没有会话身份时不应记住授权,实际问了 %d 次", len(rec.reqs))
	}
}

// 6. 审批人拒绝:不触底,也不记住——下次照常再问。
func TestDenyIsNotRemembered(t *testing.T) {
	rec := &recorder{allow: false}
	screen, inner := setup(computerguard.Options{}, nil, rec)
	ctx := withSession("s1")
	for i := 0; i < 2; i++ {
		_, err := screen.Capture(ctx, seamcomputer.Request{})
		wantDenied(t, err, "approval")
	}
	if len(rec.reqs) != 2 || inner.captures != 0 {
		t.Fatalf("拒绝后应再问(实际 %d 次)且不触底(实际 %d)", len(rec.reqs), inner.captures)
	}
}

// 7. 审批人报错或拖到超时:都按拒绝处理,错误原因带回给模型。
func TestApproverFailureDenies(t *testing.T) {
	rec := &recorder{err: errors.New("审批通道断了")}
	screen, inner := setup(computerguard.Options{}, nil, rec)
	_, err := screen.Capture(withSession("s1"), seamcomputer.Request{})
	wantDenied(t, err, "approval")
	if !strings.Contains(err.Error(), "审批通道断了") || inner.captures != 0 {
		t.Fatalf("应带上游原因并不触底: %v", err)
	}

	rec = &recorder{block: true}
	screen, inner = setup(computerguard.Options{Timeout: 20 * time.Millisecond}, nil, rec)
	_, err = screen.Capture(withSession("s1"), seamcomputer.Request{})
	wantDenied(t, err, "approval")
	if !strings.Contains(err.Error(), "超时") || inner.captures != 0 {
		t.Fatalf("超时应拒绝并说明: %v", err)
	}
	// 超时也不算授权:换一个会问的审批人之前,同会话仍需再问。
	if len(rec.reqs) != 1 {
		t.Fatalf("不应记住失败的授权")
	}
}

// 8. 每次询问都广播 approval/decided,审计与桌面端据此渲染。
func TestEmitsDecided(t *testing.T) {
	var events []map[string]any
	emit := func(_ context.Context, name string, payload any) {
		if name != "approval/decided" {
			t.Errorf("意外的事件 %s", name)
		}
		events = append(events, payload.(map[string]any))
	}
	rec := &recorder{allow: true}
	screen, _ := setup(computerguard.Options{Emit: emit}, nil, rec)
	if _, err := screen.Capture(withSession("s1"), seamcomputer.Request{Region: &seamcomputer.Region{X: 1, Y: 2, Width: 30, Height: 40}}); err != nil {
		t.Fatal(err)
	}
	rec.allow = false
	screen, _ = setup(computerguard.Options{Emit: emit}, nil, rec)
	_, _ = screen.Capture(withSession("s2"), seamcomputer.Request{})
	screen, _ = setup(computerguard.Options{Emit: emit}, nil, nil)
	_, _ = screen.Capture(withSession("s3"), seamcomputer.Request{})

	want := []struct {
		target string
		allow  bool
	}{
		{"显示器 0 的一块区域(30×40)", true},
		{"显示器 0", false},
		{"显示器 0", false},
	}
	if len(events) != len(want) {
		t.Fatalf("应广播 %d 次,实际 %d", len(want), len(events))
	}
	for i, w := range want {
		if events[i]["source"] != "computer" || events[i]["target"] != w.target || events[i]["allow"] != w.allow {
			t.Fatalf("第 %d 次 = %v,期望 source=computer target=%q allow=%v", i+1, events[i], w.target, w.allow)
		}
		if events[i]["reason"] == "" {
			t.Fatalf("第 %d 次缺少 reason", i+1)
		}
	}
	if events[0]["approver"] != "recorder" || events[2]["approver"] != "" {
		t.Fatalf("approver = %v / %v,期望 recorder / 空", events[0]["approver"], events[2]["approver"])
	}
}

// 9. 列显示器不涉及屏幕内容:不需要审批。
func TestMonitorsPassThrough(t *testing.T) {
	screen, inner := setup(computerguard.Options{}, nil, nil)
	mons, err := screen.Monitors(context.Background())
	if err != nil || len(mons) != 1 || inner.monitors != 1 {
		t.Fatalf("Monitors 应透传: %+v %v", mons, err)
	}
}

// 10. 审批卡标题:区域写尺寸,鼠标所在单独说明,索引原样。
func TestDescribeRequest(t *testing.T) {
	cases := []struct {
		req  seamcomputer.Request
		want string
	}{
		{seamcomputer.Request{}, "显示器 0"},
		{seamcomputer.Request{Monitor: seamcomputer.MonitorActive}, "鼠标所在的显示器"},
		{seamcomputer.Request{Monitor: 1}, "显示器 1"},
		{seamcomputer.Request{Monitor: 1, Region: &seamcomputer.Region{X: 9, Y: 9, Width: 640, Height: 480}}, "显示器 1 的一块区域(640×480)"},
	}
	for _, c := range cases {
		rec := &recorder{allow: true}
		screen, _ := setup(computerguard.Options{Mode: computerguard.ApprovalAlways}, nil, rec)
		if _, err := screen.Capture(context.Background(), c.req); err != nil {
			t.Fatalf("%+v: %v", c.req, err)
		}
		if rec.reqs[0].Target != c.want {
			t.Errorf("%+v 标题 = %q,期望 %q", c.req, rec.reqs[0].Target, c.want)
		}
	}
}

// 11. 与内核装配:seam/computer + sandbox + approval + computer-guard。
//
// 内核的装配是异步的:app.Plugin 只做挂载,Apply 的错误要靠 Fiber.Ready 取,
// 所以每次挂载后都等就绪。
func TestPlugin(t *testing.T) {
	type assembled struct {
		screen  seamcomputer.Screen
		applied []int
	}

	// assemble 挂出一条完整的链。approver 为 nil 表示不注册审批人。
	assemble := func(t *testing.T, mode seamsandbox.Mode, cfg map[string]any, approver seamapproval.Approver, withDeps bool) assembled {
		t.Helper()
		app := kernaltest.New(kernaltest.Options{})
		t.Cleanup(func() { _ = app.Stop(context.Background()) })
		mount := func(p contract.Plugin, cfg map[string]any) {
			t.Helper()
			f, err := app.Plugin(p, contract.NewConfig(cfg))
			if err != nil {
				t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := f.Ready(ctx); err != nil {
				t.Fatalf("插件 %s 未就绪: %v", p.Name(), err)
			}
		}
		base := contract.Func("base", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			chain, err := contract.Service[*seamcomputer.Chain](ctx, "computer")
			if err != nil {
				return nil, err
			}
			return chain.Install(&fakeScreen{})
		}).WithInject("computer")

		mount(seamcomputer.Plugin(), nil)
		if withDeps {
			mount(seamsandbox.Plugin(), nil)
			mount(sandboxnone.Plugin(), map[string]any{"mode": string(mode)})
			mount(seamapproval.Plugin(), nil)
			if approver != nil {
				reg, err := contract.Service[*seamapproval.Registry](app.Root(), "approval")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := reg.Register(approver); err != nil {
					t.Fatal(err)
				}
			}
		}
		mount(base, nil)
		mount(computerguard.Plugin(), cfg)

		chain, err := contract.Service[*seamcomputer.Chain](app.Root(), "computer")
		if err != nil {
			t.Fatal(err)
		}
		screen, err := chain.Get()
		if err != nil {
			t.Fatal(err)
		}
		return assembled{screen: screen, applied: chain.Applied()}
	}

	t.Run("默认 session:问一次", func(t *testing.T) {
		rec := &recorder{allow: true}
		got := assemble(t, seamsandbox.ModeReadOnly, nil, rec, true)
		for i := 0; i < 2; i++ {
			if _, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
				t.Fatalf("第 %d 次截屏: %v", i+1, err)
			}
		}
		if len(rec.reqs) != 1 {
			t.Fatalf("应询问 1 次,实际 %d", len(rec.reqs))
		}
		if len(got.applied) != 1 || got.applied[0] != computerguard.Priority {
			t.Fatalf("链上应只有 computer-guard,实际 %v", got.applied)
		}
	})

	t.Run("always:每次都问", func(t *testing.T) {
		rec := &recorder{allow: true}
		got := assemble(t, seamsandbox.ModeReadOnly, map[string]any{"approval": "always"}, rec, true)
		for i := 0; i < 2; i++ {
			if _, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
				t.Fatalf("第 %d 次截屏: %v", i+1, err)
			}
		}
		if len(rec.reqs) != 2 {
			t.Fatalf("应询问 2 次,实际 %d", len(rec.reqs))
		}
	})

	t.Run("danger 档不问,askInDanger 才问", func(t *testing.T) {
		got := assemble(t, seamsandbox.ModeDanger, nil, nil, true)
		if _, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
			t.Fatalf("danger 档应放行: %v", err)
		}
		rec := &recorder{allow: true}
		got = assemble(t, seamsandbox.ModeDanger, map[string]any{"askInDanger": true}, rec, true)
		if _, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{}); err != nil {
			t.Fatalf("askInDanger 审批允许后应放行: %v", err)
		}
		if len(rec.reqs) != 1 {
			t.Fatalf("askInDanger 应询问 1 次,实际 %d", len(rec.reqs))
		}
	})

	t.Run("需要询问而没有审批人:拒绝", func(t *testing.T) {
		got := assemble(t, seamsandbox.ModeReadOnly, nil, nil, true)
		_, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{})
		wantDenied(t, err, "approval")
	})

	t.Run("没有 sandbox 与 approval 服务也能挂载,但截屏被拒", func(t *testing.T) {
		got := assemble(t, "", nil, nil, false)
		_, err := got.screen.Capture(withSession("s1"), seamcomputer.Request{})
		wantDenied(t, err, "approval")
	})

	t.Run("非法 approval 配置:装配失败", func(t *testing.T) {
		app := kernaltest.New(kernaltest.Options{})
		t.Cleanup(func() { _ = app.Stop(context.Background()) })
		if _, err := app.Plugin(seamcomputer.Plugin(), contract.NewConfig(nil)); err != nil {
			t.Fatal(err)
		}
		f, err := app.Plugin(computerguard.Plugin(), contract.NewConfig(map[string]any{"approval": "sometimes"}))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := f.Ready(ctx); err == nil || !strings.Contains(err.Error(), "sometimes") {
			t.Fatalf("非法 approval 应导致装配失败并指出取值,实际 %v", err)
		}
	})
}
