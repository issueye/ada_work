package mmnode_test

// stdin(P2)的端到端用例:process.stdin 只在调用方给了来源时存在,
// serve 模式(IPC 通道)永远没有它。
import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/mmnode"
)

// 1. node:readline 直接读 process.stdin:按行输出。
func TestStdinReadline(t *testing.T) {
	_, opts := writeCachedScript(t, `import process from "node:process"
import readline from "node:readline"

export async function main() {
  const rl = readline.createInterface({ input: process.stdin })
  for await (const line of rl) {
    console.log("line:" + line)
  }
  console.log("done")
  return 0
}
`)
	opts.Cache = false
	opts.Stdin = strings.NewReader("alpha\nbeta\n")
	out := &capture{}
	opts.Print = out.print
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	text := out.text()
	for _, want := range []string{"line:alpha", "line:beta", "done"} {
		if !strings.Contains(text, want) {
			t.Fatalf("stdin 输出缺少 %q:\n%s", want, text)
		}
	}
}

// 2. 没有来源时 process.stdin 不存在:一个永远读不到东西的流比「没有流」更难排查。
func TestStdinAbsentWithoutReader(t *testing.T) {
	_, opts := writeCachedScript(t, `import process from "node:process"

export async function main() {
  console.log("stdin=" + typeof process.stdin)
  return 0
}
`)
	opts.Cache = false
	out := &capture{}
	opts.Print = out.print
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if !strings.Contains(out.text(), "stdin=undefined") {
		t.Fatalf("没有来源时不该有 process.stdin: %q", out.text())
	}
}

// 3. data 事件直连(不走 readline):也受同一份异步读的支撑。
func TestStdinDataEvent(t *testing.T) {
	_, opts := writeCachedScript(t, `import process from "node:process"

export async function main() {
  return await new Promise<number>((resolve) => {
    process.stdin.on("data", (chunk: string) => console.log("chunk:" + chunk.trim()))
    process.stdin.on("end", () => { console.log("eof"); resolve(0) })
  })
}
`)
	opts.Cache = false
	opts.Stdin = strings.NewReader("hello\n")
	out := &capture{}
	opts.Print = out.print
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	text := out.text()
	if !strings.Contains(text, "chunk:hello") || !strings.Contains(text, "eof") {
		t.Fatalf("data/end 事件不对: %q", text)
	}
}
