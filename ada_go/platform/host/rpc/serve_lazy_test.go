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
	ctx := context.Background()
	// replyFn 现算清单:用 mounts 模拟「激活后工具面变大」,验证 hello
	// 不是 Serve 启动时定死的快照(否则 search_code 等懒工具永远不在
	// 桌面能力清单里)。
	replyFn := func(context.Context) seamcontrol.HelloReply {
		tools := []string{"core_tool"}
		if mounts > 1 {
			tools = append(tools, "lazy_tool")
		}
		return seamcontrol.HelloReply{Server: "ada", Caps: seamcontrol.ServerCaps{Tools: tools}}
	}
	inv := &helloInvoker{inner: inner, replyFn: replyFn, token: "secret", lazy: hostlazy.New(deferred, nil)}
	helloTools := func() []string {
		raw, err := inv.Invoke(ctx, seamcontrol.MethodHello, json.RawMessage(`{"token":"secret"}`))
		if err != nil {
			t.Fatalf("hello 失败: %v", err)
		}
		var reply seamcontrol.HelloReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatalf("hello 回复解析失败: %v", err)
		}
		return reply.Caps.Tools
	}

	// 未认证的 prompt 必须先被拒,不能顺带把懒插件挂起来。
	if _, err := inv.Invoke(ctx, seamcontrol.MethodSessionPrompt, nil); err == nil {
		t.Fatalf("未认证 prompt 应被拒绝")
	}
	if mounts != 1 {
		t.Fatalf("未认证不应激活懒插件,实际挂载 %d", mounts)
	}

	// hello 与只读查询不激活;激活前清单里没有懒工具。
	if tools := helloTools(); len(tools) != 1 || tools[0] != "core_tool" {
		t.Fatalf("激活前 hello 工具清单不符: %v", tools)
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
	// 激活后再 hello,清单现算应包含懒工具(不是启动快照)。
	if tools := helloTools(); len(tools) != 2 || tools[1] != "lazy_tool" {
		t.Fatalf("激活后 hello 应包含懒工具: %v", tools)
	}
}
