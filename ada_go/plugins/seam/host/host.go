// Package host 是「agent 调用宿主」的反向能力契约。
//
// 它取代原来的 seam/rpc:方向与语义不变——宿主在 hello 里声明可选能力,
// 调用方先看 Capabilities,缺失时按 EUNIMPLEMENTED 处理;但线上不再有 RPC 的
// `fs/*_text_file` 与 `terminal/*`,而是普通 RPC 方法(`fs.read`/`fs.write` +
// 扩展命名空间里的方法),terminal 能力按 ADR 0026 删除。
//
// 路径是宿主视角的绝对路径,不是 seam/fs 的虚拟路径;因此本契约刻意不接入
// seam/fs 链,而由需要编辑器文件能力的工具或插件显式消费。
package host

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ServiceName 是宿主反向能力在 kernel 中注册的服务名。
const ServiceName = "host"

const pluginID = "seam-host"

// Capabilities 是宿主声明的反向能力;连接级,不是会话级。
type Capabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
	// Extensions 是宿主额外声明的能力命名空间(如 "bot"、"bot.task")。
	// 它只是**声明**(供工具判断宿主是否支持扩展方法),不再是调用门禁:
	// 自研 RPC 里扩展方法就是普通方法,没有命名空间白名单(ADR 0026 §2.4)。
	Extensions []string `json:"extensions,omitempty"`
}

// HasExtension 判断宿主是否声明了某个能力命名空间(仅信息性判断)。
func (c Capabilities) HasExtension(name string) bool {
	for _, ext := range c.Extensions {
		if ext == name {
			return true
		}
	}
	return false
}

// Client 是宿主反向能力的类型化门面;由 provider/control-rpc 的端点实现。
//
// 所有方法都要求 sessionID:文件归属由会话限定。
type Client interface {
	Capabilities() Capabilities

	ReadTextFile(ctx context.Context, sessionID, path string, line, limit int) (string, error)
	WriteTextFile(ctx context.Context, sessionID, path, content string) error
}

// HostInvoker 是可选扩展:实现它的 client 才能接收扩展方法的调用。
//
// 它不并进 Client:只支持文件读写的宿主仍应满足基础契约;调用方用类型断言
// 判断,缺失时按 EUNIMPLEMENTED 处理。方法名是普通 RPC 方法名(如 "bot.list");
// 调用方插件必须在清单 hostMethods 里声明该方法(精确名或尾部通配),
// 未声明由 ada:host 贡献者在 dispatch 前以 EDENIED 拒绝。
type HostInvoker interface {
	Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error
}

// Registry 持有当前连接的 client。
//
// 一个宿主进程同一时刻只有一条控制连接,所以用 Set/Dispose 绑定而不是多实现
// 注册表;连接结束时清空,没有连接时 Get 返回 EUNIMPLEMENTED。
type Registry struct {
	mu     sync.RWMutex
	client Client
	// gen 标记绑定代数:Dispose 只在代数未变时解绑,旧连接的 Dispose 不会清掉新连接。
	gen uint64
}

// NewRegistry 构造空注册表。
func NewRegistry() *Registry { return &Registry{} }

// Set 绑定当前连接的 client;已有绑定必须先 Dispose。
func (r *Registry) Set(c Client) (contract.Dispose, error) {
	if c == nil {
		return nil, Invalid("host client 不能为 nil")
	}
	r.mu.Lock()
	if r.client != nil {
		r.mu.Unlock()
		return nil, Invalid("host client 已绑定")
	}
	r.client = c
	r.gen++
	gen := r.gen
	r.mu.Unlock()
	return func(context.Context) error {
		r.mu.Lock()
		if r.gen == gen {
			r.client = nil
		}
		r.mu.Unlock()
		return nil
	}, nil
}

// Get 返回当前 client;没有连接时返回 EUNIMPLEMENTED。
func (r *Registry) Get() (Client, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.client == nil {
		return nil, Unimplemented("没有控制连接")
	}
	return r.client, nil
}

// Available 判断当前是否有连接(诊断用)。
func (r *Registry) Available() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.client != nil
}

// Unimplemented 表示宿主未声明该能力。
func Unimplemented(msg string) error { return seamerr.Unimplemented("host", msg) }

// Denied 构造 EDENIED:插件未在清单 hostMethods 声明该反向方法。
func Denied(msg string) error {
	return seamerr.New(seamerr.ErrDenied, "host", msg, false)
}

// Invalid 构造 EINVALID。
func Invalid(msg string) error {
	return seamerr.New(seamerr.ErrInvalid, "host", msg, false)
}

// Unavailable 构造 EUNAVAILABLE。
func Unavailable(msg string) error {
	return seamerr.New(seamerr.ErrUnavailable, "host", msg, true)
}

// Plugin 返回 seam/host 插件:只提供 host 服务(Registry),不连接任何客户端。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide(ServiceName, NewRegistry(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
