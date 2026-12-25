package hostrpc

import (
	"context"
	"net"
	"sync/atomic"

	"github.com/issueye/ada_go_v2/platform/assemble"

	hostlazy "github.com/issueye/ada_go_v2/platform/host/lazy"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// TCPOptions 是 ServeTCP 的设置。
type TCPOptions struct {
	Manifests []*plugin.Manifest
	Token     string
	// Lazy 透传给每条连接的 ServeWithOptions,语义见 Options.Lazy。
	Lazy *hostlazy.Manager
	// Activator / ManifestsFn 透传,语义见 Options。
	Activator   *assemble.Activator
	ManifestsFn func() []*plugin.Manifest
}

// ServeTCP 在 listener 上接受移动端/远程客户端的 RPC 连接。
//
// 同一时刻只服务一个连接:control/update 订阅、审批绑定与 seam/host 的反向能力
// 注册都挂在同一个 app 上,并发连接会互相抢绑定。已有连接时新连接直接关闭,
// 客户端重连即可;单台手机/桌面的远程场景够用且行为确定。
func ServeTCP(ctx context.Context, app *kernel.App, ln net.Listener, opts TCPOptions) error {
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-stop:
		}
	}()
	defer close(stop)

	var busy atomic.Bool
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !busy.CompareAndSwap(false, true) {
			_ = conn.Close()
			continue
		}
		go func(c net.Conn) {
			defer busy.Store(false)
			defer func() { _ = c.Close() }()
			_ = ServeWithOptions(ctx, app, c, c, Options{Manifests: opts.Manifests, Token: opts.Token, Lazy: opts.Lazy, Activator: opts.Activator, ManifestsFn: opts.ManifestsFn})
		}(conn)
	}
}
