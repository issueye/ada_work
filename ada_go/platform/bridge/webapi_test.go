package bridge_test

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_jsrt/jsrt"
)

// TestFetchGlobal 验证插件能直接用 fetch 取本地 HTTP 服务的响应。
//
// 这条用例盯的是执行层安装的 Web API(jsrt/webapi.go):网络仍然直连
// (ADR 0011/0012,不经过任何 seam),但 fetch/Headers/Streams/AbortController
// 必须是插件能直接用的全局,不能再回退到 node:http 的同步形状。
func TestFetchGlobal(t *testing.T) {
	srv := echoServer(t)
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	script := fmt.Sprintf(`type Ctx = { provide: (name: string, value: unknown) => void }

export async function apply(ctx: Ctx) {
  const out: any = {}

  const res = await fetch(%q)
  out.status = res.status
  out.echo = res.headers.get("x-echo")
  out.body = await res.text()

  // 流式:确认 body 是可直接读的 ReadableStream。
  const res2 = await fetch(%q)
  const reader = res2.body.getReader()
  let bytes = 0
  for (;;) {
    const chunk = await reader.read()
    if (chunk.done) break
    bytes += chunk.value.byteLength
  }
  out.streamed = bytes > 0

  // AbortController 由 webapi 提供:已中止的 signal 必须让 fetch 失败。
  const ctrl = new AbortController()
  ctrl.abort()
  try {
    await fetch(%q, { signal: ctrl.signal })
    out.abort = "no-error"
  } catch (e: any) {
    out.abort = String(e && e.name)
  }

  ctx.provide("web.probe", out)
}`, srv.URL, srv.URL, srv.URL)

	art := buildArtifact(t, map[string]string{"plugin.ts": script})
	p, err := bridge.New(bridge.Options{Name: "web-fetch", Artifact: art, HostAllow: []string{"net"}})
	if err != nil {
		t.Fatal(err)
	}
	mount(t, app, p)

	svc, err := app.Root().Service("web.probe")
	if err != nil {
		t.Fatal(err)
	}
	data := svc.(*jsrt.Service).Data()

	if numOf(data["status"]) != 200 {
		t.Fatalf("fetch 状态码不对: %+v", data)
	}
	if data["echo"] != "yes" {
		t.Fatalf("fetch 响应头没取到: %+v", data["echo"])
	}
	if got, _ := data["body"].(string); !strings.Contains(got, "method=GET") {
		t.Fatalf("fetch 响应体不对: %q", data["body"])
	}
	if data["streamed"] != true {
		t.Fatalf("响应体不能按流读取: %+v", data["streamed"])
	}
	if data["abort"] != "AbortError" {
		t.Fatalf("AbortSignal 没有生效: %+v", data["abort"])
	}
}
