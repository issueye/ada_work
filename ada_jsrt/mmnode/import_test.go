package mmnode_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_jsrt/mmnode"
)

// writeFiles 写一组脚本文件并返回根目录。
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// capture 收集 console 输出(动态导入的用例要看到脚本打印的东西)。
type capture struct {
	mu    sync.Mutex
	lines []string
}

func (c *capture) print(_, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, text)
}

func (c *capture) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.lines, "\n")
}

// 1. import() 从 Artifact 里解析相对路径,并真的求值那个模块。
func TestDynamicImportFromArtifact(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"script.ts": `export async function main() {
  const m = await import("./extra.ts")
  console.log("value=" + m.value)
  return 0
}
`,
		"extra.ts": `export const value = 42
`,
	})
	out := &capture{}
	opts := mmnode.Options{Root: root, Entry: "script.ts", Print: out.print}
	res, err := mmnode.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d", res.ExitCode)
	}
	if !strings.Contains(out.text(), "value=42") {
		t.Fatalf("动态导入没有求值: %q", out.text())
	}
}

// 2. 产物之外的说明符 reject,并且错误文案说明「只允许 Artifact 内的相对路径」。
func TestDynamicImportMissingRejects(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"script.ts": `export async function main() {
  try {
    await import("./missing.ts")
    console.log("no-error")
  } catch (e) {
    console.log("err=" + String(e && e.message ? e.message : e))
  }
  return 0
}
`,
	})
	out := &capture{}
	opts := mmnode.Options{Root: root, Entry: "script.ts", Print: out.print}
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	text := out.text()
	if strings.Contains(text, "no-error") {
		t.Fatalf("缺失模块应 reject: %q", text)
	}
	if !strings.Contains(text, "missing.ts") || !strings.Contains(text, "相对路径") {
		t.Fatalf("错误文案应指出说明符与规则: %q", text)
	}
}

// 3. 同一个模块被 import() 两次只求值一次(moejs 以 *Module 为身份,解析器必须缓存)。
func TestDynamicImportEvaluatesOnce(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"script.ts": `let seen = ""
export async function main() {
  const a = await import("./counter.ts")
  const b = await import("./counter.ts")
  console.log("same=" + (a === b) + " count=" + a.count)
  return 0
}
`,
		"counter.ts": `console.log("evaluated")
export const count = 1
`,
	})
	out := &capture{}
	opts := mmnode.Options{Root: root, Entry: "script.ts", Print: out.print}
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	text := out.text()
	if strings.Count(text, "evaluated") != 1 {
		t.Fatalf("同一模块应只求值一次: %q", text)
	}
	if !strings.Contains(text, "same=true") {
		t.Fatalf("两次 import 应是同一个模块对象: %q", text)
	}
}
