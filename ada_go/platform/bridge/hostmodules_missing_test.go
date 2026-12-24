package bridge_test

// 第四批:bridge 不再用默认注册表兜底。host.modules 服务缺席
// (preset enable 清单漏了 host-modules)时 TS 插件装配必须明确
// 报错,而不是静默各用一份注册表。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

func TestBridgeWithoutHostModulesFailsExplicitly(t *testing.T) {
	art := buildArtifact(t, map[string]string{
		"plugin.ts": `export function apply(ctx: any) {}`,
	})
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	p, err := bridge.New(bridge.Options{Name: "no-host-modules", Artifact: art})
	if err != nil {
		t.Fatal(err)
	}
	// 故意不用 mountPlugin 助手:这里就是要验证缺席时报错。
	f, err := app.Plugin(p, contract.NewConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	err = f.Ready(context.Background())
	if err == nil {
		t.Fatal("host.modules 缺席时装配应报错,实际成功")
	}
	if !strings.Contains(err.Error(), "host-modules") {
		t.Fatalf("报错应指明要在 preset enable 清单加入 host-modules,实际: %v", err)
	}
}
