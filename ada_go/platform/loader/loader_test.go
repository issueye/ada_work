package loader_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_jsrt/compile"
)

const tsPlugin = `type Ctx = { log: (m: string) => void }
export function apply(ctx: Ctx): void { ctx.log("loaded") }`

func mountState(t *testing.T, p contract.Plugin) contract.State {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	// 第四批起 TS 插件装配要求 host.modules 在场(bridge 不再兜底)。
	if hf, err := app.Plugin(hostmod.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 host-modules 失败: %v", err)
	} else if err := hf.Ready(context.Background()); err != nil {
		t.Fatalf("host-modules 未就绪: %v", err)
	}
	f := kernaltest.Mount(t, app, p, nil)
	return f.State()
}

// 1. go 插件从宿主注册表取;缺注册必须报明确错误。
func TestGoLookup(t *testing.T) {
	lookup := loader.Lookup(loader.Options{Go: map[string]func() contract.Plugin{
		"g": func() contract.Plugin {
			return contract.Func("g", func(contract.Context, contract.Config) (contract.Dispose, error) { return nil, nil })
		},
	}})

	p, err := lookup(&plugin.Manifest{ID: "g", Kind: "go", Version: "0.1.0"})
	if err != nil || p == nil {
		t.Fatalf("应取到 go 插件: %v", err)
	}
	if got := mountState(t, p); got != contract.Active {
		t.Fatalf("go 插件应 active,实际 %s", got)
	}

	if _, err := lookup(&plugin.Manifest{ID: "missing", Kind: "go", Version: "0.1.0"}); err == nil || !strings.Contains(err.Error(), "注册") {
		t.Fatalf("缺注册应报错,实际 %v", err)
	}
}

// 1.1 纯 UI 插件没有 agent 实现:给出明确错误,而不是「未知 kind」。
func TestUILookupRejected(t *testing.T) {
	lookup := loader.Lookup(loader.Options{})
	if _, err := lookup(&plugin.Manifest{ID: "ui-only", Kind: "ui", Version: "0.1.0"}); err == nil || !strings.Contains(err.Error(), "只有界面") {
		t.Fatalf("kind=ui 应明确拒绝: %v", err)
	}
}

// 1.2 ui/ 是 UI 产物目录,不能进入后端 Artifact 源码集。
func TestCollectSourcesSkipsUI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(tsPlugin), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "ui.manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui", "dep.ts"), []byte("export const x = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := loader.CollectSources(dir)
	kernaltest.NoErr(t, err)
	if len(files) != 1 || files["plugin.ts"] == "" {
		t.Fatalf("ui/ 不应被收集: %v", files)
	}
}

// 2. ts 源码模式:现场扫描 + 编译 + 挂载。
func TestTSSourceLookup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(tsPlugin), 0o644); err != nil {
		t.Fatalf("写源码失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{})
	p, err := lookup(&plugin.Manifest{ID: "ts-a", Kind: "ts", Version: "0.1.0", Entry: "plugin.ts", Dir: dir})
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	if got := mountState(t, p); got != contract.Active {
		t.Fatalf("ts 插件应 active,实际 %s", got)
	}
}

// 3. ts Artifact 模式:优先读编译产物,不重新编译源码。
func TestTSArtifactLookup(t *testing.T) {
	dir := t.TempDir()
	artifact, err := compile.Build("ts-b", "plugin.ts", map[string]string{"plugin.ts": tsPlugin}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	data, err := artifact.JSON()
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.json"), data, 0o644); err != nil {
		t.Fatalf("写 Artifact 失败: %v", err)
	}

	lookup := loader.Lookup(loader.Options{})
	p, err := lookup(&plugin.Manifest{ID: "ts-b", Kind: "ts", Version: "0.1.0", Artifact: "artifact.json", Dir: dir})
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	if got := mountState(t, p); got != contract.Active {
		t.Fatalf("ts 插件应 active,实际 %s", got)
	}
}

// 4. 清单信息不足时给出明确错误。
func TestTSLookupErrors(t *testing.T) {
	lookup := loader.Lookup(loader.Options{})
	if _, err := lookup(&plugin.Manifest{ID: "x", Kind: "ts", Version: "0.1.0", Dir: t.TempDir()}); err == nil {
		t.Fatalf("既无 entry 又无 artifact 应报错")
	}
	if _, err := lookup(&plugin.Manifest{ID: "x", Kind: "ts", Version: "0.1.0", Artifact: "nope.json", Dir: t.TempDir()}); err == nil {
		t.Fatalf("Artifact 不存在应报错")
	}
	if _, err := lookup(&plugin.Manifest{ID: "x", Kind: "wasm", Version: "0.1.0"}); err == nil {
		t.Fatalf("未知 kind 应报错")
	}
}

// 5. 源码扫描:跳过 node_modules 与隐藏目录,只收 TS/JS 源码。
func TestCollectSources(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("建目录失败: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("写文件失败: %v", err)
		}
	}
	write("plugin.ts", tsPlugin)
	write("src/util.ts", `export const v = 1`)
	write("node_modules/dep/index.js", `module.exports = 1`)
	write(".git/hook.ts", `export {}`)
	write("README.md", "# doc")

	files, err := loader.CollectSources(dir)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if _, ok := files["plugin.ts"]; !ok {
		t.Fatalf("应收集 plugin.ts: %v", files)
	}
	if _, ok := files["src/util.ts"]; !ok {
		t.Fatalf("应收集 src/util.ts: %v", files)
	}
	for _, bad := range []string{"node_modules/dep/index.js", ".git/hook.ts", "README.md"} {
		if _, ok := files[bad]; ok {
			t.Fatalf("不应收集 %s", bad)
		}
	}
}

// host 命名空间进可选 inject:服务后装配时插件跟随 epoch 重载,
// 清单只声明 host、没写 inject 也成立(project-board 真机事故)。
func TestTSHostNamespaceOptionalInject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(tsPlugin), 0o644); err != nil {
		t.Fatalf("写源码失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{})
	p, err := lookup(&plugin.Manifest{ID: "ts-host", Kind: "ts", Version: "0.1.0", Entry: "plugin.ts", Dir: dir, Host: []string{"fs", "*"}})
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	optional := strings.Join(p.Inject().Optional, ",")
	if !strings.Contains(optional, "fs") || !strings.Contains(optional, hostmod.ServiceName) || strings.Contains(optional, "*") {
		t.Fatalf("host 命名空间应进可选 inject(不含 *): %s", optional)
	}
}
