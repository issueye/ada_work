package loader_test

// TS 插件的 config.schema.json:kernel 在挂载前校验并补默认值,JS apply 拿到补全后的配置。

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

func writeLoaderFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTSConfigSchemaValidatedAndDefaulted(t *testing.T) {
	dir := t.TempDir()
	writeLoaderFile(t, dir, "plugin.ts", `type Ctx = { log: (m: string) => void }
export function apply(ctx: Ctx, config: any): void { ctx.log("n=" + String(config.n)) }`)
	writeLoaderFile(t, dir, "config.schema.json", `{
  "type": "object",
  "properties": { "n": { "type": "integer", "default": 7 } },
  "additionalProperties": false
}`)

	var logs []string
	lookup := loader.Lookup(loader.Options{Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	manifest := &plugin.Manifest{ID: "cfg-a", Kind: "ts", Version: "0.1.0", Entry: "plugin.ts", Dir: dir}
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("装载失败: %v", err)
	}
	if p.Config() == nil {
		t.Fatal("应从 config.schema.json 读到配置 schema")
	}
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	// 第四批起 TS 插件装配要求 host.modules 在场(bridge 不再兜底)。
	if _, err := app.Plugin(hostmod.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 host-modules 失败: %v", err)
	}
	if _, err := app.Plugin(p, contract.NewConfig(nil)); err != nil {
		t.Fatalf("空配置应被补默认值后挂载成功: %v", err)
	}
	found := false
	for _, line := range logs {
		if strings.Contains(line, "n=7") {
			found = true
		}
	}
	if !found {
		t.Fatalf("JS apply 应收到补全后的默认值 n=7;logs=%v", logs)
	}

	// 类型不符的配置必须在 kernel 挂载阶段拒绝,不能等到 JS 手写校验才失败。
	bad, err := lookup(manifest)
	if err != nil {
		t.Fatal(err)
	}
	app2 := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app2.Stop(context.Background()) }()
	if _, err := app2.Plugin(bad, contract.NewConfig(map[string]any{"n": "oops"})); err == nil {
		t.Fatal("非法配置应被 schema 拒绝")
	} else if !strings.Contains(err.Error(), "配置无效") {
		t.Fatalf("错误应标明配置无效,实际 %v", err)
	}
}

func TestTSConfigSchemaInvalidFailsLoad(t *testing.T) {
	dir := t.TempDir()
	writeLoaderFile(t, dir, "plugin.ts", `export function apply(): void {}`)
	writeLoaderFile(t, dir, "config.schema.json", `{"type":"not-a-type"}`)
	lookup := loader.Lookup(loader.Options{})
	_, err := lookup(&plugin.Manifest{ID: "cfg-b", Kind: "ts", Version: "0.1.0", Entry: "plugin.ts", Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "config.schema.json 无效") {
		t.Fatalf("损坏的 schema 应让装载失败,实际 %v", err)
	}
}
