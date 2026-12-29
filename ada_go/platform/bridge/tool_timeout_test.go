package bridge_test

// policy/tool-timeout(TS)的行为与 Go 版对齐:defaultMs 收紧、tools 按工具名覆盖
// (可放宽,<=0 回落到 defaultMs)、都没配时不改原 Timeout。
//
// 同时守住 tools/execute waterfall 的跨语言改写:TS 监听器拿到的是 Execution 的
// JSON 副本,返回的 Timeout 必须被 seam 采用,否则策略会静默失效。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountToolTimeout(t *testing.T, cfg map[string]any) *tools.Registry {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountInto(t, app, "../../plugins/policy/tool-timeout", cfg)
	return kernaltest.Service[*tools.Registry](t, app, "tools")
}

func registerSleeper(t *testing.T, reg *tools.Registry, name string, sleep time.Duration) {
	t.Helper()
	if _, err := reg.Register(tools.ToolDef{
		Name: name,
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			time.Sleep(sleep)
			return tools.Result{Status: tools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatalf("注册工具 %s 失败: %v", name, err)
	}
}

func invokeTool(t *testing.T, reg *tools.Registry, name string) tools.Result {
	t.Helper()
	res, err := reg.Invoke(contract.WithPrincipal(context.Background(), "p"), tools.CallInfo{Name: name})
	if err != nil {
		t.Fatalf("调用工具 %s 失败: %v", name, err)
	}
	return res
}

func TestToolTimeoutTightensDefault(t *testing.T) {
	reg := mountToolTimeout(t, map[string]any{"defaultMs": 20})
	registerSleeper(t, reg, "slow", 80*time.Millisecond)
	if res := invokeTool(t, reg, "slow"); res.Status != tools.StatusTimeout {
		t.Fatalf("应被策略收紧为超时: %+v", res)
	}
}

func TestToolTimeoutPerToolOverride(t *testing.T) {
	reg := mountToolTimeout(t, map[string]any{
		"defaultMs": 20,
		"tools":     map[string]any{"slow": 500, "zero": 0},
	})
	registerSleeper(t, reg, "slow", 80*time.Millisecond)
	registerSleeper(t, reg, "zero", 80*time.Millisecond)
	registerSleeper(t, reg, "other", 80*time.Millisecond)

	// 按工具名放宽到 500ms:80ms 的执行应成功。
	if res := invokeTool(t, reg, "slow"); res.Status != tools.StatusOK {
		t.Fatalf("per-tool 放宽没有生效: %+v", res)
	}
	// per-tool 配 0 与未列出的工具一样回落到 defaultMs=20ms。
	if res := invokeTool(t, reg, "zero"); res.Status != tools.StatusTimeout {
		t.Fatalf("tools 里 <=0 应回落到 defaultMs: %+v", res)
	}
	if res := invokeTool(t, reg, "other"); res.Status != tools.StatusTimeout {
		t.Fatalf("未在 tools 里列出的工具应使用 defaultMs: %+v", res)
	}
}

func TestToolTimeoutUnsetLeavesToolTimeout(t *testing.T) {
	reg := mountToolTimeout(t, map[string]any{})
	if _, err := reg.Register(tools.ToolDef{
		Name:    "quick",
		Timeout: 30 * time.Second,
		Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
			time.Sleep(20 * time.Millisecond)
			return tools.Result{Status: tools.StatusOK}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if res := invokeTool(t, reg, "quick"); res.Status != tools.StatusOK {
		t.Fatalf("未配置 defaultMs 时不应改原 Timeout: %+v", res)
	}
}

// 全局 defaultMs 不压过工具自报预算:run_shell/subagent 声明了
// 长 timeoutMs,defaultMs 无差别收紧会中途截断长命令并误标
// 工具超时阻断后续;按工具名显式覆盖仍可收紧。
func TestToolTimeoutDefaultDoesNotOverrideDeclared(t *testing.T) {
	reg := mountToolTimeout(t, map[string]any{
		"defaultMs": 20,
		"tools":     map[string]any{"declared_tight": 20},
	})
	for _, name := range []string{"declared", "declared_tight"} {
		if _, err := reg.Register(tools.ToolDef{
			Name:    name,
			Timeout: 500 * time.Millisecond,
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				time.Sleep(80 * time.Millisecond)
				return tools.Result{Status: tools.StatusOK}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if res := invokeTool(t, reg, "declared"); res.Status != tools.StatusOK {
		t.Fatalf("defaultMs 不应压过自报预算: %+v", res)
	}
	if res := invokeTool(t, reg, "declared_tight"); res.Status != tools.StatusTimeout {
		t.Fatalf("按工具名显式覆盖应可收紧: %+v", res)
	}
}
