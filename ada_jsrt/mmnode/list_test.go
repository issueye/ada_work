package mmnode_test

// `--list-tools` / `--list-services`(P3)的用例:装配期注册的名字能列出来,
// 且列清单不执行 main/apply(否则一个会改世界的脚本只因为「看一眼工具」就跑起来了)。
import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/mmnode"
)

const listingScript = `export function apply(ctx: any) {
  ctx.tool({ name: "alpha", summary: "第一个工具" }, () => null)
  ctx.tool({ name: "beta", summary: "第二个工具" }, () => null)
  ctx.provide("svc/one", { ping() { return "pong" } })
  ctx.provide("svc/two", { ping() { return "pong" } })
}
export function main(): number {
  console.log("main-was-called")
  return 0
}
`

// 1. ListOnly 只装配:工具与服务按名字排序列出,main 不执行。
func TestListOnlyDoesNotRunMain(t *testing.T) {
	_, opts := writeCachedScript(t, listingScript)
	opts.ListOnly = true
	out := &capture{}
	opts.Print = out.print
	res, err := mmnode.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("列清单应成功,实际 %d", res.ExitCode)
	}
	if strings.Contains(out.text(), "main-was-called") {
		t.Fatalf("ListOnly 不该执行 main: %q", out.text())
	}
	if got := strings.Join(res.Tools, ","); got != "alpha,beta" {
		t.Fatalf("工具清单不对: %q", got)
	}
	if got := strings.Join(res.Services, ","); got != "svc/one,svc/two" {
		t.Fatalf("服务清单不对: %q", got)
	}
}

// 2. 纯 apply 模式(没有 main)下普通运行也会注册,清单照样填好(诊断用)。
func TestListsFilledInApplyMode(t *testing.T) {
	_, opts := writeCachedScript(t, `export function apply(ctx: any) {
  ctx.tool({ name: "alpha", summary: "第一个工具" }, () => null)
  ctx.provide("svc/one", { ping() { return "pong" } })
}
`)
	res, err := mmnode.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if len(res.Tools) != 1 || res.Tools[0] != "alpha" {
		t.Fatalf("工具清单不对: %v", res.Tools)
	}
	if len(res.Services) != 1 || res.Services[0] != "svc/one" {
		t.Fatalf("服务清单不对: %v", res.Services)
	}
}
