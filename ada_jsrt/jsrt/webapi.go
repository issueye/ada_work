// Web API 接入：moejs 的 webapi 只负责把 fetch / URL / Streams / AbortController
// 装进 realm，出口、权限与字节上限必须由宿主决定。这里正是那两个挂点：
//
//   - Allow：逐请求（含每次重定向）走与 node:net / node:http 同一套 Net 权限
//     （见 netguard.go），脚本拿不到可以绕过它的第二条网络路径；
//   - Client：每个运行时自己的 Transport，把 DialTimeout / IdleTimeout 与
//     MaxResponseBytes 落到 Go 的 http 栈上。
//
// 为什么只能在这一层做：webapi 的 fetch 直接调用 Go 的 http.Client，不经过
// __adaHost 的 JSON 边界，JS 包装层没有任何可以插入检查的点。
package jsrt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/webapi"
)

// fetch 的默认超时：未配置 NetPermission 时也要有上限，否则一个黑洞地址
// 会让请求一直挂着，直到运行时关闭。
const (
	defaultWebDialTimeout = 30 * time.Second
	defaultWebIdleTimeout = 90 * time.Second
)

var (
	// errWebResponseTooLarge 让「响应体超过上限」在 JS 侧表现为流错误
	// （webapi 会转成 TypeError），而不是悄悄截断成半截文档。
	errWebResponseTooLarge = errors.New("jsrt: 响应体超过 NetPermission.MaxResponseBytes")
	// errWebRequestTooLarge 是流式请求体超过上限时的读错误。
	errWebRequestTooLarge = errors.New("jsrt: 请求体超过 NetPermission.MaxRequestBytes")
)

// installWebAPI 安装 Web API 全局（fetch / Headers / Request / Response /
// URL / ReadableStream / AbortController / performance 等）。
//
// 为什么在 load 里紧跟事件循环创建之后：webapi 要求「循环还没跑，或者在循环上」
// 安装，而 prelude 与插件模块都在那之后求值；AbortController 也从此由它提供，
// 不再由 prelude 手写 polyfill（两套 AbortSignal 互不认，fetch 只接受自己的实例）。
func (r *Runtime) installWebAPI(ctx context.Context, loop *eventloop.Loop) error {
	// 没有网络能力时只装形状（URL / Streams / AbortController 仍然需要），
	// Client 留 nil：webapi 会让每次 fetch 以 TypeError（cause: no network）失败。
	opts := webapi.Options{Allow: r.webAPIAllow}
	var tr *http.Transport
	if r.webNetworkAvailable() {
		var client *http.Client
		tr, client = r.webAPIClient()
		opts.Client = client
	}
	api, err := webapi.Install(loop, opts)
	if err != nil {
		return fmt.Errorf("jsrt: 安装 Web API 失败: %w", err)
	}
	// 装配期（模块顶层）发起的 fetch 也算在这次装配的 ctx 下：
	// 装配被取消时它们应当跟着失败，而不是留在后台。
	api.SetContext(ctx)
	r.mu.Lock()
	r.webAPI = api
	r.webAPITransport = tr
	r.mu.Unlock()
	return nil
}

// webNetworkAvailable 报告这个运行时有没有出站网络能力。
//
// 判定与 node:net / node:http 一致：能力由宿主安装（NetDial / HTTPDo / TLSDial），
// 或者由宿主显式启用 Net 权限。两者都没有时 fetch 保持「装了但没有网络」的形状
// ——每次调用以 TypeError 失败，而不是让裸运行时凭空获得一个网络出口。
func (r *Runtime) webNetworkAvailable() bool {
	if r.netPolicy != nil {
		return true
	}
	h := r.opts.Host
	return h.NetDial != nil || h.HTTPDo != nil || h.TLSDial != nil
}

// closeWebAPI 停掉在途请求并收回连接池；可重复调用。
func (r *Runtime) closeWebAPI() {
	r.mu.Lock()
	api, tr := r.webAPI, r.webAPITransport
	r.webAPI, r.webAPITransport = nil, nil
	r.mu.Unlock()
	if api != nil {
		api.Close()
	}
	if tr != nil {
		tr.CloseIdleConnections()
	}
}

// webAPIHandle 返回安装句柄；未安装或已关闭时返回 nil。
func (r *Runtime) webAPIHandle() *webapi.API {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.webAPI
}

// webAPIAllow 是 fetch 的逐请求闸门；在请求的 goroutine 上被调用。
//
// 只在 r.webNetworkAvailable() 为真时才会被调用（否则 Client 为 nil，fetch
// 直接失败）。没有配置 Net 权限时直接放行：这与 node:net / node:http 的现状
// 一致（守卫在没有策略时是空操作，见 netguard.go），真正的收口由
// NetPermission 决定。注意这里不走宿主回调，所以权限事件可能从请求
// goroutine 上报（见 Options.OnEvent 的约定）。
func (r *Runtime) webAPIAllow(req *http.Request) error {
	if req == nil || req.URL == nil {
		return deny("net", "connect", "", "缺少请求地址", "ERR_ACCESS_DENIED")
	}
	if r.netPolicy == nil {
		return nil
	}
	// scheme / host / port 规则 + DNS 解析后的 IP 检查（私网、CIDR、DNS rebinding）。
	if err := r.checkNetHTTP(req.Context(), req.URL.String()); err != nil {
		return err
	}
	max := r.netPolicy.perm.MaxRequestBytes
	if max <= 0 {
		return nil
	}
	// 已知长度的请求体在发出前就能拒绝；流式的靠包装层边写边数。
	if req.ContentLength > max {
		return deny("net", "request", req.URL.String(), "MaxRequestBytes", "ERR_ACCESS_DENIED")
	}
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = &maxBytesReader{rc: req.Body, max: max, err: errWebRequestTooLarge}
	}
	return nil
}

// webAPIClient 构造 fetch 专用的 Transport 与 Client。
//
// 从 http.DefaultTransport 克隆而不是裸造一个：代理、HTTP/2、连接池参数随宿主
// 环境（HTTP_PROXY 等）走，与 node:http 的现状一致；覆盖的只有超时与上限。
// 注意：一旦走代理，Allow 与 IP 检查看到的是代理地址，目标主机由代理解析。
func (r *Runtime) webAPIClient() (*http.Transport, *http.Client) {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	tr.DialContext = (&net.Dialer{
		Timeout:   r.webDialTimeout(),
		KeepAlive: 30 * time.Second,
	}).DialContext
	tr.TLSHandshakeTimeout = r.webDialTimeout()
	tr.IdleConnTimeout = r.webIdleTimeout()
	// 首字节超时交给请求的 AbortSignal / 调用 ctx：webapi 的 fetch 本身就是
	// 可中止的，这里再加一层固定上限会把「长时间流式响应」误杀。
	tr.ResponseHeaderTimeout = 0

	maxResponse := int64(0)
	if r.netPolicy != nil {
		maxResponse = r.netPolicy.perm.MaxResponseBytes
	}
	return tr, &http.Client{Transport: &webAPITransport{base: tr, max: maxResponse}}
}

func (r *Runtime) webDialTimeout() time.Duration {
	if r.netPolicy != nil && r.netPolicy.perm.DialTimeout > 0 {
		return r.netPolicy.perm.DialTimeout
	}
	return defaultWebDialTimeout
}

func (r *Runtime) webIdleTimeout() time.Duration {
	if r.netPolicy != nil && r.netPolicy.perm.IdleTimeout > 0 {
		return r.netPolicy.perm.IdleTimeout
	}
	return defaultWebIdleTimeout
}

// webAPITransport 在响应体上套字节上限。
//
// fetch 是流式的：等 JS 读完再检查等于先把整包读进内存再拒绝，所以上限必须
// 在 Read 上生效。声明了 Content-Length 且超限的响应在拿到响应头时就失败，
// 不必等到第一次读。
type webAPITransport struct {
	base http.RoundTripper
	max  int64
}

func (t *webAPITransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil || t.max <= 0 {
		return resp, err
	}
	if resp.ContentLength > t.max {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w(声明长度 %d,上限 %d)", errWebResponseTooLarge, resp.ContentLength, t.max)
	}
	resp.Body = &maxBytesReader{rc: resp.Body, max: t.max, err: errWebResponseTooLarge}
	return resp, nil
}

// maxBytesReader 是 io.ReadCloser 的字节上限包装：最多读 max+1 字节就能判定
// 越界，多读出来的那一个字节直接丢弃（调用方拿不到它）。
type maxBytesReader struct {
	rc    io.ReadCloser
	max   int64
	count int64
	err   error
}

func (b *maxBytesReader) Read(p []byte) (int, error) {
	if b.err == nil {
		// 兜底：调用方必须给出上限错误，漏给时也不能变成「返回 0 且没有错误」。
		b.err = errWebResponseTooLarge
	}
	if b.count > b.max {
		return 0, b.err
	}
	room := b.max + 1 - b.count
	if int64(len(p)) > room {
		p = p[:room]
	}
	n, err := b.rc.Read(p)
	b.count += int64(n)
	if b.count > b.max {
		return 0, b.err
	}
	return n, err
}

func (b *maxBytesReader) Close() error { return b.rc.Close() }
