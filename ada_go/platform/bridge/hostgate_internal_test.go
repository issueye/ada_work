package bridge

// 白名单完备性:jsrt.Host 的每个导出字段都必须被 hostFieldNamespace 或
// hostAlwaysFields 覆盖,否则新加的宿主能力会默认逃过 host 白名单。

import (
	"reflect"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_jsrt/jsrt"
)

func TestHostGateCoversHostFields(t *testing.T) {
	typ := reflect.TypeOf(jsrt.Host{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		if hostAlwaysFields[f.Name] {
			continue
		}
		if _, ok := hostFieldNamespace[f.Name]; !ok {
			t.Errorf("jsrt.Host.%s 未归类到 host 命名空间白名单(hostgate.go);新增宿主能力必须声明属于哪个命名空间", f.Name)
		}
	}
}

// TestHostVocabularyAligned 守住词表对齐:bridge 字段归类、模块表与
// pluginhost 注册表(贡献者命名空间)用到的命名空间必须与
// platform/caps 登记的 host 词表完全一致——新增命名空间先登记词表,
// 词表里也不能留没有入口的死词。
func TestHostVocabularyAligned(t *testing.T) {
	used := map[string]bool{}
	for _, ns := range hostFieldNamespace {
		used[ns] = true
	}
	for _, ns := range hostModuleNamespace {
		if ns != "" {
			used[ns] = true
		}
	}
	for _, ns := range hostmod.DefaultRegistry().Namespaces() {
		used[ns] = true
	}
	for ns := range used {
		if !caps.ValidHostNamespace(ns) {
			t.Errorf("bridge 用到词表外 host 命名空间 %q,请先在 platform/caps 登记", ns)
		}
	}
	for _, ns := range caps.HostNamespaces() {
		if !used[ns] {
			t.Errorf("host 词表里的 %q 没有入口(死词),请接贡献者/字段或删词", ns)
		}
	}
	// 兼容旧名单 = 词表减 opt-in(env)。
	legacy := LegacyHostNamespaces()
	if len(legacy) != len(caps.HostNamespaces())-1 {
		t.Fatalf("兼容旧名单应为词表减 env,实际 %v", legacy)
	}
	for _, ns := range legacy {
		if ns == "env" {
			t.Fatal("兼容旧名单不应含 env(opt-in)")
		}
	}
}
