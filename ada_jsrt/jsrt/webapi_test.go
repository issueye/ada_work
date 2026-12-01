package jsrt_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
)

// newFetchRuntime 用一段 TS 源码装配一个运行时；src 由调用方给出。
func newFetchRuntime(t *testing.T, src string, opts jsrt.Options) *jsrt.Runtime {
	t.Helper()
	art, err := compile.Build("fetch", "plugin.ts", map[string]string{"plugin.ts": src}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	opts.Artifact = art
	rt, err := jsrt.New(context.Background(), opts)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})
	return rt
}

// fetchCall 是「跑一次 fetch 并把它压成一个字符串」的共用脚本形态。
const fetchCall = `
export async function call(url: string): Promise<string> {
  try {
    const res = await fetch(url);
    const body = await res.text();
    return "ok:" + String(res.status) + ":" + body;
  } catch (e: any) {
    const cause = e && e.cause;
    return "err:" + String(e && e.name) + ":" + String((cause && cause.message) || (e && e.message) || e);
  }
}
`

// hostNetwork 只声明「宿主安装了出站网络」（NetDial 存在），并不真的被 fetch 用到：
// fetch 走 Go 的 http.Client，这个 stub 被调用就说明路径错了。
func hostNetwork() jsrt.Host {
	return jsrt.Host{NetDial: func(context.Context, string, string, time.Duration) (jsrt.NetConn, error) {
		return nil, fmt.Errorf("fetch 不应走 Host.NetDial")
	}}
}

// 1. 宿主装了网络能力、但没配置 Net 权限时，fetch 与 node:net/node:http 一样直连。
func TestFetchDirectWithoutNetPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello " + r.URL.Path))
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, fetchCall, jsrt.Options{Host: hostNetwork()})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/direct")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	if want := "ok:200:hello /direct"; fmt.Sprint(got) != want {
		t.Fatalf("fetch 结果不符: got=%v want=%s", got, want)
	}
}

// 1b. 既没装网络能力、也没启用 Net 权限：fetch 装着但没有网络（TypeError），
// 不能给裸运行时凭空开一个出口。
func TestFetchWithoutNetworkCapability(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("没有网络能力的运行时不应发出请求")
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, fetchCall, jsrt.Options{})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/nowhere")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "no network") {
		t.Fatalf("期望 TypeError(no network),实际 %q", text)
	}
}

// 2. 开启 Net 权限但白名单为空：拒绝，并上报权限事件。
func TestFetchDeniedByNetPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("被拒绝的 fetch 不应到达服务端")
	}))
	defer srv.Close()

	var mu sync.Mutex
	var events []jsrt.Event
	rt := newFetchRuntime(t, fetchCall, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{Enabled: true, Outbound: true}},
		OnEvent: func(ev jsrt.Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/denied")
	if err != nil {
		t.Fatalf("被拒的 fetch 不应变成宿主错误: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "被拒绝") {
		t.Fatalf("期望 TypeError 且原因是被拒绝,实际 %q", text)
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, ev := range events {
		if ev.Kind == "permission" && ev.Scope == "net" {
			found = true
		}
	}
	if !found {
		t.Fatalf("未收到 net 权限事件,实际 %+v", events)
	}
}

// 3. 白名单放行 loopback（带 scheme 与端口）时正常取数据。
func TestFetchAllowedByNetPermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("allowed"))
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("解析测试服务器地址失败: %v", err)
	}
	rt := newFetchRuntime(t, fetchCall, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{
			Enabled:         true,
			Outbound:        true,
			AllowPrivateIPs: true,
			Allow:           []string{"http://" + u.Host},
		}},
	})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/ok")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	if want := "ok:200:allowed"; fmt.Sprint(got) != want {
		t.Fatalf("fetch 结果不符: got=%v want=%s", got, want)
	}
}

// 4. 重定向目标也必须过同一个 Allow：换端口的跳转被拒。
func TestFetchRedirectIsChecked(t *testing.T) {
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("越权重定向不应到达后端")
	}))
	defer secret.Close()
	// 已放行的前端：把请求跳到另一个端口（后端）。
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, secret.URL+"/x", http.StatusFound)
	}))
	defer front.Close()
	u, err := url.Parse(front.URL)
	if err != nil {
		t.Fatalf("解析测试服务器地址失败: %v", err)
	}
	rt := newFetchRuntime(t, fetchCall, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{
			Enabled:         true,
			Outbound:        true,
			AllowPrivateIPs: true,
			Allow:           []string{"http://" + u.Host},
		}},
	})
	got, err := rt.Call(context.Background(), "call", front.URL+"/go")
	if err != nil {
		t.Fatalf("被拒的重定向不应变成宿主错误: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "被拒绝") {
		t.Fatalf("期望重定向被拒,实际 %q", text)
	}
}

// 5. 响应体超过 MaxResponseBytes：声明长度时在响应头就失败。
func TestFetchResponseLimitByContentLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, fetchCall, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{
			Enabled:          true,
			Outbound:         true,
			AllowPrivateIPs:  true,
			Allow:            []string{"http://" + mustHost(t, srv.URL)},
			MaxResponseBytes: 64,
		}},
	})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/big")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "MaxResponseBytes") {
		t.Fatalf("期望因响应体上限失败,实际 %q", text)
	}
}

// 6. 流式（无 Content-Length）响应超过上限：读的过程中失败，而不是悄悄截断。
func TestFetchResponseLimitWhileStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "")
		for i := 0; i < 8; i++ {
			_, _ = w.Write(make([]byte, 32))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, fetchCall, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{
			Enabled:          true,
			Outbound:         true,
			AllowPrivateIPs:  true,
			Allow:            []string{"http://" + mustHost(t, srv.URL)},
			MaxResponseBytes: 64,
		}},
	})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/stream")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "MaxResponseBytes") {
		t.Fatalf("流式响应超过上限应报 TypeError 且点名配额,实际 %q", text)
	}
}

// 7. AbortSignal 能中止在途请求，且用的是 webapi 自己的 AbortSignal 实例。
func TestFetchAbortSignal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, `
export async function call(url: string): Promise<string> {
  try {
    const controller = new AbortController();
    setTimeout(() => controller.abort(), 20);
    const res = await fetch(url, { signal: controller.signal });
    return "unexpected:" + String(res.status);
  } catch (e: any) {
    return "err:" + String(e && e.name) + ":" + String((e && e.message) || e);
  }
}
`, jsrt.Options{Host: hostNetwork()})
	start := time.Now()
	got, err := rt.Call(context.Background(), "call", srv.URL+"/slow")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:") || !strings.Contains(text, "Abort") {
		t.Fatalf("期望 AbortError,实际 %q", text)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("中止后的调用耗时过长: %v", time.Since(start))
	}
}

// 8. 响应体可按流读取：getReader 读到全部字节。
func TestFetchStreamsResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		for i := 0; i < 3; i++ {
			_, _ = w.Write(make([]byte, 1000))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, `
export async function call(url: string): Promise<number> {
  const res = await fetch(url);
  const reader = res.body.getReader();
  let total = 0;
  for (;;) {
    const chunk = await reader.read();
    if (chunk.done) break;
    total += chunk.value.byteLength;
  }
  return total;
}
`, jsrt.Options{Host: hostNetwork()})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/stream")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	if n := asInt(t, got); n != 3000 {
		t.Fatalf("流式读取字节数不符: %d", n)
	}
}

// 9. 请求体超过 MaxRequestBytes：已知长度时在发出前就被拒。
func TestFetchRequestLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("超过请求体上限的 fetch 不应到达服务端")
	}))
	defer srv.Close()

	rt := newFetchRuntime(t, `
export async function call(url: string): Promise<string> {
  try {
    const res = await fetch(url, { method: "POST", body: "x".repeat(4096) });
    return "ok:" + String(res.status);
  } catch (e: any) {
    const cause = e && e.cause;
    return "err:" + String(e && e.name) + ":" + String((cause && cause.message) || (e && e.message) || e);
  }
}
`, jsrt.Options{
		Permissions: jsrt.Permissions{Net: jsrt.NetPermission{
			Enabled:         true,
			Outbound:        true,
			AllowPrivateIPs: true,
			Allow:           []string{"http://" + mustHost(t, srv.URL)},
			MaxRequestBytes: 64,
		}},
	})
	got, err := rt.Call(context.Background(), "call", srv.URL+"/upload")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	text := fmt.Sprint(got)
	if !strings.HasPrefix(text, "err:TypeError:") || !strings.Contains(text, "MaxRequestBytes") {
		t.Fatalf("期望因请求体上限失败,实际 %q", text)
	}
}

// 10. Web API 全局的形状：哪些有、哪些仍然没有（文档必须与之一致）。
func TestWebAPIGlobals(t *testing.T) {
	rt := newFetchRuntime(t, `
declare const globalThis: any
const names = ["fetch", "Headers", "Request", "Response", "URL", "URLSearchParams",
  "ReadableStream", "WritableStream", "TransformStream", "DOMException",
  "AbortController", "AbortSignal", "Event", "EventTarget", "performance",
  "Blob", "File", "FormData", "WebSocket"];
const out: string[] = [];
for (const name of names) out.push(name + "=" + typeof globalThis[name]);
export function report(): string { return out.join("\n") }
`, jsrt.Options{})
	got, err := rt.Call(context.Background(), "report")
	if err != nil {
		t.Fatalf("Call 失败: %v", err)
	}
	want := map[string]string{
		"fetch": "function", "Headers": "function", "Request": "function", "Response": "function",
		"URL": "function", "URLSearchParams": "function",
		"ReadableStream": "function", "WritableStream": "function", "TransformStream": "function",
		"DOMException": "function", "AbortController": "function", "AbortSignal": "function",
		"Event": "function", "EventTarget": "function", "performance": "object",
		"Blob": "undefined", "File": "undefined", "FormData": "undefined", "WebSocket": "undefined",
	}
	got2 := map[string]string{}
	for _, line := range strings.Split(fmt.Sprint(got), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			got2[parts[0]] = parts[1]
		}
	}
	for name, typ := range want {
		if got2[name] != typ {
			t.Errorf("%s 的类型不符: got=%q want=%q", name, got2[name], typ)
		}
	}
}

// 11. 常驻模式下 fetch 属于进程生命周期：调用返回后请求继续，Close 会中止它。
func TestFetchInResidentMode(t *testing.T) {
	arrived := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	art, err := compile.Build("fetch-resident", "main.ts", map[string]string{
		"main.ts": `
export function start(url: string): string {
  fetch(url).catch(() => {});
  return "started";
}
`,
	}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: art,
		Mode:     jsrt.LoopResident,
		Limits:   jsrt.Limits{StartupTimeout: 5 * time.Second},
		Host:     hostNetwork(),
	})
	if err != nil {
		t.Fatalf("装配常驻运行时失败: %v", err)
	}
	got, err := rt.Call(context.Background(), "start", srv.URL+"/pending")
	if err != nil || fmt.Sprint(got) != "started" {
		t.Fatalf("start 失败: got=%v err=%v", got, err)
	}
	select {
	case <-arrived:
	case <-time.After(2 * time.Second):
		t.Fatal("fetch 没有发出请求")
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rt.Close(closeCtx); err != nil {
		t.Fatalf("Close 失败(在途请求没有被中止?): %v", err)
	}
}

// mustHost 从测试服务器地址里取 host:port。
func mustHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析地址失败: %v", err)
	}
	return u.Host
}
