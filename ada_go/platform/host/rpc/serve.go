// Package hostrpc 是自研 RPC(ADR 0026)的宿主入口:把已装配的 app 接到 stdio。
//
// 它只做平台映射:取 control 服务、建连接、绑事件与审批;协议实现在
// provider/control-rpc,本包不做方法翻译。协议唯一(旧的协议已按 ADR 0026 删除)。
package hostrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/issueye/ada_go_v2/platform/host/hostcaps"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/plugin"
	controlrpc "github.com/issueye/ada_go_v2/plugins/provider/control-rpc"
	seamask "github.com/issueye/ada_go_v2/plugins/seam/ask"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
)

// Serve 在 in/out 上跑自研 RPC,直到对端关闭输入或 ctx 取消。
//
// stdout 只写协议帧;调用方负责把诊断写到 stderr。
func Serve(ctx context.Context, app *kernel.App, in io.Reader, out io.Writer) error {
	return ServeWithManifests(ctx, app, in, out, nil)
}

// ServeWithManifests 与 Serve 相同，但把已加载的插件清单一并交给 hello 计算明细。
// 清单只补元数据；哪些插件已装配仍以 app 的 fiber 快照为准。
func ServeWithManifests(ctx context.Context, app *kernel.App, in io.Reader, out io.Writer, manifests []*plugin.Manifest) error {
	raw, err := app.Root().Service(seamcontrol.ServiceName)
	if err != nil {
		return fmt.Errorf("没有 control 服务(需要在 preset 里启用 agent-control): %w", err)
	}
	inv, ok := raw.(seamcontrol.Invoker)
	if !ok {
		return fmt.Errorf("control 服务类型不正确: %T", raw)
	}

	conn := controlrpc.NewConn(ctx, in, out)
	defer func() { _ = conn.Close() }()

	// 能力清单与 旧协议的 initialize 同源(platform/host/hostcaps),只是换成 hello 的形状。
	// 版本号留空(ada 没有编译期版本变量),宿主应按「未知」展示。
	caps := hostcaps.Collect(ctx, app, manifests...)
	reply := seamcontrol.HelloReply{
		Server:     "ada",
		Caps:       caps,
		Extensions: nil,
	}
	// 宿主反向能力适配器在 hello 之前建好:桌面在 hello 里声明 bot/team 等扩展,
	// 适配器据此更新能力声明(工具用它判断宿主是否支持扩展方法)。
	hostAdapter := controlrpc.NewHostAdapter(conn, controlrpc.HostOptions{})
	srv := controlrpc.NewServer(conn, seamcontrol.New(&helloInvoker{
		inner: inv, reply: reply,
		onHello: func(req seamcontrol.HelloRequest) { hostAdapter.SetExtensions(req.Extensions) },
	}))

	disposeUpdates := srv.BindUpdates(app.Root())
	defer func() { _ = disposeUpdates(ctx) }()

	// 有 approval 服务时把权限交给宿主;没有就保持「未实现」,不静默放行。
	if _, ok := app.Root().TryService("approval"); ok {
		disposeApproval, err := srv.BindApproval(app.Root())
		if err != nil {
			return fmt.Errorf("注册 RPC 审批人失败: %w", err)
		}
		defer func() { _ = disposeApproval(ctx) }()
	}

	// 有 ask 服务时把提问/通知交给宿主;没有通道时工具会如实报错。
	if _, ok := app.Root().TryService(seamask.ServiceName); ok {
		disposeAsk, err := srv.BindAsk(app.Root())
		if err != nil {
			return fmt.Errorf("注册 RPC 提问通道失败: %w", err)
		}
		defer func() { _ = disposeAsk(ctx) }()
	}

	// 有 seam/host 时把当前连接暴露成服务,供工具/插件按会话调用宿主的反向能力。
	// 文件能力默认 false:没有宿主声明就不放行(fail-closed)。
	if raw, ok := app.Root().TryService(seamhost.ServiceName); ok {
		reg, ok := raw.(*seamhost.Registry)
		if !ok {
			return fmt.Errorf("host 服务类型不正确: %T", raw)
		}
		dispose, err := reg.Set(hostAdapter)
		if err != nil {
			return fmt.Errorf("绑定宿主反向能力失败: %w", err)
		}
		defer func() { _ = dispose(ctx) }()
	}

	// ctx 取消要能唤醒阻塞在读循环里的 Serve;连接本身不拥有 in/out。
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()
	defer close(stop)

	if err := srv.Serve(); err != nil {
		return fmt.Errorf("控制服务失败: %w", err)
	}
	return nil
}

// helloInvoker 拦截 hello:能力清单由宿主入口汇总,控制层实现不拥有装配快照。
// onHello 用于把请求里的扩展声明(desktop 支持 bot/team)回填到反向能力适配器。
// 其余方法原样透传给 seam/control 的 Invoker。
type helloInvoker struct {
	inner   seamcontrol.Invoker
	reply   seamcontrol.HelloReply
	onHello func(seamcontrol.HelloRequest)
}

func (h *helloInvoker) Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == seamcontrol.MethodHello {
		if h.onHello != nil && len(params) > 0 {
			var req seamcontrol.HelloRequest
			if err := json.Unmarshal(params, &req); err == nil {
				h.onHello(req)
			}
		}
		return json.Marshal(h.reply)
	}
	return h.inner.Invoke(ctx, method, params)
}
