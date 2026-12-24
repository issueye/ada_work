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
	// nil 白名单:普通命名空间开放,opt-in 关闭;模块表同步裁剪。
	out, err := s.Dispatch(ctx, pluginhost.CallInfo{}, "demo", "ping", nil)
	if err != nil || !strings.Contains(string(out), `"consumer":"p1"`) {
		t.Fatalf("demo 应可调用且实例按消费者建: %s %v", out, err)
	}
	if _, err := s.Dispatch(ctx, pluginhost.CallInfo{}, "secret-ish", "ping", nil); err == nil || !strings.Contains(err.Error(), "未被清单") {
		t.Fatalf("opt-in 命名空间在 nil 白名单下应被拒: %v", err)
	}
	mods := s.Modules()
	if _, ok := mods["ada:demo"]; !ok {
		t.Fatalf("ada:demo 应在模块表: %v", mods)
	}
	if _, ok := mods["ada:secret-ish"]; ok {
		t.Fatalf("opt-in 模块不应进 nil 白名单的模块表: %v", mods)
	}
	_ = s.Close(ctx)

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
	s := reg.Open(pluginhost.Consumer{PluginID: "p1"}, nil)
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
