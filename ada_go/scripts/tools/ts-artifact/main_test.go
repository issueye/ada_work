package main

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_jsrt/compile"
)

func writeTestPlugin(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "artifact-probe", "name": "artifact probe", "version": "0.1.0",
  "kind": "ts", "entry": "plugin.ts"
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(`import { helper } from "./util"
export function apply(ctx: any): void {
  ctx.provide("artifact.probe", { hello: () => helper() })
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "util.ts"), []byte(`export function helper(): string { return "ok" }`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPrecompileWritesArtifactAndManifest(t *testing.T) {
	dir := t.TempDir()
	writeTestPlugin(t, dir)
	if err := precompile(dir); err != nil {
		t.Fatalf("预编译失败: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "artifact.json"))
	if err != nil {
		t.Fatalf("应写出 artifact.json: %v", err)
	}
	art, err := compile.ParseArtifact(body)
	if err != nil {
		t.Fatalf("artifact.json 应可解析: %v", err)
	}
	if len(art.Files) < 2 {
		t.Fatalf("artifact 应包含编译后的 plugin.ts 与 util.ts: %v", art.Files)
	}
	m, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Artifact != "artifact.json" || m.Entry != "plugin.ts" {
		t.Fatalf("清单应写入 artifact 且保留 entry: %+v", m)
	}

	// loader 应走 artifact 路径(不依赖源码编译)并能挂载运行。
	p, err := loader.Lookup(loader.Options{})(m)
	if err != nil {
		t.Fatalf("加载预编译插件失败: %v", err)
	}
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	// 第四批起 TS 插件装配要求 host.modules 在场(bridge 不再兜底)。
	if _, err := app.Plugin(hostmod.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatal(err)
	}
	f, err := app.Plugin(p, contract.NewConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("预编译插件挂载失败: %v", err)
	}
	if _, err := app.Root().Service("artifact.probe"); err != nil {
		t.Fatalf("插件服务缺失: %v", err)
	}

	// 幂等:再次预编译应跳过并保留原产物。
	if err := precompile(dir); err != nil {
		t.Fatalf("第二次预编译应幂等成功: %v", err)
	}
	again, err := os.ReadFile(filepath.Join(dir, "artifact.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(body) {
		t.Fatal("幂等的第二次预编译不应改写 artifact")
	}
}
