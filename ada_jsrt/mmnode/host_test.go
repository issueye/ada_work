package mmnode_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// TestMMNodeExecHelperProcess 是 child_process 测试的子进程替身:
// 用测试二进制自身当被执行程序,跨平台且不依赖系统命令。
// 正常跑测试时环境变量未设,直接返回。
func TestMMNodeExecHelperProcess(t *testing.T) {
	if os.Getenv("MMNODE_EXEC_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "echo":
		cwd, _ := os.Getwd()
		fmt.Printf("helper:%s cwd=%s\n", strings.Join(args[1:], " "), cwd)
		os.Exit(0)
	case "fail":
		code, _ := strconv.Atoi(args[1])
		fmt.Fprintln(os.Stderr, "helper 故意失败")
		os.Exit(code)
	}
	os.Exit(2)
}

// childScript 生成调用子进程替身的脚本;program 是测试二进制路径。
func childScript(t *testing.T, body string) string {
	t.Helper()
	prog, err := json.Marshal(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`
import cp from "node:child_process";
const prog = %s;
const helperArgs = (mode: string, ...rest: string[]) => ["-test.run=TestMMNodeExecHelperProcess", "--", mode, ...rest];
%s
`, prog, body)
}

// runCollect 跑脚本并收集 console 输出行。
func runCollect(t *testing.T, root, body string, opts mmnode.Options) (mmnode.Result, string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "script.ts"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var lines []string
	opts.Root = root
	opts.Entry = "script.ts"
	opts.Print = func(_, text string) { lines = append(lines, text) }
	res, _ := mmnode.Run(context.Background(), opts)
	return res, strings.Join(lines, "\n")
}

// TestChildProcessAllowRun 守住 --allow-run 等价配置真的能跑子进程:
// Child.Enabled + Allow 时 execFileSync 拿到 stdout,虚拟 cwd
// (/workspace/sub)翻译到 Root 下的真实目录,非零退出码走
// commandError(err.code)。
func TestChildProcessAllowRun(t *testing.T) {
	t.Setenv("MMNODE_EXEC_HELPER", "1")
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	body := childScript(t, `
export function main(): number {
  const out = cp.execFileSync(prog, helperArgs("echo", "hello"), { cwd: "/workspace/sub" });
  console.log("sync:" + String(out).trim());
  try {
    cp.execFileSync(prog, helperArgs("fail", "3"));
    console.log("fail:没有抛错");
  } catch (e: any) {
    console.log("fail:code=" + String(e.code) + " stderr=" + String(e.stderr).trim());
  }
  return 0;
}
`)
	res, out := runCollect(t, root, body, mmnode.Options{
		Permissions: jsrt.Permissions{Child: jsrt.ChildPermission{
			Enabled: true,
			Allow:   []string{filepath.Base(os.Args[0])},
		}},
	})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)\n输出:\n%s", res.ExitCode, res.Err, out)
	}
	if !strings.Contains(out, "sync:helper:hello") {
		t.Fatalf("execFileSync 应拿到子进程 stdout:\n%s", out)
	}
	// 虚拟 cwd 必须翻译成 Root 下真实目录:子进程的 cwd 是 sub。
	// macOS 临时目录有符号链接,比对尾段即可。
	if !strings.Contains(out, "cwd=") || !strings.Contains(out, string(filepath.Separator)+"sub") {
		t.Fatalf("子进程 cwd 应在 Root/sub 下:\n%s", out)
	}
	if !strings.Contains(out, "fail:code=3") || !strings.Contains(out, "helper 故意失败") {
		t.Fatalf("非零退出码应结构化成 commandError:\n%s", out)
	}
}

// TestChildProcessUnavailableByDefault 守住显式 opt-in:
// 未启用 Child 时 child_process 不可用;启用但程序不在
// Allow 白名单时在调用点被拒,子进程不执行。
func TestChildProcessUnavailableByDefault(t *testing.T) {
	t.Setenv("MMNODE_EXEC_HELPER", "1")
	body := childScript(t, `
export function main(): number {
  try {
    const out = cp.execFileSync(prog, helperArgs("echo", "nope"));
    console.log("ran:" + String(out).trim());
  } catch (e: any) {
    console.log("denied:" + String((e && e.message) || e));
  }
  return 0;
}
`)
	// 未启用:Exec 出口不接,requireHost 直接报不可用。
	res, out := runCollect(t, t.TempDir(), body, mmnode.Options{})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("脚本应自己接住不可用错误: %d(%v)\n%s", res.ExitCode, res.Err, out)
	}
	if strings.Contains(out, "ran:") || !strings.Contains(out, "denied:") || !strings.Contains(out, "不可用") {
		t.Fatalf("未 --allow-run 时 child_process 应不可用:\n%s", out)
	}
	// 启用但白名单不含该程序:jsrt 调用点拒绝。
	res, out = runCollect(t, t.TempDir(), body, mmnode.Options{
		Permissions: jsrt.Permissions{Child: jsrt.ChildPermission{
			Enabled: true,
			Allow:   []string{"git"},
		}},
	})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("脚本应自己接住白名单拒绝: %d(%v)\n%s", res.ExitCode, res.Err, out)
	}
	if strings.Contains(out, "ran:") || !strings.Contains(out, "denied:") {
		t.Fatalf("白名单外的程序应被拒:\n%s", out)
	}
}

// TestHostModulesEnvOptIn 守住 ada:* 显式 opt-in:
// HostModules=["env"] 时 import ada:env 可用且 expand 真的展开。
func TestHostModulesEnvOptIn(t *testing.T) {
	t.Setenv("MMNODE_TEST_GREETING", "你好")
	body := `
import { expand } from "ada:env";
export function main(): number {
  console.log("expanded:" + expand("${MMNODE_TEST_GREETING}-env"));
  return 0;
}
`
	res, out := runCollect(t, t.TempDir(), body, mmnode.Options{HostModules: []string{"env"}})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)\n输出:\n%s", res.ExitCode, res.Err, out)
	}
	if !strings.Contains(out, "expanded:你好-env") {
		t.Fatalf("ada:env expand 应展开宿主环境变量:\n%s", out)
	}
}

// TestHostModulesEnvNotDeclared 守住默认零命名空间:
// 未声明时 import ada:env 在装载期失败,提示给出 --allow-host env。
func TestHostModulesEnvNotDeclared(t *testing.T) {
	body := `
import { expand } from "ada:env";
export function main(): number { console.log(expand("x")); return 0; }
`
	res, _ := runCollect(t, t.TempDir(), body, mmnode.Options{})
	if res.ExitCode == mmnode.ExitOK || res.Err == nil {
		t.Fatalf("未声明时 import ada:env 应失败: %+v", res)
	}
	if !strings.Contains(res.Err.Error(), "--allow-host env") {
		t.Fatalf("拒绝提示应给出 --allow-host env: %v", res.Err)
	}
}

// TestHostModulesUnknownAndConflict 守住两条明示错误:
// 未知命名空间装配期报错;与调用方 Modules 同名冲突报错。
func TestHostModulesUnknownAndConflict(t *testing.T) {
	body := `export function main(): number { return 0; }`
	res, _ := runCollect(t, t.TempDir(), body, mmnode.Options{HostModules: []string{"nope"}})
	if res.Err == nil || !strings.Contains(res.Err.Error(), `命名空间 "nope" 未注册`) {
		t.Fatalf("未知命名空间应明示报错: %v", res.Err)
	}
	envBody := `
import { expand } from "ada:env";
export function main(): number { console.log(expand("x")); return 0; }
`
	res, _ = runCollect(t, t.TempDir(), envBody, mmnode.Options{
		HostModules: []string{"env"},
		Modules:     map[string]string{"ada:env": "export function expand(s: string): string { return s; }"},
	})
	if res.Err == nil || !strings.Contains(res.Err.Error(), "冲突") {
		t.Fatalf("模块同名冲突应明示报错: %v", res.Err)
	}
}

// TestSpawnArgsAllowHost 守住 serve 子进程参数转发带 --allow-host。
func TestSpawnArgsAllowHost(t *testing.T) {
	args := strings.Join(mmnode.SpawnArgs("worker.ts", mmnode.ServeOptions{
		HostModules: []string{"env"},
	}), " ")
	if !strings.Contains(args, "--allow-host env") {
		t.Fatalf("SpawnArgs 应转发 --allow-host: %s", args)
	}
}

// TestChildProcessCustomMountAlias 守住 dir 翻译的别名分支:
// 自定义 Mount 时 child_process.js 写死的缺省 cwd /workspace
// 仍映射到 Root,不因改挂载点失效。
func TestChildProcessCustomMountAlias(t *testing.T) {
	t.Setenv("MMNODE_EXEC_HELPER", "1")
	root := t.TempDir()
	body := childScript(t, `
export function main(): number {
  const out = cp.execFileSync(prog, helperArgs("echo", "alias"));
  console.log("sync:" + String(out).trim());
  return 0;
}
`)
	res, out := runCollect(t, root, body, mmnode.Options{
		Mount: "/app",
		Cwd:   "/app",
		Permissions: jsrt.Permissions{
			FS: jsrt.FSPermission{
				Enabled: true, Root: root, Mount: "/app", Cwd: "/app",
				Access: jsrt.FSReadWrite, Allow: []string{"/app/**"},
			},
			Child: jsrt.ChildPermission{
				Enabled: true,
				Allow:   []string{filepath.Base(os.Args[0])},
			},
		},
	})
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d(%v)\n输出:\n%s", res.ExitCode, res.Err, out)
	}
	if !strings.Contains(out, "sync:helper:alias") || !strings.Contains(out, "cwd=") {
		t.Fatalf("自定义 Mount 下缺省 cwd 应映射到 Root:\n%s", out)
	}
}
