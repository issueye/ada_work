package nodehost_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/nodehost"
)

// httpSpec 拼一次 __adaHost.httpDo 的入参。
func httpSpec(t *testing.T, url string, extra map[string]any) string {
	t.Helper()
	spec := map[string]any{"url": url, "method": "GET"}
	for k, v := range extra {
		spec[k] = v
	}
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type httpResponse struct {
	Status      int               `json:"status"`
	HTTPVersion string            `json:"httpVersion"`
	Headers     map[string]string `json:"headers"`
	RawHeaders  []string          `json:"rawHeaders"`
	Body        string            `json:"body"`
	Truncated   bool              `json:"truncated"`
}

// 1. 基本 GET:状态、头(小写键 + rawHeaders)、base64 正文。
func TestHTTPDoGET(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Trace", "abc")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("hello-node"))
	}))
	defer srv.Close()

	out, err := nodehost.HTTPDo(context.Background(), httpSpec(t, srv.URL, nil))
	if err != nil {
		t.Fatalf("HTTPDo 失败: %v", err)
	}
	var res httpResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if res.Status != http.StatusCreated {
		t.Fatalf("状态码应为 201,实际 %d", res.Status)
	}
	if res.Headers["x-trace"] != "abc" {
		t.Fatalf("响应头应为小写键: %+v", res.Headers)
	}
	body, err := base64.StdEncoding.DecodeString(res.Body)
	if err != nil {
		t.Fatalf("正文不是 base64: %v", err)
	}
	if string(body) != "hello-node" {
		t.Fatalf("正文不对: %q", body)
	}
	if res.HTTPVersion == "" {
		t.Fatalf("缺少 HTTPVersion")
	}
}

// 2. 正文上限:maxBody 生效并如实标记 Truncated(不是静默截断)。
func TestHTTPDoTruncation(t *testing.T) {
	long := strings.Repeat("x", 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(long))
	}))
	defer srv.Close()

	out, err := nodehost.HTTPDo(context.Background(), httpSpec(t, srv.URL, map[string]any{"maxBody": 16}))
	if err != nil {
		t.Fatalf("HTTPDo 失败: %v", err)
	}
	var res httpResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Fatal("应标记 Truncated")
	}
	body, _ := base64.StdEncoding.DecodeString(res.Body)
	if len(body) != 16 {
		t.Fatalf("截断长度应为 16,实际 %d", len(body))
	}
}

// 3. 不跟随重定向(Node 的 http 语义):3xx 原样返回。
func TestHTTPDoRedirectNotFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jump" {
			http.Redirect(w, r, "/target", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("target"))
	}))
	defer srv.Close()

	out, err := nodehost.HTTPDo(context.Background(), httpSpec(t, srv.URL+"/jump", nil))
	if err != nil {
		t.Fatalf("HTTPDo 失败: %v", err)
	}
	var res httpResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusFound {
		t.Fatalf("应原样返回 302,实际 %d", res.Status)
	}
}

// 4. 非 http/https 说明符拒绝,且文案说明原因。
func TestHTTPDoRejectsScheme(t *testing.T) {
	_, err := nodehost.HTTPDo(context.Background(), `{"url":"ftp://example.com/x"}`)
	if err == nil || !strings.Contains(err.Error(), "http/https") {
		t.Fatalf("应拒绝非 http(s): %v", err)
	}
}

// 5. DNS:空域名与不支持的 op 都要报错(而不是返回空 JSON 让 JS 猜)。
func TestDNSLookupErrors(t *testing.T) {
	if _, err := nodehost.DNSLookup(context.Background(), "lookup", "", ""); err == nil {
		t.Fatal("空域名应报错")
	}
	if _, err := nodehost.DNSLookup(context.Background(), "resolveFoo", "example.com", ""); err == nil ||
		!strings.Contains(err.Error(), "不支持") {
		t.Fatalf("未知 op 应报不支持: %v", err)
	}
}

// 6. NetDial 连本地监听;Read 受 ctx deadline 约束。
func TestNetDialAndRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		_, _ = conn.Write([]byte("ok"))
		_ = conn.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := nodehost.NetDial(ctx, "tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("NetDial 失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if conn.RemoteAddr() == "" || conn.LocalAddr() == "" {
		t.Fatalf("应能拿到地址: remote=%q local=%q", conn.RemoteAddr(), conn.LocalAddr())
	}
	buf := make([]byte, 8)
	readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer readCancel()
	n, err := conn.Read(readCtx, buf)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if string(buf[:n]) != "ok" {
		t.Fatalf("读到的内容不对: %q", buf[:n])
	}
}

// 7. TLSDial 走测试证书:Insecure 时能连上并读到响应。
func TestTLSDial(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("tls-ok"))
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "https://")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := nodehost.TLSDial(ctx, "tcp", addr, jsrt.TLSOptions{Insecure: true, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("TLSDial 失败: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// 手写一个最小 HTTP 请求:这里只验证 TLS 连接与读写通路,不引入 http.Client。
	if _, err := conn.Write(ctx, []byte("GET / HTTP/1.1\r\nHost: example\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatalf("写请求失败: %v", err)
	}
	var got strings.Builder
	buf := make([]byte, 512)
	for {
		n, rerr := conn.Read(ctx, buf)
		got.Write(buf[:n])
		if rerr != nil || strings.Contains(got.String(), "tls-ok") {
			break
		}
	}
	if !strings.Contains(got.String(), "200") || !strings.Contains(got.String(), "tls-ok") {
		t.Fatalf("TLS 响应不对: %q", got.String())
	}
}

// 8. Bind 只填网络四项,其余保持调用方的值;NetListen 仍留空(能力面不扩大)。
func TestBind(t *testing.T) {
	called := false
	h := nodehost.Bind(jsrt.Host{
		Emit: func(string, any) error { called = true; return nil },
	})
	if h.HTTPDo == nil || h.DNSLookup == nil || h.NetDial == nil || h.TLSDial == nil {
		t.Fatalf("网络四项应被填上: %+v", h)
	}
	if h.NetListen != nil || h.TLSListen != nil {
		t.Fatal("服务端监听应保持留空(与现状一致)")
	}
	if h.Emit == nil {
		t.Fatal("Bind 不该清掉调用方已有的字段")
	}
	_ = h.Emit("x", nil)
	if !called {
		t.Fatal("原有字段应原样可用")
	}
}
