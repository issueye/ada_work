package pluginhost_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/pluginhost"
)

// TestExecHelperProcess 是 exec 测试的子进程替身:用测试二进制
// 自身当被执行程序,跨平台且不依赖系统命令。正常跑测试时
// 环境变量未设,直接返回。
func TestExecHelperProcess(t *testing.T) {
	if os.Getenv("PLUGINHOST_EXEC_HELPER") != "1" {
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
		fmt.Println(strings.Join(args[1:], " "))
		if cwd, err := os.Getwd(); err == nil {
			fmt.Fprintln(os.Stderr, "cwd="+cwd)
		}
		os.Exit(0)
	case "fail":
		code, _ := strconv.Atoi(args[1])
		fmt.Fprintln(os.Stderr, "故意失败")
		os.Exit(code)
	case "sleep":
		ms, _ := strconv.Atoi(args[1])
		time.Sleep(time.Duration(ms) * time.Millisecond)
		fmt.Println("睡醒了")
		os.Exit(0)
	case "spew":
		n, _ := strconv.Atoi(args[1])
		fmt.Print(strings.Repeat("x", n))
		os.Exit(0)
	}
	os.Exit(2)
}

// execHelper 拼出调用子进程替身的参数;dir 为空表示当前目录。
func execHelper(t *testing.T, dir, options string, mode ...string) (map[string]any, error) {
	t.Helper()
	t.Setenv("PLUGINHOST_EXEC_HELPER", "1")
	args := append([]string{"-test.run=TestExecHelperProcess", "--"}, mode...)
	out, err := pluginhost.Exec(context.Background(), os.Args[0], args, dir, options)
	if err != nil {
		return nil, err
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("结果不是合法 JSON: %v(%s)", err, out)
	}
	return res, nil
}

// TestExecStructuredResult 守住结果形状与 shell 贡献者同形:
// stdout/stderr/exitCode/truncated/durationMs/enforced,
// 且 dir 真的生效。
func TestExecStructuredResult(t *testing.T) {
	dir := t.TempDir()
	res, err := execHelper(t, dir, `{"timeoutMs":10000}`, "echo", "hello", "exec")
	if err != nil {
		t.Fatal(err)
	}
	if res["stdout"] != "hello exec\n" {
		t.Fatalf("stdout 不对: %q", res["stdout"])
	}
	if stderr, _ := res["stderr"].(string); !strings.Contains(stderr, "cwd="+dir) {
		t.Fatalf("dir 应生效,stderr=%q 期望含 cwd=%s", stderr, dir)
	}
	if res["exitCode"] != float64(0) || res["truncated"] != false || res["enforced"] != false {
		t.Fatalf("结果字段不对: %v", res)
	}
	if _, ok := res["durationMs"]; !ok {
		t.Fatalf("缺 durationMs: %v", res)
	}
	if _, ok := res["backend"]; ok {
		t.Fatalf("无沙箱后端时 backend 应省略: %v", res)
	}
}

// TestExecNonZeroExitIsStructured 守住:非零退出码不算 error。
func TestExecNonZeroExitIsStructured(t *testing.T) {
	res, err := execHelper(t, "", "{}", "fail", "3")
	if err != nil {
		t.Fatalf("非零退出码不该是 error: %v", err)
	}
	if res["exitCode"] != float64(3) {
		t.Fatalf("exitCode 应为 3: %v", res)
	}
	if stderr, _ := res["stderr"].(string); !strings.Contains(stderr, "故意失败") {
		t.Fatalf("stderr 应带回: %q", stderr)
	}
}

// TestExecNotFoundAndBadOptions 守住:程序不存在与 options
// 非法才是 error,且文本中文。
func TestExecNotFoundAndBadOptions(t *testing.T) {
	_, err := pluginhost.Exec(context.Background(), "pluginhost-no-such-program-xyz", nil, "", "{}")
	if err == nil || !strings.Contains(err.Error(), "无法执行") {
		t.Fatalf("程序不存在应报错: %v", err)
	}
	_, err = pluginhost.Exec(context.Background(), os.Args[0], nil, "", "{不是JSON")
	if err == nil || !strings.Contains(err.Error(), "options 非法") {
		t.Fatalf("options 非法应报错: %v", err)
	}
	_, err = pluginhost.Exec(context.Background(), "  ", nil, "", "{}")
	if err == nil || !strings.Contains(err.Error(), "程序不能为空") {
		t.Fatalf("空程序应报错: %v", err)
	}
}

// TestExecTimeout 守住 timeoutMs:超时终止并报错,不等子进程睡完。
func TestExecTimeout(t *testing.T) {
	start := time.Now()
	_, err := execHelper(t, "", `{"timeoutMs":100}`, "sleep", "10000")
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("超时应报错: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("超时应及时终止,实际等了 %v", elapsed)
	}
}

// TestExecTruncation 守住输出截断:stdout 上限为总量一半(128KiB),
// 超限标记 truncated 且子进程不被管道阻塞。
func TestExecTruncation(t *testing.T) {
	res, err := execHelper(t, "", `{"timeoutMs":10000}`, "spew", strconv.Itoa(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	stdout, _ := res["stdout"].(string)
	if len(stdout) != pluginhost.MaxExecOutputBytes/2 {
		t.Fatalf("stdout 应截到 %d 字节,实际 %d", pluginhost.MaxExecOutputBytes/2, len(stdout))
	}
	if res["truncated"] != true {
		t.Fatalf("应标记 truncated: %v", res["truncated"])
	}
}
