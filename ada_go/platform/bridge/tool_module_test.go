package bridge

import (
	"testing"

	"github.com/MoeForge/moejs"
)

// TestToolModuleIsCore 守住 ada:tool 的定位:纯函数助手核心模块,
// 零 host 白名单下也保留(与 ada:store 同类),不进 host/caps 词表。
// 函数语义由迁移后的内置插件装配测试覆盖,这里只钉注入面。
func TestToolModuleIsCore(t *testing.T) {
	mod, err := moejs.Compile("ada:tool", toolModuleJS)
	if err != nil {
		t.Fatalf("ada:tool shim 应可编译: %v", err)
	}
	modules := map[string]*moejs.Module{"ada:tool": mod}
	gateHostModules(modules, []string{})
	if _, ok := modules["ada:tool"]; !ok {
		t.Fatal("ada:tool 应在零白名单下保留")
	}
	if ns, known := hostModuleNamespace["ada:tool"]; !known || ns != "" {
		t.Fatalf("ada:tool 应登记为核心模块(空命名空间),得 %q/%v", ns, known)
	}
}
