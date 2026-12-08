package mmnode_test

// 网络能力的端到端用例:node 模块(node:http / fetch)经 nodehost(ADR 0028)直连,
// 与插件侧同一份实现。这里用 httptest 起本地服务,不依赖真实外网。
import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// 1. fetch 能取到本地 HTTP 服务的响应(默认权限:网络直连)。
func TestFetchThroughNodehost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-From", "nodehost")
		_, _ = w.Write([]byte("pong"))
	}))
	defer srv.Close()

	root, opts := writeCachedScript(t, fmt.Sprintf(`export async function main() {
  const res = await fetch(%q)
  const body = await res.text()
  console.log("status=" + res.status + " from=" + res.headers.get("x-from") + " body=" + body)
  return 0
}
`, srv.URL))
	opts.Cache = false
	out := &capture{}
	opts.Print = out.print
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	_ = root
	text := out.text()
	for _, want := range []string{"status=200", "from=nodehost", "body=pong"} {
		if !strings.Contains(text, want) {
			t.Fatalf("fetch 结果缺少 %q: %q", want, text)
		}
	}
}

// 2. node:http 也走同一条实现(与 fetch 共用 nodehost.HTTPDo)。
func TestNodeHTTPThroughNodehost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("via-node-http"))
	}))
	defer srv.Close()

	_, opts := writeCachedScript(t, fmt.Sprintf(`import http from "node:http"
export async function main() {
  return await new Promise<number>((resolve) => {
    const req = http.get(%q, (res: any) => {
      let buf = ""
      res.on("data", (c: any) => { buf += c })
      res.on("end", () => {
        console.log("node-http=" + buf)
        resolve(0)
      })
    })
    req.on("error", (e: any) => {
      console.log("node-http-error=" + e.message)
      resolve(1)
    })
  })
}
`, srv.URL))
	opts.Cache = false
	out := &capture{}
	opts.Print = out.print
	res, err := mmnode.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if res.ExitCode != mmnode.ExitOK {
		t.Fatalf("退出码应为 0,实际 %d", res.ExitCode)
	}
	if !strings.Contains(out.text(), "node-http=via-node-http") {
		t.Fatalf("node:http 结果不对: %q", out.text())
	}
}

// 3. --deny-net 仍由 jsrt 的 NetPermission 在调用点拒绝:宿主接实现不等于放开策略。
func TestFetchDeniedByPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("should-not-reach"))
	}))
	defer srv.Close()

	_, opts := writeCachedScript(t, fmt.Sprintf(`export async function main() {
  try {
    await fetch(%q)
    console.log("no-error")
  } catch (e) {
    console.log("denied=" + String(e && e.message ? e.message : e))
  }
  return 0
}
`, srv.URL))
	opts.Cache = false
	opts.Permissions = jsrt.Permissions{Net: jsrt.NetPermission{Enabled: true}}
	out := &capture{}
	opts.Print = out.print
	if _, err := mmnode.Run(context.Background(), opts); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	text := out.text()
	if strings.Contains(text, "no-error") || strings.Contains(text, "should-not-reach") {
		t.Fatalf("拒绝后不该发出请求: %q", text)
	}
	if !strings.Contains(text, "denied=") {
		t.Fatalf("应报拒绝原因: %q", text)
	}
}
