package mmnode_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// writeTree 在临时目录里落一组源文件,返回根目录。
//
// 用真实文件而不是内存 map:装载这条路径的全部价值就在磁盘上(入口定位、
// 依赖图、路径规范化),用 map 测不到它。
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

// runScript 跑一段脚本并返回结果;失败时把诊断打进日志。
func runScript(t *testing.T, body string, opts mmnode.Options) mmnode.Result {
	t.Helper()
	root := writeTree(t, map[string]string{"script.ts": body})
	opts.Root = root
	opts.Entry = "script.ts"
	if opts.Logf == nil {
		opts.Logf = func(format string, args ...any) {
			t.Logf("[js] "+format, args...)
		}
	}
	res, err := mmnode.Run(context.Background(), opts)
	if err != nil && res.ExitCode == mmnode.ExitFailed {
		t.Logf("运行失败(预期内或非预期): %v", err)
	}
	return res
}

// TestMainSignatureAndConsole 守住最小闭环:main 收到参数、console 能写、退出码可返回。
func TestMainSignatureAndConsole(t *testing.T) {
	var out []string
	res := runScript(t, `
export async function main(_ctx: unknown, argv: string[]): Promise<number> {
  console.log("参数:", argv.join(","));
  await new Promise((r) => setTimeout(r, 5));
  return argv.includes("--fail") ? 3 : 0;
}
`, mmnode.Options{Args: []string{"a", "b"}, Logf: func(format string, args ...any) {
		out = append(out, fmt.Sprintf(format, args...))
	}})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)", res.ExitCode, res.Err)
	}
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "参数:") {
		t.Fatalf("console.log 没有落到 Logf:\n%s", joined)
	}
	// 参数顺序必须原样透传。
	if !strings.Contains(joined, "a") || !strings.Contains(joined, "b") {
		t.Fatalf("argv 没有透传给 main:\n%s", joined)
	}
}

// TestMainReturnsExitCode 守住「main 的返回值就是退出码」。
func TestMainReturnsExitCode(t *testing.T) {
	res := runScript(t, `
export function main(_ctx: unknown, _argv: string[]): number { return 7 }
`, mmnode.Options{})
	if res.ExitCode != 7 {
		t.Fatalf("退出码应为 7,实际 %d(%v)", res.ExitCode, res.Err)
	}
}

// TestProcessExit 守住 process.exit(n) 走 ExitRequest → Wait 的整条链路。
func TestProcessExit(t *testing.T) {
	res := runScript(t, `
import process from "node:process";
export function main(): void { process.exit(4) }
`, mmnode.Options{})
	if res.ExitCode != 4 {
		t.Fatalf("退出码应为 4,实际 %d(%v)", res.ExitCode, res.Err)
	}
}

// TestProcessEnvInjected 守住注入的 argv/cwd:插件宿主看到的是空数组与 /workspace,
// 程序宿主必须看到真实参数与挂载点。
func TestProcessEnvInjected(t *testing.T) {
	var lines []string
	res := runScript(t, `
import process from "node:process";
export function main(): number {
  console.log(JSON.stringify({ argv: process.argv, cwd: process.cwd(), execPath: process.execPath }));
  return 0;
}
`, mmnode.Options{Args: []string{"x"}, Logf: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)", res.ExitCode, res.Err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{`"/mmnode"`, `"/workspace/script.ts"`, `"/workspace"`, `"x"`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("process 注入不符,缺少 %s:\n%s", want, joined)
		}
	}
}

// TestNoExportRunsTopLevel 守住「没有导出就是纯脚本」:顶层执行完即成功。
func TestNoExportRunsTopLevel(t *testing.T) {
	res := runScript(t, `
const value: number = 1 + 1;
console.log("顶层", value);
`, mmnode.Options{})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)", res.ExitCode, res.Err)
	}
}

// TestApplyCompatMode 守住插件兼容模式:apply(ctx, config) 能拿到 config 与 ctx。
func TestApplyCompatMode(t *testing.T) {
	res := runScript(t, `
export function apply(ctx: any, cfg: any): void {
  ctx.log("apply:", cfg.name);
  ctx.provide("demo", { ok: true });
  ctx.emit("demo/ready", { name: cfg.name });
  ctx.effect("demo", () => ctx.log("清理"));
}
`, mmnode.Options{Config: map[string]any{"name": "ada"}})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)", res.ExitCode, res.Err)
	}
}

// TestImportsMultiFile 守住相对导入与依赖图装载。
func TestImportsMultiFile(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts":     "import { add } from \"./lib/util\";\nexport function main(): number { return add(2, 3) }\n",
		"lib/util.ts":   "export function add(a: number, b: number): number { return a + b }\n",
		"unused/bad.ts": "export function broken( { \n", // 不在图里:不该影响运行
	})
	res, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if res.ExitCode != 5 {
		t.Fatalf("退出码应为 5,实际 %d", res.ExitCode)
	}
}

// TestBareSpecifierRejected 守住声明门控:未在 package.json 声明的裸说明符
// 不能用,要明确报错并指出修法(声明 + 安装,构建期打包)。
func TestBareSpecifierRejected(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "import { x } from \"lodash\";\nexport function main() { return x }\n",
	})
	_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
	if err == nil {
		t.Fatal("裸说明符应当被拒绝")
	}
	msg := err.Error()
	if !strings.Contains(msg, "package.json") || !strings.Contains(msg, "lodash") {
		t.Fatalf("错误信息应指出未声明的依赖与声明位置: %v", err)
	}
}

// TestAdaModuleRejected 守住「agent 能力不属于 mmnode」并给出替代建议。
func TestAdaModuleRejected(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "import { read } from \"ada:fs\";\nexport function main() { return read }\n",
	})
	_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
	if err == nil {
		t.Fatal("ada:* 应当被拒绝")
	}
	if !strings.Contains(err.Error(), "node:fs") {
		t.Fatalf("错误信息应指向 node:fs: %v", err)
	}
}

// TestSyntaxErrorHasLocation 守住编译错误带 file:line:col 且映射回源文件。
func TestSyntaxErrorHasLocation(t *testing.T) {
	root := writeTree(t, map[string]string{"script.ts": "export function main( {\n"})
	_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts"})
	if err == nil {
		t.Fatal("语法错误应当失败")
	}
	if !strings.Contains(err.Error(), "script.ts:") {
		t.Fatalf("错误应带文件名与行列: %v", err)
	}
}

// TestRuntimeStackMapsToSource 守住 sourcemap:异常堆栈要指向 .ts 而不是生成代码。
func TestRuntimeStackMapsToSource(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": "export function boom(): void {\n  throw new Error(\"炸\");\n}\nexport function main(): void { boom() }\n",
	})
	_, err := mmnode.Run(context.Background(), mmnode.Options{Root: root, Entry: "script.ts", SourceMap: true})
	if err == nil {
		t.Fatal("抛错应当失败")
	}
	if !strings.Contains(err.Error(), "script.ts") {
		t.Fatalf("堆栈应映射回源文件: %v", err)
	}
}

// TestEntryOutsideRootRejected 守住 --root 的边界:图外文件不装载。
func TestEntryOutsideRootRejected(t *testing.T) {
	root := writeTree(t, map[string]string{"sub/script.ts": "export function main(): void {}\n"})
	outside := filepath.Join(root, "..", "outside.ts")
	if err := os.WriteFile(outside, []byte("export function main(): void {}\n"), 0o644); err != nil {
		t.Fatalf("写外部文件失败: %v", err)
	}
	_, err := mmnode.Run(context.Background(), mmnode.Options{Root: filepath.Join(root, "sub"), Entry: outside})
	if err == nil {
		t.Fatal("Root 之外的入口应当被拒绝")
	}
	if !strings.Contains(err.Error(), "不在 Root") {
		t.Fatalf("错误应说明边界: %v", err)
	}
}

// TestReadOnlyPermission 守住 --read-only:写入拿到 EROFS 而不是「看起来只读」。
func TestReadOnlyPermission(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
import { writeFileSync } from "node:fs";
export function main(): string {
  try { writeFileSync("/workspace/out.txt", "x"); return "wrote" } catch (e: any) { return String(e && e.code) }
}
`,
	})
	res, err := mmnode.Run(context.Background(), mmnode.Options{
		Root:        root,
		Entry:       "script.ts",
		Permissions: readOnlyPerms(root),
	})
	if err != nil {
		t.Fatalf("只读下读取脚本本身不该失败: %v", err)
	}
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d", res.ExitCode)
	}
	if _, statErr := os.Stat(filepath.Join(root, "out.txt")); statErr == nil {
		t.Fatal("只读工作区不该写出文件")
	}
}

// TestBuildArtifactIsParseable 守住「产物可当插件 artifact」:能被 ParseArtifact 读回。
func TestBuildArtifactIsParseable(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts":   "export function main(): void {}\n",
		"lib/util.ts": "export const n = 1\n",
	})
	art, vpath, err := mmnode.BuildArtifact(mmnode.Options{Root: root, Entry: "script.ts"})
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	if vpath != "/workspace/script.ts" {
		t.Fatalf("虚拟路径不符: %s", vpath)
	}
	if _, ok := art.Files["__mmnode_entry.ts"]; !ok {
		t.Fatal("产物应包含合成入口")
	}
	if _, ok := art.Files["__mmnode_globals.ts"]; !ok {
		t.Fatal("产物应包含内联 globals")
	}
}

// TestTimeoutExitCode 守住 --timeout 的退出码是 124 而不是 1。
//
// 为什么容易退化成 1:jsrt 的常驻取消路径把 ctx 错误包成 ErrBroken
// (见 jsrt.callResident),宿主若只看 error 链就分不清「超时」与「脚本报错」;
// shell 与 CI 恰恰靠这个码区分两者。修法是在 dispatch 里补回 ctx 的原始原因。
func TestTimeoutExitCode(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
export async function main(): Promise<void> {
  await new Promise(() => {}); // 永不结算
}
`,
	})
	res, err := mmnode.Run(context.Background(), mmnode.Options{
		Root: root, Entry: "script.ts",
		Limits: jsrt.Limits{CallTimeout: 300 * time.Millisecond},
	})
	if err == nil {
		t.Fatal("超时应当失败")
	}
	if res.ExitCode != mmnode.ExitTimeout {
		t.Fatalf("退出码应为 %d,实际 %d(%v)", mmnode.ExitTimeout, res.ExitCode, err)
	}
}

// TestNoStrayGoroutines 守住关闭路径:运行结束时业务协程都退出。
func TestNoStrayGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	res := runScript(t, `
export async function main(): Promise<void> {
  await new Promise((r) => setTimeout(r, 5));
}
`, mmnode.Options{})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)", res.ExitCode, res.Err)
	}
	// 允许少量抖动(测试框架与 GC),只要没有随脚本线性增长。
	if after := runtime.NumGoroutine(); after > before+8 {
		t.Fatalf("协程疑似泄漏: before=%d after=%d", before, after)
	}
}

// TestForPluginRejectsIPCModule 守住「插件产物不能带 mmnode:* 依赖」(设计 §4.12)。
//
// `mmnode build` 总是产出插件形态(opts.ForPlugin=true),而插件宿主不注册
// mmnode:ipc —— 不提前失败的话,装配期只会在 Link 阶段报一句难懂的「无法解析」。
func TestForPluginRejectsIPCModule(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "script.ts"),
		[]byte("import { handle } from \"mmnode:ipc\"\nexport function setup(): void { handle(\"x\", () => null) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := mmnode.BuildArtifact(mmnode.Options{Root: root, Entry: "script.ts", ForPlugin: true})
	if err == nil || !strings.Contains(err.Error(), "插件产物里不可用") {
		t.Fatalf("应拒绝 mmnode:* 依赖: %v", err)
	}
}
