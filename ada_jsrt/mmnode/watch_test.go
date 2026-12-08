package mmnode_test

// `--watch`(ADR 0029)的用例:采样能等到变更、ctx 能退出、WatchRun 真的会重跑。
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/mmnode"
)

// 1. 采样等到文件变更(大小/时间任一变化)。
func TestWaitForSourceChangeDetectsEdit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "script.ts")
	if err := os.WriteFile(path, []byte("export function main(): number { return 0 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := mmnode.Options{Root: root, Entry: "script.ts"}

	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = os.WriteFile(path, []byte("export function main(): number { return 1 }\n"), 0o644)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := mmnode.WaitForSourceChange(ctx, opts, []string{"script.ts"}, minIntervalForTest); err != nil {
		t.Fatalf("应检测到变更: %v", err)
	}
}

// minIntervalForTest 是测试用的最短采样间隔(实现会把小于 50ms 的间隔收上去)。
const minIntervalForTest = 50 * time.Millisecond

// 2. ctx 结束时采样返回 ctx 错误(而不是一直等)。
func TestWaitForSourceChangeExitsOnCancel(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "script.ts")
	if err := os.WriteFile(path, []byte("export function main(): number { return 0 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := mmnode.Options{Root: root, Entry: "script.ts"}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := mmnode.WaitForSourceChange(ctx, opts, []string{"script.ts"}, minIntervalForTest); err == nil {
		t.Fatal("ctx 结束时应返回错误")
	}
}

// 3. WatchRun:改文件 → 重跑;ctx 取消 → 返回取消原因。
func TestWatchRunRerunsOnChange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "script.ts")
	script := `export function main(): number {
  console.log("run")
  return 0
}
`
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	out := &capture{}
	opts := mmnode.Options{
		Root: root, Entry: "script.ts", Print: out.print,
		Watch: true, WatchInterval: minIntervalForTest,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reruns := make(chan struct{}, 4)
	opts.OnRerun = func() { reruns <- struct{}{} }
	done := make(chan error, 1)
	go func() {
		_, err := mmnode.WatchRun(ctx, opts)
		done <- err
	}()

	// 第一次运行完成后再改文件:改的是内容长度,避免「同大小同 mtime」被漏判。
	waitForCount(t, out, "run", 1)
	if err := os.WriteFile(path, []byte(strings.Replace(script, `"run"`, `"run-again"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reruns:
	case <-time.After(5 * time.Second):
		t.Fatalf("没有检测到变更(输出: %q)", out.text())
	}
	waitForCount(t, out, "run-again", 1)

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ctx 取消后 WatchRun 应返回错误")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 WatchRun 没有返回")
	}
}

// waitForCount 等到输出里出现 want 至少 n 次。
func waitForCount(t *testing.T, out *capture, want string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if strings.Count(out.text(), want) >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %q 出现 %d 次超时(输出: %q)", want, n, out.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
