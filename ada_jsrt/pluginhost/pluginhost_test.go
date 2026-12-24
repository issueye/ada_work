package pluginhost_test

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/pluginhost"
)

type fakeInstance struct {
	consumer pluginhost.Consumer
	disposed *bool
}

func (f *fakeInstance) Call(_ context.Context, call pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	return []byte(`{"consumer":"` + f.consumer.PluginID + `","caller":"` + call.PluginID + `","method":"` + method + `"}`), nil
}
func (f *fakeInstance) Dispose(context.Context) error { *f.disposed = true; return nil }

func fakeModule(ns string, optIn bool, disposed *bool) pluginhost.HostModule {
	return pluginhost.Module{
		NS: ns, OptInNamespace: optIn,
		ShimJS: "export function ping() {}",
		New: func(c pluginhost.Consumer) (pluginhost.Instance, error) {
			return &fakeInstance{consumer: c, disposed: disposed}, nil
		},
	}
}

func TestRegisterConflictAndValidation(t *testing.T) {
	reg := pluginhost.NewRegistry()
	disposed := false
	if err := reg.Register(fakeModule("demo", false, &disposed)); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(fakeModule("demo", false, &disposed)); err == nil || !strings.Contains(err.Error(), "已被注册") {
		t.Fatalf("命名空间冲突应报错: %v", err)
	}
	if err := reg.Register(fakeModule("Bad NS", false, &disposed)); err == nil {
		t.Fatal("非法命名空间应报错")
	}
	if err := reg.Register(nil); err == nil {
		t.Fatal("nil 模块应报错")
	}
	if got := reg.Namespaces(); len(got) != 1 || got[0] != "demo" {
		t.Fatalf("Namespaces 不对: %v", got)
	}
}

func TestDispatchGateAndUnregistered(t *testing.T) {
	reg := pluginhost.NewRegistry()
	disposed := false
	if err := reg.Register(fakeModule("demo", false, &disposed)); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(fakeModule("secret-ish", true, &disposed)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 未注册命名空间:明确报错,不静默。
	s := reg.Open(pluginhost.Consumer{PluginID: "p1"}, nil)
	if _, err := s.Dispatch(ctx, pluginhost.CallInfo{}, "nope", "ping", nil); err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册命名空间应报错: %v", err)
	}
	// nil 白名单(未声明 host):零命名空间,普通与 opt-in 一律被拒,
	// 模块表为空——第三方插件必须显式声明 host 才拿得到宿主能力。
	if _, err := s.Dispatch(ctx, pluginhost.CallInfo{}, "demo", "ping", nil); err == nil || !strings.Contains(err.Error(), "未被清单") {
		t.Fatalf("未声明 host 时普通命名空间也应被拒: %v", err)
	}
	if _, err := s.Dispatch(ctx, pluginhost.CallInfo{}, "secret-ish", "ping", nil); err == nil || !strings.Contains(err.Error(), "未被清单") {
		t.Fatalf("opt-in 命名空间在 nil 白名单下应被拒: %v", err)
	}
	if mods := s.Modules(); len(mods) != 0 {
		t.Fatalf("未声明 host 时模块表应为空: %v", mods)
	}
	_ = s.Close(ctx)

	// 显式声明后实例按消费者建。
	s1 := reg.Open(pluginhost.Consumer{PluginID: "p1"}, []string{"demo"})
	out, err := s1.Dispatch(ctx, pluginhost.CallInfo{}, "demo", "ping", nil)
	if err != nil || !strings.Contains(string(out), `"consumer":"p1"`) {
		t.Fatalf("demo 应可调用且实例按消费者建: %s %v", out, err)
	}
	if _, ok := s1.Modules()["ada:demo"]; !ok {
		t.Fatalf("ada:demo 应在模块表: %v", s1.Modules())
	}
	_ = s1.Close(ctx)

	// 显式列表:只开放列出的;直调 dispatch 也不能绕过。
	s2 := reg.Open(pluginhost.Consumer{PluginID: "p2"}, []string{"secret-ish"})
	if _, err := s2.Dispatch(ctx, pluginhost.CallInfo{}, "demo", "ping", nil); err == nil {
		t.Fatal("未列出的命名空间直调 dispatch 应被拒")
	}
	if _, err := s2.Dispatch(ctx, pluginhost.CallInfo{}, "secret-ish", "ping", nil); err != nil {
		t.Fatalf("列出的 opt-in 命名空间应可用: %v", err)
	}
	_ = s2.Close(ctx)

	// "*" 全部开放;空列表全关。
	s3 := reg.Open(pluginhost.Consumer{PluginID: "p3"}, []string{"*"})
	if _, err := s3.Dispatch(ctx, pluginhost.CallInfo{}, "secret-ish", "ping", nil); err != nil {
		t.Fatalf("* 应放行 opt-in: %v", err)
	}
	_ = s3.Close(ctx)
	s4 := reg.Open(pluginhost.Consumer{PluginID: "p4"}, []string{})
	if len(s4.Modules()) != 0 {
		t.Fatalf("空名单模块表应为空: %v", s4.Modules())
	}
	_ = s4.Close(ctx)
}

func TestSessionCloseDisposesInstances(t *testing.T) {
	reg := pluginhost.NewRegistry()
	disposed := false
	if err := reg.Register(fakeModule("demo", false, &disposed)); err != nil {
		t.Fatal(err)
	}
	s := reg.Open(pluginhost.Consumer{PluginID: "p1"}, []string{"demo"})
	if _, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "demo", "ping", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !disposed {
		t.Fatal("Close 应释放实例")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close 应幂等: %v", err)
	}
	if _, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "demo", "ping", nil); err == nil {
		t.Fatal("关闭后 dispatch 应报错")
	}
}

// env 展开的密钥边界(自 bridge/host_env_internal_test.go 迁入):
// 普通变量可展开,密钥类变量必须直接报错。
func TestExpandEnvRejectsSecrets(t *testing.T) {
	t.Setenv("ADA_TEST_TOKEN", "plain")
	t.Setenv("ADA_LLM_API_KEY", "sk-test")
	t.Setenv("ADA_SECRET_OPENAI", "secret-should-not-leak")

	out, err := pluginhost.ExpandEnv("token=${ADA_TEST_TOKEN}")
	if err != nil || out != "token=plain" {
		t.Fatalf("普通变量应可展开: %q %v", out, err)
	}
	for _, text := range []string{"${ADA_LLM_API_KEY}", "${ADA_SECRET_OPENAI}"} {
		if _, err := pluginhost.ExpandEnv(text); err == nil || !strings.Contains(err.Error(), "密钥类变量") {
			t.Fatalf("%s 应被拒绝: %v", text, err)
		}
	}

	// 经 dispatch 的同一路径:opt-in 门禁 + 方法分发。
	reg := pluginhost.NewRegistry()
	if err := reg.Register(pluginhost.EnvModule()); err != nil {
		t.Fatal(err)
	}
	denied := reg.Open(pluginhost.Consumer{PluginID: "p"}, nil)
	if _, err := denied.Dispatch(context.Background(), pluginhost.CallInfo{}, "env", "expand", []byte(`{"text":"x"}`)); err == nil {
		t.Fatal("未声明 host 时 env 应被 opt-in 门禁拒绝")
	}
	allowed := reg.Open(pluginhost.Consumer{PluginID: "p"}, []string{"env"})
	out2, err := allowed.Dispatch(context.Background(), pluginhost.CallInfo{}, "env", "expand", []byte(`{"text":"${ADA_TEST_TOKEN}"}`))
	if err != nil || string(out2) != `{"value":"plain"}` {
		t.Fatalf("声明 env 后应可展开: %s %v", out2, err)
	}
}

// TestAvailableAndServicesLookup 守住第二批定版:shim 收集按服务可用性
// 裁剪(快照),dispatch 时 pluginhost.CallInfo.Services 动态查服务。
func TestAvailableAndServicesLookup(t *testing.T) {
	reg := pluginhost.NewRegistry()
	err := reg.Register(pluginhost.Module{
		NS:     "demo",
		ShimJS: "export const x = 1",
		AvailableWhen: func(lookup pluginhost.ServiceLookup) bool {
			_, ok := lookup("demo-svc")
			return ok
		},
		PermissionsWhen: func(_ context.Context, lookup pluginhost.ServiceLookup) *pluginhost.Permissions {
			if _, ok := lookup("demo-svc"); !ok {
				return nil
			}
			return &pluginhost.Permissions{Root: "/r", Mount: "/workspace", Write: true}
		},
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(func(_ context.Context, call pluginhost.CallInfo, _ string, _ []byte) ([]byte, error) {
				if call.Services == nil {
					return nil, errNoLookup
				}
				v, ok := call.Services("demo-svc")
				if !ok {
					return nil, errNoLookup
				}
				return []byte(v.(string)), nil
			}), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	services := map[string]any{}
	lookup := func(name string) (any, bool) { v, ok := services[name]; return v, ok }

	// 服务缺席:模块不进模块表,权限不开放,dispatch 报错。
	s := reg.OpenWithLookup(pluginhost.Consumer{PluginID: "p"}, []string{"demo"}, lookup)
	if _, ok := s.Modules()["ada:demo"]; ok {
		t.Fatal("服务缺席时模块不应进入模块表")
	}
	if s.Permissions(context.Background()) != nil {
		t.Fatal("服务缺席时不应开放文件权限")
	}
	if _, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "demo", "get", nil); err == nil {
		t.Fatal("服务缺席时 dispatch 应报错")
	}
	_ = s.Close(context.Background())

	// 服务后装:新会话的模块表完整,dispatch 动态拿到服务。
	services["demo-svc"] = "v1"
	s = reg.OpenWithLookup(pluginhost.Consumer{PluginID: "p"}, []string{"demo"}, lookup)
	defer func() { _ = s.Close(context.Background()) }()
	if _, ok := s.Modules()["ada:demo"]; !ok {
		t.Fatal("服务在场时模块应进入模块表")
	}
	if perms := s.Permissions(context.Background()); perms == nil || !perms.Write {
		t.Fatalf("服务在场时应开放文件权限: %+v", perms)
	}
	out, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "demo", "get", nil)
	if err != nil || string(out) != "v1" {
		t.Fatalf("dispatch 应动态查到服务: %s %v", out, err)
	}
}

var errNoLookup = errorString("服务缺席")

type errorString string

func (e errorString) Error() string { return string(e) }
