package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCheckPlugin 在临时目录写一个单插件目录并返回路径。
func writeCheckPlugin(t *testing.T, manifest, source string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo-tool")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, dir, manifest)
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const demoManifest = `{"id":"demo-tool","version":"0.1.0","kind":"ts","entry":"plugin.ts","inject":{"required":["tools"]},"host":[]}`
const demoSource = `export function apply(ctx:any){
  ctx.tool({ name: "echo_text", summary: "回显", input: { type: "object", properties: { text: { type: "string" } } } },
    (args:any) => "echo:" + String(args.text ?? ""))
}
`

// 单目录 check:自动拼最小 preset,不再要求手写 preset/disable 名单。
func TestCheckSingleDir(t *testing.T) {
	dir := writeCheckPlugin(t, demoManifest, demoSource)
	code, out, errOut := run("check", dir)
	if code != 0 || !strings.Contains(out, "最小 preset:") || !strings.Contains(out, "seam-tools") ||
		!strings.Contains(out, "结果: 通过") {
		t.Fatalf("单目录 check 应通过:code=%d err=%s out=%s", code, errOut, out)
	}
}

// --smoke:replay 驱动一次工具调用并报告工具结果;
// 工具名写错时列出已注册工具。
func TestCheckSmoke(t *testing.T) {
	dir := writeCheckPlugin(t, demoManifest, demoSource)
	code, out, errOut := run("check", dir, "--smoke", "echo_text", "--args", `{"text":"hi"}`)
	if code != 0 || !strings.Contains(out, "冒烟: OK") || !strings.Contains(out, "echo:hi") {
		t.Fatalf("冒烟应通过:code=%d err=%s out=%s", code, errOut, out)
	}
	code, out, _ = run("check", dir, "--smoke", "nope", "--args", `{}`)
	if code != 1 || !strings.Contains(out, "未注册") || !strings.Contains(out, "echo_text") {
		t.Fatalf("工具名写错应列出已注册工具:code=%d out=%s", code, out)
	}
	code, _, errOut = run("check", dir, "--smoke", "echo_text", "--args", `[1]`)
	if code != 2 || !strings.Contains(errOut, "JSON 对象") {
		t.Fatalf("--args 非对象应为用法错误:code=%d err=%s", code, errOut)
	}
}

// 非法字段与缺声明:报错可操作(合法字段/补哪一段)。
func TestCheckActionableErrors(t *testing.T) {
	bad := writeCheckPlugin(t,
		`{"id":"demo-tool","version":"0.1.0","kind":"ts","entry":"plugin.ts","hosts":["fs"]}`, demoSource)
	code, _, errOut := run("check", bad)
	if code != 1 || !strings.Contains(errOut, "合法字段") {
		t.Fatalf("未知字段应列合法字段:code=%d err=%s", code, errOut)
	}

	noDecl := writeCheckPlugin(t, demoManifest,
		"import { read } from \"ada:fs\"\n"+demoSource)
	code, out, _ := run("check", noDecl)
	if code != 1 || !strings.Contains(out, `"host": ["fs"`) {
		t.Fatalf("host 未声明应指出补哪段:code=%d out=%s", code, out)
	}
}

// --preset 保留:整份组合校验;与 --smoke 同用是用法错误。
func TestCheckPresetKept(t *testing.T) {
	code, out, errOut := run("check", "--preset", "../../../examples/text-ts/text.preset.json")
	if code != 0 || !strings.Contains(out, "结果: 通过") {
		t.Fatalf("preset check 应保留:code=%d err=%s out=%s", code, errOut, out)
	}
	code, _, errOut = run("check", "--preset", "../../../examples/text-ts/text.preset.json",
		"--smoke", "write_file", "--args", `{}`)
	if code != 2 || !strings.Contains(errOut, "--smoke 只用于单插件目录") {
		t.Fatalf("preset+smoke 应为用法错误:code=%d err=%s", code, errOut)
	}
}

// 落点警告(批 F3):插件在扫描层外时 check 仍可通过,但报告必须
// 明示「校验通过≠能被发现」并给出正确落点;在层内则明示会被发现。
func TestCheckPlacementWarning(t *testing.T) {
	ws := t.TempDir()
	misplaced := filepath.Join(ws, "plugins", "demo-tool")
	if err := os.MkdirAll(misplaced, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, misplaced, demoManifest)
	if err := os.WriteFile(filepath.Join(misplaced, "plugin.ts"), []byte(demoSource), 0o644); err != nil {
		t.Fatal(err)
	}
	// 宿主注入了等级目录(机器人进程内形态):精确判定不在层内。
	t.Setenv("ADA_RPC_PLUGIN_DIRS",
		"workspace="+filepath.Join(ws, ".ada", "plugins"))
	code, out, errOut := run("check", misplaced)
	if code != 0 || !strings.Contains(out, "结果: 通过") {
		t.Fatalf("落点警告不应让 check 失败:code=%d err=%s out=%s", code, errOut, out)
	}
	for _, want := range []string{"落点警告", "校验通过≠能被发现",
		filepath.Join(ws, ".ada", "plugins", "demo-tool"), "重启"} {
		if !strings.Contains(out, want) {
			t.Fatalf("落点警告缺少 %q:\n%s", want, out)
		}
	}

	// 搬进项目层后:明示在层内,不再警告。
	placed := filepath.Join(ws, ".ada", "plugins", "demo-tool")
	if err := os.MkdirAll(placed, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, placed, demoManifest)
	if err := os.WriteFile(filepath.Join(placed, "plugin.ts"), []byte(demoSource), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = run("check", placed)
	if code != 0 || !strings.Contains(out, "在项目层扫描目录内") || strings.Contains(out, "落点警告") {
		t.Fatalf("层内应明示会被发现且不警告:code=%d out=%s", code, out)
	}
}

// 无注入时按 cwd 形状推断:在工作区根 plugins/ 下 check 同样警告。
func TestCheckPlacementByCwdShape(t *testing.T) {
	ws := t.TempDir()
	dir := filepath.Join(ws, "plugins", "demo-tool")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, dir, demoManifest)
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(demoSource), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_RPC_PLUGIN_DIRS", "")
	t.Chdir(ws)
	code, out, errOut := run("check", filepath.Join("plugins", "demo-tool"))
	if code != 0 || !strings.Contains(out, "落点警告") ||
		!strings.Contains(out, filepath.Join(ws, ".ada", "plugins", "demo-tool")) {
		t.Fatalf("cwd 形状误放应警告:code=%d err=%s out=%s", code, errOut, out)
	}
}
