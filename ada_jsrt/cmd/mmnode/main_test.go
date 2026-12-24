package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/mmnode"
)

// writeTree 落一组源文件,返回根目录。
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("建目录失败: %v", err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatalf("写 %s 失败: %v", name, err)
		}
	}
	return root
}

// TestRunStreamSplit 守住 console 的分流:log → stdout,error → stderr。
//
// 这是 CLI 与库的分界:库只给 stream 标记,真正的落点由 CLI 决定。
func TestRunStreamSplit(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
export function main(): number {
  console.log("到 out");
  console.error("到 err");
  return 0;
}
`,
	})
	var stdout, stderr bytes.Buffer
	code := run("run", []string{"script.ts", "--root", root}, &stdout, &stderr)
	if code != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "到 out") {
		t.Fatalf("console.log 应走 stdout: %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "到 err") {
		t.Fatalf("console.error 不该进 stdout: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "到 err") {
		t.Fatalf("console.error 应走 stderr: %q", stderr.String())
	}
}

// TestRunExitCodePropagates 守住脚本的退出码原样上抛。
func TestRunExitCodePropagates(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "export function main(): number { return 7 }\n",
	})
	var stdout, stderr bytes.Buffer
	if code := run("run", []string{"script.ts", "--root", root}, &stdout, &stderr); code != 7 {
		t.Fatalf("退出码应为 7,实际 %d", code)
	}
}

// TestRunScriptArgsAfterDoubleDash 守住 `--` 之后的参数原样交给脚本。
func TestRunScriptArgsAfterDoubleDash(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
export function main(_ctx: unknown, argv: string[]): number {
  console.log(argv.join("|"));
  return argv.length === 3 ? 0 : 4;
}
`,
	})
	var stdout, stderr bytes.Buffer
	code := run("run", []string{"script.ts", "--root", root, "--", "-v", "x", "--root"}, &stdout, &stderr)
	if code != mmnode.ExitOK {
		t.Fatalf("退出码应为 0(脚本应收到 3 个参数),实际 %d(stdout=%s)", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "-v|x|--root") {
		t.Fatalf("脚本参数被吞了: %q", stdout.String())
	}
}

// TestRunFlagsBeforeScript 守住「位置参数与 flag 混排」:脚本在 flag 之后也要能解析。
func TestRunFlagsBeforeScript(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "export function main(): number { return 0 }\n",
	})
	var stdout, stderr bytes.Buffer
	if code := run("run", []string{"--root", root, "-v", "script.ts"}, &stdout, &stderr); code != mmnode.ExitOK {
		t.Fatalf("flag 在前时应成功,实际 %d(%s)", code, stderr.String())
	}
}

// TestUsageErrors 守住用法错误的退出码是 2(与编译/运行错误区分)。
func TestUsageErrors(t *testing.T) {
	cases := map[string][]string{
		"缺脚本":     {"--root", "."},
		"多余参数":    {"a.ts", "b.ts"},
		"未知 flag": {"--nope"},
	}
	for name, argv := range cases {
		var stdout, stderr bytes.Buffer
		if code := run("run", argv, &stdout, &stderr); code != mmnode.ExitUsage {
			t.Fatalf("%s 应返回 2,实际 %d", name, code)
		}
		if !strings.Contains(stderr.String(), "用法") {
			t.Fatalf("%s 应打印用法: %q", name, stderr.String())
		}
	}
}

// TestReadOnlyFlag 守住 --read-only 真的把写入关掉(EROFS 而不是静默成功)。
func TestReadOnlyFlag(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
import { writeFileSync } from "node:fs";
export function main(): number {
  try { writeFileSync("/workspace/out.txt", "x"); return 1 }
  catch (e: any) { console.log("code=" + (e && e.code)); return e && e.code === "EROFS" ? 0 : 2 }
}
`,
	})
	var stdout, stderr bytes.Buffer
	code := run("run", []string{"script.ts", "--root", root, "--read-only"}, &stdout, &stderr)
	if code != mmnode.ExitOK {
		t.Fatalf("只读下应返回 EROFS 且退出码 0,实际 %d(%s%s)", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, "out.txt")); err == nil {
		t.Fatal("只读工作区不该写出文件")
	}
}

// TestCheckReportsModules 守住 check 只编译不执行,并列出模块。
func TestCheckReportsModules(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts":   "import \"./lib/util\";\nexport function main(): number { throw new Error(\"不该被执行\") }\n",
		"lib/util.ts": "export const n = 1\n",
	})
	var stdout, stderr bytes.Buffer
	if code := run("check", []string{"script.ts", "--root", root}, &stdout, &stderr); code != mmnode.ExitOK {
		t.Fatalf("check 应成功,实际 %d(%s)", code, stderr.String())
	}
	for _, want := range []string{"script.ts", "lib/util.ts", "__mmnode_entry.ts", "__mmnode_globals.ts"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("check 输出缺少 %s:\n%s", want, stdout.String())
		}
	}
}

// TestListToolsAndServices 守住 P3 的 `--list-tools/--list-services`:列清单不执行 main。
func TestListToolsAndServices(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `export function apply(ctx: any) {
  ctx.tool({ name: "alpha", summary: "工具" }, () => null)
  ctx.provide("svc/one", { ping() { return "pong" } })
}
export function main(): number { console.log("main-was-called"); return 0 }
`,
	})
	var stdout, stderr bytes.Buffer
	if code := run("run", []string{"script.ts", "--root", root, "--list-tools"}, &stdout, &stderr); code != mmnode.ExitOK {
		t.Fatalf("--list-tools 应成功,实际 %d(%s)", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "alpha") {
		t.Fatalf("应列出工具 alpha:\n%s", out)
	}
	if strings.Contains(out, "main-was-called") {
		t.Fatalf("列清单不该执行 main:\n%s", out)
	}
	var out2, err2 bytes.Buffer
	if code := run("run", []string{"script.ts", "--root", root, "--list-services"}, &out2, &err2); code != mmnode.ExitOK {
		t.Fatalf("--list-services 应成功,实际 %d(%s)", code, err2.String())
	}
	if !strings.Contains(out2.String(), "svc/one") {
		t.Fatalf("应列出服务 svc/one:\n%s", out2.String())
	}
}

// TestCheckFailsOnSpecProblems 守住「规范问题按失败退出」:CI 不该静默放行。
func TestCheckFailsOnSpecProblems(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "const x = (globalThis as any).require(\"y\")\neval(\"1\")\nexport function main(): number { return 0 }\n",
	})
	var stdout, stderr bytes.Buffer
	if code := run("check", []string{"script.ts", "--root", root}, &stdout, &stderr); code != mmnode.ExitFailed {
		t.Fatalf("有规范问题时应失败,实际 %d", code)
	}
	out := stdout.String()
	for _, want := range []string{"规范体检:2 条问题", "[cjs]", "[dynamic]", "script.ts:1", "script.ts:2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("check 输出缺少 %q:\n%s", want, out)
		}
	}
}

// TestBuildWritesArtifactAndManifest 守住产物与清单草稿。
func TestBuildWritesArtifactAndManifest(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "export function apply(ctx: any): void { ctx.log(\"ok\") }\n",
	})
	out := filepath.Join(root, "app.artifact.json")
	manifest := filepath.Join(root, "plugin.json")
	var stdout, stderr bytes.Buffer
	code := run("build", []string{"script.ts", "--root", root, "-o", out, "--manifest-out", manifest, "--id", "demo-plugin"}, &stdout, &stderr)
	if code != mmnode.ExitOK {
		t.Fatalf("build 应成功,实际 %d(%s)", code, stderr.String())
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("产物没写出来: %v", err)
	}
	art, err := compile.ParseArtifact(data)
	if err != nil {
		t.Fatalf("产物不是合法 Artifact: %v", err)
	}
	// --for-plugin:合成入口只透传导出面,不该多出程序专用名字。
	if strings.Contains(art.Files[art.Entry], "__adaInvoke") {
		t.Fatal("合成入口不该包含调用协议内部名")
	}

	mdata, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("清单没写出来: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(mdata, &m); err != nil {
		t.Fatalf("清单不是合法 JSON: %v", err)
	}
	if m["id"] != "demo-plugin" || m["kind"] != "ts" || m["artifact"] != "app.artifact.json" {
		t.Fatalf("清单字段不符: %v", m)
	}
	// mmnode 不该猜这些:猜错会变成 pending 或越权。
	for _, forbidden := range []string{"inject", "caps", "ui", "digest", "entry"} {
		if _, ok := m[forbidden]; ok {
			t.Fatalf("清单里不该出现 %q: %v", forbidden, m)
		}
	}
}

// TestBuildKeepsAuthorFields 守住重跑 build 不覆盖作者写的清单字段。
func TestBuildKeepsAuthorFields(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "export function apply(ctx: any): void {}\n",
		"plugin.json": `{
  "id": "hand-written",
  "name": "作者写的名字",
  "version": "1.2.3",
  "kind": "ts",
  "entry": "script.ts",
  "inject": { "required": ["tools"] }
}`,
	})
	manifest := filepath.Join(root, "plugin.json")
	var stdout, stderr bytes.Buffer
	if code := run("build", []string{"script.ts", "--root", root, "-o", filepath.Join(root, "a.json"), "--manifest-out", manifest, "--id", "ignored"}, &stdout, &stderr); code != mmnode.ExitOK {
		t.Fatalf("build 应成功,实际 %d(%s)", code, stderr.String())
	}
	data, _ := os.ReadFile(manifest)
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	if m["id"] != "hand-written" {
		t.Fatalf("不该覆盖作者的 id: %v", m)
	}
	if m["version"] != "1.2.3" {
		t.Fatalf("不该覆盖作者的 version: %v", m)
	}
	if _, ok := m["inject"]; !ok {
		t.Fatalf("不该丢掉作者的 inject: %v", m)
	}
}

// TestBuildRequiresOutput 守住 build 的必填参数。
func TestBuildRequiresOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run("build", []string{"script.ts"}, &stdout, &stderr); code != mmnode.ExitUsage {
		t.Fatalf("缺 -o 应返回 2,实际 %d", code)
	}
}

// TestParseBytesAndDuration 守住 flag 的单位解析。
func TestParseBytesAndDuration(t *testing.T) {
	bytes := map[string]int64{
		"256MiB": 256 << 20, "256MIB": 256 << 20, "64MB": 64_000_000,
		"1024K": 1 << 20, "1GiB": 1 << 30, "512": 512,
	}
	for in, want := range bytes {
		got, err := parseBytes(in)
		if err != nil || got != want {
			t.Fatalf("parseBytes(%q) = %d,%v;期望 %d", in, got, err, want)
		}
	}
	if _, err := parseBytes("abc"); err == nil {
		t.Fatal("非法大小应报错")
	}

	if d, err := parseDuration("500"); err != nil || d.Milliseconds() != 500 {
		t.Fatalf("纯数字应按毫秒: %v %v", d, err)
	}
	if d, err := parseDuration("2s"); err != nil || d.Seconds() != 2 {
		t.Fatalf("带单位应走 ParseDuration: %v %v", d, err)
	}
}

// TestConfigFromFileAndInline 守住 --config 的两种形态。
func TestConfigFromFileAndInline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.json")
	if err := os.WriteFile(path, []byte(`{"from":"file"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig("@" + path)
	if err != nil || cfg["from"] != "file" {
		t.Fatalf("从文件读配置失败: %v %v", cfg, err)
	}
	cfg, err = loadConfig(`{"from":"inline"}`)
	if err != nil || cfg["from"] != "inline" {
		t.Fatalf("从内联读配置失败: %v %v", cfg, err)
	}
	if _, err := loadConfig("[]"); err == nil {
		t.Fatal("非对象应报错")
	}
}

// TestRunCPUBudgetFlag 守住 --cpu-budget:死循环退出码 125 且 stderr 明示,
// --cpu-budget 0 是显式不限(长计算能跑完),负值是用法错误。
func TestRunCPUBudgetFlag(t *testing.T) {
	root := writeTree(t, map[string]string{
		"spin.ts": "export function main(): void { let x = 0; for (;;) { x++; } }\n",
		"work.ts": `
export function main(): number {
  let x = 0;
  const until = Date.now() + 400;
  while (Date.now() < until) { x++; }
  return x > 0 ? 0 : 1;
}
`,
	})
	var stdout, stderr bytes.Buffer
	code := run("run", []string{"spin.ts", "--root", root, "--cpu-budget", "200ms"}, &stdout, &stderr)
	if code != mmnode.ExitCPUBudget {
		t.Fatalf("死循环退出码应为 %d,实际 %d(stderr=%s)", mmnode.ExitCPUBudget, code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "CPU 预算超限") {
		t.Fatalf("stderr 应明示 CPU 超限: %q", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run("run", []string{"work.ts", "--root", root, "--cpu-budget", "0"}, &stdout, &stderr); code != mmnode.ExitOK {
		t.Fatalf("--cpu-budget 0 应不限,退出码应为 0,实际 %d(stderr=%s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run("run", []string{"work.ts", "--root", root, "--cpu-budget", "-5s"}, &stdout, &stderr); code != mmnode.ExitUsage {
		t.Fatalf("负预算应为用法错误 2,实际 %d", code)
	}
}

// TestAllowHostFlag 守住 --allow-host 整链:给了 env 才能
// import ada:env;不给时失败且提示给出正确开关。
func TestAllowHostFlag(t *testing.T) {
	t.Setenv("MMNODE_CLI_GREETING", "cli-你好")
	root := writeTree(t, map[string]string{
		"script.ts": `
import { expand } from "ada:env";
export function main(): number {
  console.log("expanded:" + expand("${MMNODE_CLI_GREETING}"));
  return 0;
}
`,
	})
	var stdout, stderr bytes.Buffer
	code := run("run", []string{"script.ts", "--root", root, "--allow-host", "env"}, &stdout, &stderr)
	if code != mmnode.ExitOK {
		t.Fatalf("--allow-host env 应能跑,退出码 %d(stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "expanded:cli-你好") {
		t.Fatalf("expand 结果应到 stdout: %q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = run("run", []string{"script.ts", "--root", root}, &stdout, &stderr)
	if code == mmnode.ExitOK {
		t.Fatal("不给 --allow-host 时 import ada:env 应失败")
	}
	if !strings.Contains(stderr.String(), "--allow-host env") {
		t.Fatalf("失败提示应给出 --allow-host env: %q", stderr.String())
	}
}
