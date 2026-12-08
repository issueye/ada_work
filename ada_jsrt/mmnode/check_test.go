package mmnode_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/mmnode"
)

// writeScript 把脚本文本写进临时根并返回 Options。
func checkOptions(t *testing.T, body string) mmnode.Options {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "script.ts"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return mmnode.Options{Root: root, Entry: "script.ts"}
}

// 1. 规范体检报出 CJS 与动态代码,并带正确的行号与类别。
//
// 用 `(globalThis as any).require(...)` 而不是裸 require:后者在依赖图解析阶段
// 就会被 esbuild 当成未解析模块,报的是编译错误而不是规范问题。
func TestCheckReportsCJSDynamic(t *testing.T) {
	body := `const cjs = (globalThis as any).require("x")
module.exports = { a: 1 }
eval("1 + 1")
export function main() { return 0 }
`
	res, err := mmnode.Check(checkOptions(t, body))
	if err != nil {
		t.Fatalf("Check 失败: %v", err)
	}
	if len(res.Problems) != 3 {
		t.Fatalf("应报 3 条问题,实际 %d: %+v", len(res.Problems), res.Problems)
	}
	want := []struct {
		line int
		kind string
	}{
		{1, "cjs"},
		{2, "cjs"},
		{3, "dynamic"},
	}
	for i, w := range want {
		if res.Problems[i].Line != w.line || res.Problems[i].Kind != w.kind {
			t.Fatalf("第 %d 条应为 (%d,%s),实际 %+v", i, w.line, w.kind, res.Problems[i])
		}
		if res.Problems[i].File != "script.ts" {
			t.Fatalf("文件应为 script.ts,实际 %q", res.Problems[i].File)
		}
	}
	if res.Artifact == nil || res.Artifact.Entry != "__mmnode_entry.ts" {
		t.Fatalf("编译产物缺失: %+v", res.Artifact)
	}
}

// 2. 干净的脚本没有规范问题,产物照常有。
func TestCheckCleanScript(t *testing.T) {
	res, err := mmnode.Check(checkOptions(t, `import { readdir } from "node:fs/promises"
export async function main() { await readdir("/workspace") }
`))
	if err != nil {
		t.Fatalf("Check 失败: %v", err)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("不该报问题: %+v", res.Problems)
	}
	if len(res.Files) != 1 || res.Files[0] != "script.ts" {
		t.Fatalf("Files 应为依赖图中的用户文件: %+v", res.Files)
	}
}

// 3. 注释里的示例代码不算违规(静态体检的第一条精度要求:别误报)。
func TestCheckIgnoresComments(t *testing.T) {
	res, err := mmnode.Check(checkOptions(t, `// require("x") 与 eval("y") 只是注释
export function main() { return 0 }
`))
	if err != nil {
		t.Fatalf("Check 失败: %v", err)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("注释不该报问题: %+v", res.Problems)
	}
}

// 4. ada:* 说明符报错时给出迁移对照(node:* 写法),而不是一句「无法解析」。
func TestCheckAdaMigrationHint(t *testing.T) {
	_, err := mmnode.Check(checkOptions(t, `import { read } from "ada:fs"
export async function main() { await read("a.txt") }
`))
	if err == nil {
		t.Fatal("ada:* 应报错")
	}
	if !strings.Contains(err.Error(), "node:fs") {
		t.Fatalf("应给出 node:fs 的迁移提示: %v", err)
	}
	if !strings.Contains(err.Error(), "ada:fs") {
		t.Fatalf("应指出说明符本身: %v", err)
	}
}
