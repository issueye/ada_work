package bridge_test

// 清单 host 白名单:未声明的命名空间在装配时被裁掉——ada:* 模块
// 全部反转注册,经 dispatch 门禁拒绝;核心机制(ctx.tool /
// ctx.store / ctx.sessionStore)不受影响。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

type hostGateProbe struct {
	Secrets      string `json:"secrets"`
	FS           string `json:"fs"`
	Ask          string `json:"ask"`
	RPC          string `json:"rpc"`
	Env          string `json:"env"`
	SecretsGet   string `json:"secretsGet"`
	Store        string `json:"store"`
	SessionStore string `json:"sessionStore"`
	Tool         string `json:"tool"`
}

const hostGateProbeSrc = `
type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
  store: any
  sessionStore: any
  provide: (name: string, value: unknown) => void
}
export function apply(ctx: Ctx) {
  const host: any = (globalThis as any).__adaHost
  // 已反转注册的命名空间没有 __adaHost 对象:用 dispatch 是否被白名单
  // 门禁拒绝来探针(服务缺席的报错说明已授权、只是没装 seam)。
  const viaDispatch = (ns: string, method: string, payload: string) => {
    try { host.dispatch(ns, method, payload); return "function" } catch (e: any) {
      return String(e && e.message || e).indexOf("未被清单 host 白名单授权") >= 0 ? "undefined" : "function"
    }
  }
  ctx.provide("hostgate.probe", {
    probe() {
      return JSON.stringify({
        secrets: viaDispatch("secrets", "get", JSON.stringify({ name: "x" })),
        fs: viaDispatch("fs", "read", JSON.stringify({ path: "/workspace/x" })),
        ask: viaDispatch("ask", "notify", JSON.stringify({ title: "t" })),
        rpc: viaDispatch("host", "caps", "{}"),
        env: (() => { try { host.dispatch("env", "expand", JSON.stringify({ text: "x" })); return "function" } catch (_e) { return "undefined" } })(),
        secretsGet: typeof host.secretsGet,
        store: typeof ctx.store,
        sessionStore: typeof ctx.sessionStore,
        tool: typeof ctx.tool,
      })
    },
  })
}`

func mountHostGateProbe(t *testing.T, allow []string) hostGateProbe {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-session", nil)

	opts := bridge.Options{Name: "hostgate-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": hostGateProbeSrc})}
	if allow != nil {
		opts.HostAllow = allow
	}
	p, err := bridge.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("未就绪: %v", err)
	}
	raw, err := app.Root().Service("hostgate.probe")
	if err != nil {
		t.Fatalf("取探针服务失败: %v", err)
	}
	svc, ok := raw.(interface {
		Call(context.Context, string, ...any) (any, error)
	})
	if !ok {
		t.Fatalf("服务类型不对: %T", raw)
	}
	out, err := svc.Call(context.Background(), "probe")
	if err != nil {
		t.Fatalf("调用 probe 失败: %v", err)
	}
	var body []byte
	if s, ok := out.(string); ok {
		body = []byte(s)
	} else {
		body, err = json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
	}
	var got hostGateProbe
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("probe 结果不是对象: %v(%s)", err, body)
	}
	return got
}

func TestHostGateAllowsListedOnly(t *testing.T) {
	got := mountHostGateProbe(t, []string{"fs", "ask"})
	if got.FS != "function" || got.Ask != "function" {
		t.Fatalf("列出的命名空间应可用: %+v", got)
	}
	if got.Secrets != "undefined" || got.RPC != "undefined" {
		t.Fatalf("未列出的命名空间应被裁掉: %+v", got)
	}
	if got.Store != "object" || got.SessionStore != "object" || got.Tool != "function" {
		t.Fatalf("核心机制不应被白名单裁掉: %+v", got)
	}
}

// TestHostGateNilDeniesAll:未声明 host(第三方默认)零命名空间,
// 核心机制保留——这是 host 白名单默认收紧的验收点。
func TestHostGateNilDeniesAll(t *testing.T) {
	got := mountHostGateProbe(t, nil)
	for name, value := range map[string]string{
		"fs": got.FS, "ask": got.Ask, "rpc": got.RPC, "secrets": got.Secrets, "env": got.Env,
	} {
		if value != "undefined" {
			t.Fatalf("未声明 host 时 %s 应被裁掉(零命名空间): %+v", name, got)
		}
	}
	if got.Store != "object" || got.Tool != "function" {
		t.Fatalf("核心机制应保留: %+v", got)
	}
}

// TestHostGateLegacyListKeepsCompat:内置兼容期旧名单除 env 外全部开放,
// 由 loader 在 trust=builtin 且未声明时显式构造并告警。
func TestHostGateLegacyListKeepsCompat(t *testing.T) {
	got := mountHostGateProbe(t, bridge.LegacyHostNamespaces())
	for name, value := range map[string]string{
		"fs": got.FS, "ask": got.Ask, "rpc": got.RPC, "secrets": got.Secrets,
	} {
		if value == "undefined" {
			t.Fatalf("兼容旧名单下 %s 应开放: %+v", name, got)
		}
	}
	if got.Env != "undefined" {
		t.Fatalf("兼容旧名单不含 env(opt-in),应保持关闭: %+v", got)
	}
}

// TestHostGateEnvIsOptIn 守住新能力默认关闭:显式声明 host:["env"] 才能展开宿主环境变量。
func TestHostGateEnvIsOptIn(t *testing.T) {
	got := mountHostGateProbe(t, []string{"env"})
	if got.Env != "function" {
		t.Fatalf("显式声明 env 后应可用: %+v", got)
	}
	if got.FS != "undefined" || got.Ask != "undefined" || got.Secrets != "undefined" {
		t.Fatalf("只声明 env 时其它命名空间应被裁掉: %+v", got)
	}
}

// TestHostGateRemovesModules:白名单外的 ada:* 模块不进入模块表,静态 import 会失败。
func TestHostGateRemovesModules(t *testing.T) {
	src := `import { get } from "ada:secrets"
export function apply(ctx: any) {
  ctx.provide("hostgate.mod", { probe() { return typeof get } })
}`
	tryMount := func(allow []string) error {
		app := kernaltest.New(kernaltest.Options{})
		t.Cleanup(func() { _ = app.Stop(context.Background()) })
		p, err := bridge.New(bridge.Options{Name: "hostgate-mod", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), HostAllow: allow})
		if err != nil {
			return err
		}
		f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
		if err != nil {
			return err
		}
		return f.Ready(context.Background())
	}
	if err := tryMount([]string{"fs"}); err == nil {
		t.Fatal("未列入 secrets 的插件静态 import ada:secrets 应失败")
	}
	if err := tryMount([]string{"fs", "secrets"}); err != nil {
		t.Fatalf("列入 secrets 后应可导入: %v", err)
	}
	if err := tryMount(nil); err == nil {
		t.Fatal("未声明 host 时静态 import ada:secrets 应失败(零命名空间)")
	}
	if err := tryMount(bridge.LegacyHostNamespaces()); err != nil {
		t.Fatalf("兼容旧名单应可导入: %v", err)
	}
}

// TestHostGateEmptyListDeniesAll:显式空数组表示一个命名空间都不开,但核心机制保留。
func TestHostGateEmptyListDeniesAll(t *testing.T) {
	got := mountHostGateProbe(t, []string{})
	if got.FS != "undefined" || got.Ask != "undefined" || got.Secrets != "undefined" || got.RPC != "undefined" {
		t.Fatalf("空名单应裁掉全部资源命名空间: %+v", got)
	}
	if got.Store != "object" || got.Tool != "function" {
		t.Fatalf("核心机制应保留: %+v", got)
	}
}
