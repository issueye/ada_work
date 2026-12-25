package hostrpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	hostlazy "github.com/issueye/ada_go_v2/platform/host/lazy"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
)

type fakeInvoker struct{ methods []string }

func (f *fakeInvoker) Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	f.methods = append(f.methods, method)
	return json.RawMessage(`{}`), nil
}

// 懒激活触发点契约:hello 与只读查询不挂载懒插件,轮次开始
// (session.prompt / session.inject)前才激活;未认证时不激活。
func TestHelloInvokerLazyEnsureOnPrompt(t *testing.T) {
	mounts := 0
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		id := m.ID
		return contract.Func(id, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
			mounts++
			return nil, nil
		}), nil
	}
	ms := []*plugin.Manifest{
		{ID: "core", Version: "0.1.0", Kind: "go"},
		{ID: "lazy-tool", Version: "0.1.0", Kind: "go", Activation: "on-demand"},
	}
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	plan := assemble.Plan(ms)
	if !plan.OK() {
		t.Fatalf("计划应通过: %v", plan.Err())
	}
	_, deferred, err := assemble.UpLazy(app, ms, plan, lookup)
	if err != nil {
		t.Fatalf("UpLazy 失败: %v", err)
	}
	if mounts != 1 {
		t.Fatalf("启动只应挂载 core,实际 %d", mounts)
	}

	inner := &fakeInvoker{}
	inv := &helloInvoker{inner: inner, token: "secret", lazy: hostlazy.New(deferred, nil)}
	ctx := context.Background()

	// 未认证的 prompt 必须先被拒,不能顺带把懒插件挂起来。
	if _, err := inv.Invoke(ctx, seamcontrol.MethodSessionPrompt, nil); err == nil {
		t.Fatalf("未认证 prompt 应被拒绝")
	}
	if mounts != 1 {
		t.Fatalf("未认证不应激活懒插件,实际挂载 %d", mounts)
	}

	// hello 与只读查询不激活。
	if _, err := inv.Invoke(ctx, seamcontrol.MethodHello, json.RawMessage(`{"token":"secret"}`)); err != nil {
		t.Fatalf("hello 失败: %v", err)
	}
	if _, err := inv.Invoke(ctx, seamcontrol.MethodSessionList, nil); err != nil {
		t.Fatalf("session.list 失败: %v", err)
	}
	if mounts != 1 {
		t.Fatalf("hello/只读查询不应激活懒插件,实际挂载 %d", mounts)
	}

	// 轮次开始前激活;重复 prompt 幂等。
	if _, err := inv.Invoke(ctx, seamcontrol.MethodSessionPrompt, nil); err != nil {
		t.Fatalf("session.prompt 失败: %v", err)
	}
	if mounts != 2 {
		t.Fatalf("prompt 前应激活懒插件,实际挂载 %d", mounts)
	}
	if _, err := inv.Invoke(ctx, seamcontrol.MethodSessionInject, nil); err != nil {
		t.Fatalf("session.inject 失败: %v", err)
	}
	if mounts != 2 {
		t.Fatalf("重复激活应幂等,实际挂载 %d", mounts)
	}
}
