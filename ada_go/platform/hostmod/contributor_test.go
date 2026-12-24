package hostmod_test

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_jsrt/pluginhost"
)

type fakeChain struct{}

func TestContributorHelpers(t *testing.T) {
	call := func(_ context.Context, _ pluginhost.CallInfo, _ string, _ []byte) ([]byte, error) {
		return []byte(`{}`), nil
	}
	typed := hostmod.Stateless("demo", "export {}", call,
		hostmod.RequireService[*fakeChain]("demo"))
	if typed.Namespace() != "demo" || typed.Shim() != "export {}" {
		t.Fatalf("Stateless 应保留命名空间与 shim: %+v", typed)
	}
	inst, err := typed.NewInstance(pluginhost.Consumer{PluginID: "p"})
	if err != nil || inst == nil {
		t.Fatalf("Stateless 实例应可构造: %v", err)
	}
	lookup := func(v any, ok bool) pluginhost.ServiceLookup {
		return func(string) (any, bool) { return v, ok }
	}
	if typed.Available(lookup(nil, false)) {
		t.Fatal("服务缺席时 RequireService 应不可用")
	}
	if typed.Available(lookup("wrong-type", true)) {
		t.Fatal("服务类型不符时 RequireService 应不可用")
	}
	if !typed.Available(lookup(&fakeChain{}, true)) {
		t.Fatal("服务在场且类型相符时应可用")
	}
	// T=any 只判在场(ask/fs/workspace 历史语义)。
	presence := hostmod.Stateless("demo2", "export {}", call,
		hostmod.RequireService[any]("demo2"))
	if !presence.Available(lookup("anything", true)) {
		t.Fatal("RequireService[any] 应只判在场")
	}

	info := pluginhost.CallInfo{Services: lookup(&fakeChain{}, true)}
	if got, ok := hostmod.Service[*fakeChain](info, "demo"); !ok || got == nil {
		t.Fatal("Service 应取到类型相符的服务")
	}
	if _, ok := hostmod.Service[*fakeChain](pluginhost.CallInfo{}, "demo"); ok {
		t.Fatal("Services 为 nil 时 Service 应返回 false")
	}
	wrong := pluginhost.CallInfo{Services: lookup(42, true)}
	if _, ok := hostmod.Service[*fakeChain](wrong, "demo"); ok {
		t.Fatal("类型不符时 Service 应返回 false")
	}
}
