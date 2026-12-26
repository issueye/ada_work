// Package hostrpc 是自研 RPC(ADR 0026)的宿主入口:把已装配的 app 接到 stdio。
//
// 它只做平台映射:取 control 服务、建连接、绑事件与审批;协议实现在
// provider/control-rpc,本包不做方法翻译。协议唯一(旧的协议已按 ADR 0026 删除)。
package hostrpc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/host/hostcaps"
	hostlazy "github.com/issueye/ada_go_v2/platform/host/lazy"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/platform/version"
	controlrpc "github.com/issueye/ada_go_v2/plugins/provider/control-rpc"
	seamask "github.com/issueye/ada_go_v2/plugins/seam/ask"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// Serve 在 in/out 上跑自研 RPC,直到对端关闭输入或 ctx 取消。
//
// stdout 只写协议帧;调用方负责把诊断写到 stderr。
func Serve(ctx context.Context, app *kernel.App, in io.Reader, out io.Writer) error {
	return ServeWithManifests(ctx, app, in, out, nil)
}

// Options 是一次 RPC 服务的可选设置。
type Options struct {
	// Manifests 把已加载的插件清单一并交给 hello 计算明细。
	Manifests []*plugin.Manifest
	// Token 非空时要求客户端在 hello 里携带相同令牌；认证前其它方法一律拒绝。
	Token string
	// Lazy 非空时,轮次开始(session.prompt / session.inject)前激活
	// on-demand 插件;hello 与只读查询不激活,闲置连接不付挂载成本。
	Lazy *hostlazy.Manager
	// Activator 非空时,ada:host.invoke 的 plugin.activate 在本
	// 进程内执行(动态装配,批 G1),不转发给桌面宿主——装配状态
	// 在机器人进程里,桌面只收 topic/plugin/* 通知做重扫。
	// 为 nil 时该方法明示 EUNIMPLEMENTED,不静默转发。
	Activator *assemble.Activator
	// ManifestsFn 非空时 hello 每次现取清单集合(动态激活后
	// 新插件明细要能出现);为 nil 时用 Manifests 快照。
	ManifestsFn func() []*plugin.Manifest
}

// ServeWithManifests 与 Serve 相同，但把已加载的插件清单一并交给 hello 计算明细。
// 清单只补元数据；哪些插件已装配仍以 app 的 fiber 快照为准。
func ServeWithManifests(ctx context.Context, app *kernel.App, in io.Reader, out io.Writer, manifests []*plugin.Manifest) error {
	return ServeWithOptions(ctx, app, in, out, Options{Manifests: manifests})
}

// ServeWithOptions 与 ServeWithManifests 相同，并支持访问令牌校验（网络监听用）。
func ServeWithOptions(ctx context.Context, app *kernel.App, in io.Reader, out io.Writer, opts Options) error {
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
	// 版本与提交随 hello 报告:桌面 footer/能力抽屉据此核对运行时是否同批,
	// 旧运行时两项皆空,宿主明示警告而不是按「未知」静默。
	// 清单在每次 hello 时现算,不在 Serve 启动时算一次定死:on-demand
	// 插件首轮 prompt 才挂载,启动快照里没有它们的工具(search_code 等),
	// 桌面能力页会长期少一截、插件明细工具为空;现算后激活过的连接
	// 再 hello 就能看到完整工具面。Collect 只读注册表与装配快照,hello
	// 不是热路径,现算成本可忽略。
	replyFn := func(ctx context.Context) seamcontrol.HelloReply {
		manifests := opts.Manifests
		if opts.ManifestsFn != nil {
			manifests = opts.ManifestsFn()
		}
		return seamcontrol.HelloReply{
			Server:     "ada",
			Version:    version.Build,
			Commit:     version.Commit,
			Caps:       hostcaps.Collect(ctx, app, manifests...),
			Extensions: nil,
		}
	}
	// 宿主反向能力适配器在 hello 之前建好:桌面在 hello 里声明 bot/bot.task 等扩展,
	// 适配器据此更新能力声明(工具用它判断宿主是否支持扩展方法)。
	hostAdapter := controlrpc.NewHostAdapter(conn, controlrpc.HostOptions{})
	srv := controlrpc.NewServer(conn, &helloInvoker{
		inner: inv, replyFn: replyFn, token: opts.Token, lazy: opts.Lazy,
		onHello: func(req seamcontrol.HelloRequest) { hostAdapter.SetExtensions(req.Extensions) },
	})
	// 插件健康面:数据源是内核 Inspect 快照,宿主入口负责映射成镜像类型。
	srv.BindHealth(func() (seamcontrol.PluginHealthReply, error) {
		snap := app.Inspect()
		hs := controlrpc.HealthSnapshot{}
		for _, f := range snap.Fibers {
			hs.Fibers = append(hs.Fibers, controlrpc.SnapshotFiber{ID: f.ID, Plugin: f.Plugin, State: f.State, Error: f.Error, Reloads: f.Reloads})
		}
		for _, s := range snap.Services {
			hs.Services = append(hs.Services, controlrpc.SnapshotService{Name: s.Name, Provider: s.Provider})
		}
		for _, e := range snap.Effects {
			hs.Effects = append(hs.Effects, controlrpc.SnapshotEffect{Plugin: e.Plugin})
		}
		return controlrpc.HealthFromSnapshot(hs), nil
	})

	// 工具结果是「轮次还在跑」的活动信号:刷新懒插件活动时间,
	// 长轮次不会被空闲回收拆掉正在用的工具。
	if opts.Lazy != nil {
		disposeTouch := app.Root().On("tools/result", func(context.Context, contract.Context, []any) (any, error) {
			opts.Lazy.Touch()
			return nil, nil
		})
		defer func() { _ = disposeTouch(ctx) }()
	}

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
		dispose, err := reg.Set(&activateClient{inner: hostAdapter, activator: opts.Activator})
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
// onHello 用于把请求里的扩展声明(desktop 支持 bot/bot.task)回填到反向能力适配器。
// token 非空时还负责握手认证:hello 携带的 Token 必须匹配,认证前拒绝其它方法。
// 其余方法原样透传给 seam/control 的 Invoker。
type helloInvoker struct {
	inner seamcontrol.Invoker
	// replyFn 每次 hello 现算能力清单(懒激活后工具面会变);nil 时回空清单。
	replyFn func(ctx context.Context) seamcontrol.HelloReply
	onHello func(seamcontrol.HelloRequest)
	token   string
	lazy    *hostlazy.Manager

	mu     sync.Mutex
	authed bool
}

func (h *helloInvoker) Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == seamcontrol.MethodHello {
		var req seamcontrol.HelloRequest
		if len(params) > 0 && string(params) != "null" {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, seamerr.New(seamerr.ErrInvalid, "rpc", "hello 参数非法: "+err.Error(), false)
			}
		}
		if h.token != "" {
			if subtle.ConstantTimeCompare([]byte(req.Token), []byte(h.token)) != 1 {
				return nil, seamerr.New(seamerr.ErrAuth, "rpc", "访问令牌无效", false)
			}
			h.mu.Lock()
			h.authed = true
			h.mu.Unlock()
		}
		if h.onHello != nil {
			h.onHello(req)
		}
		reply := seamcontrol.HelloReply{Server: "ada"}
		if h.replyFn != nil {
			reply = h.replyFn(ctx)
		}
		return json.Marshal(reply)
	}
	if h.token != "" {
		h.mu.Lock()
		ok := h.authed
		h.mu.Unlock()
		if !ok {
			return nil, seamerr.New(seamerr.ErrAuth, "rpc", "请先完成 hello 令牌认证", false)
		}
	}
	if h.lazy != nil {
		h.lazy.Touch()
		// 只有真正开始一轮的方法才激活懒插件:hello/session.list 等
		// 只读查询不该让闲置机器人把全部工具插件挂起来。激活失败明示
		// 拒绝本轮,不带着残缺工具面静默开跑。
		if method == seamcontrol.MethodSessionPrompt || method == seamcontrol.MethodSessionInject {
			if err := h.lazy.Ensure(ctx); err != nil {
				return nil, seamerr.New(seamerr.ErrUnavailable, "rpc", err.Error(), true)
			}
		}
	}
	return h.inner.Invoke(ctx, method, params)
}

// MethodPluginActivate 是 ada:host.invoke 的动态装配方法名。
// 它与 bot.*/bus.* 等桌面扩展不同:执行方是机器人进程自己
// (装配状态在这里),桌面只经 bus 通知得知结果并重扫。
const MethodPluginActivate = "plugin.activate"

// activateClient 包装反向能力适配器:只拦截 plugin.activate
// 在本进程执行,其余方法原样转发桌面宿主。方法级授权已在
// ada:host 贡献者按清单 hostMethods 查过,这里不重复门禁——
// 但拦截本身是强制逻辑,走服务方法不走事件。
type activateClient struct {
	inner     *controlrpc.HostAdapter
	activator *assemble.Activator
}

func (c *activateClient) Capabilities() seamhost.Capabilities { return c.inner.Capabilities() }

func (c *activateClient) ReadTextFile(ctx context.Context, sessionID, path string, line, limit int) (string, error) {
	return c.inner.ReadTextFile(ctx, sessionID, path, line, limit)
}

func (c *activateClient) WriteTextFile(ctx context.Context, sessionID, path, content string) error {
	return c.inner.WriteTextFile(ctx, sessionID, path, content)
}

func (c *activateClient) Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error {
	if method != MethodPluginActivate {
		return c.inner.Invoke(ctx, sessionID, method, params, out)
	}
	if c.activator == nil {
		return seamhost.Unimplemented("宿主未接线动态装配(plugin.activate):请重启机器人进程使新插件生效,或更新宿主")
	}
	dir, _ := params["dir"].(string)
	id, _ := params["id"].(string)
	result, err := c.activator.Activate(ctx, assemble.ActivateRequest{
		Dir: dir, ID: id, SessionID: sessionID,
		Notify: func(nctx context.Context, topic, text string, attrs map[string]string) error {
			// 通知经桌面 bus 发布:身份由会话绑定决定,与
			// bus-helper 的 bus.publish 同一条通道。
			var ignored any
			return c.inner.Invoke(nctx, sessionID, "bus.publish", map[string]any{
				"topic": topic, "text": text, "attrs": attrs,
			}, &ignored)
		},
	})
	if err != nil {
		return seamerr.New(seamerr.ErrInvalid, "plugin", err.Error(), false)
	}
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
