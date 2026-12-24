package hostmod_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_jsrt/pluginhost"

	// 贡献者靠组合根空白 import 发现;测试二进制同样经 builtins 拉入。
	_ "github.com/issueye/ada_go_v2/platform/host/builtins"
)

func TestDefaultRegistryHasSamples(t *testing.T) {
	reg := hostmod.DefaultRegistry()
	got := strings.Join(reg.Namespaces(), ",")
	if got != "ask,env,fs,host,jobs,llm,plan,prompt,sched,secrets,session,shell,subagent,tools,workspace" {
		t.Fatalf("内置贡献者应为三批全部宿主模块: %s", got)
	}
	s := reg.Open(pluginhost.Consumer{PluginID: "p"}, []string{"env", "sched"})
	defer func() { _ = s.Close(context.Background()) }()
	out, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "sched", "next",
		[]byte(`{"cron":"0 9 * * *","from":"2026-12-24T00:00:00+08:00"}`))
	if err != nil || !strings.Contains(string(out), "2026-12-24 09:00") {
		t.Fatalf("sched.next 应算出下一次触发: %s %v", out, err)
	}
	if _, err := s.Dispatch(context.Background(), pluginhost.CallInfo{}, "sched", "next",
		[]byte(`{"cron":"bad","from":""}`)); err == nil {
		t.Fatal("非法 cron 应报错")
	}
}

func TestPluginProvidesRegistryService(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	f, err := app.Plugin(hostmod.Plugin(), contract.NewConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := app.Root().Service(hostmod.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	reg, ok := raw.(*pluginhost.Registry)
	if !ok || len(reg.Namespaces()) != 15 {
		t.Fatalf("host.modules 应是预注册样板的注册表: %T", raw)
	}
}

// TestRegistryNamespacesInVocabulary:反转注册的贡献者命名空间
// 必须落在 caps 登记的 host 词表内,新增模块先登记词表。
func TestRegistryNamespacesInVocabulary(t *testing.T) {
	for _, ns := range hostmod.DefaultRegistry().Namespaces() {
		if !caps.ValidHostNamespace(ns) {
			t.Errorf("贡献者命名空间 %q 不在 host 词表内,请先在 platform/caps 登记", ns)
		}
	}
}

// TestRegisterConflict:自注册冲突/非法直接报错,不取决于 init 顺序。
func TestRegisterConflict(t *testing.T) {
	// 用已自注册的 sched 命名空间重复注册,必须报错。
	again := pluginhost.Module{NS: "sched", ShimJS: "export {}",
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) { return nil, nil }}
	if err := hostmod.Register(again); err == nil {
		t.Fatal("重复注册同一命名空间应报错")
	}
	if err := hostmod.Register(nil); err == nil {
		t.Fatal("注册 nil 应报错")
	}
	bad := pluginhost.Module{NS: "Bad NS", ShimJS: "export {}",
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) { return nil, nil }}
	if err := hostmod.Register(bad); err == nil {
		t.Fatal("非法命名空间应报错")
	}
	// 顺序确定性:Contributors 按命名空间排序。
	mods := hostmod.Contributors()
	for i := 1; i < len(mods); i++ {
		if mods[i-1].Namespace() >= mods[i].Namespace() {
			t.Fatalf("Contributors 应按命名空间排序: %s >= %s", mods[i-1].Namespace(), mods[i].Namespace())
		}
	}
}
