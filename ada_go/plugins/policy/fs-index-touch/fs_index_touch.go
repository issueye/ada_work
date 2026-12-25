// Package fsindextouch 是 fs 的索引通知策略:Write/Edit 成功后通知宿主
// 代码索引「这个文件变了」(index.touch),让索引增量更新而不是等轮询。
//
// 为什么是装饰器而不是事件监听:通知必须只在真正落盘后发——被
// caps/sandbox/workspace-guard 拒绝的写到不了 priority=50 的内层,
// 成功返回才 touch;事件广播没有这个确定性(AGENTS 红线 3)。
// 它也不是门禁:touch 失败只记日志,绝不拖垮写操作本身——索引过期
// 由宿主轮询兜底,写失败却会直接打断模型的工作。
//
// 删除/改名不在这里:fs seam 没有删除操作,shell 里的 rm/mv 也绕过
// 本链;那两类变化靠 ada_index 自己轮询发现(见 docs/tool-index-helper.md)。
package fsindextouch

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/policy/internal/policykit"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamsession "github.com/issueye/ada_go_v2/plugins/seam/session"
)

// PolicyName 是插件 id。
const PolicyName = "fs-index-touch"

// Priority 紧贴 provider(其余 fs 策略都在 100 以上):只有穿过全部
// 策略、真正落盘的写才会走到这里,touch 不会为被拒绝的写误报。
const Priority = 50

// DefaultTimeoutMs 是 index.touch 的默认超时:通知是同步调用,
// 上限必须短到模型感觉不到,宿主慢就放弃等轮询。
const DefaultTimeoutMs = 200

// Config 是插件配置;timeoutMs 省略用 DefaultTimeoutMs。
type Config struct {
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// Toucher 接收一次「文件已变更」通知;path 是 fs 虚拟路径,
// 真实路径映射与索引 root 都由宿主按会话解析,插件不声明范围。
type Toucher func(ctx context.Context, path string) error

// New 构造通知装饰器;touch 为 nil 时只透传。
func New(inner seamfs.FS, touch Toucher) seamfs.FS {
	return &notifier{inner: inner, touch: touch}
}

type notifier struct {
	inner seamfs.FS
	touch Toucher
}

// notify 在写成功后同步通知;失败只吞掉——调用方(Plugin 装配的
// toucher)负责记日志,这里保证写结果原样返回。
func (n *notifier) notify(ctx context.Context, path seamfs.Path) {
	if n.touch == nil {
		return
	}
	_ = n.touch(ctx, string(path))
}

func (n *notifier) Stat(ctx context.Context, p seamfs.Path) (seamfs.FileInfo, error) {
	return n.inner.Stat(ctx, p)
}

func (n *notifier) List(ctx context.Context, req seamfs.ListRequest) ([]seamfs.DirEntry, error) {
	return n.inner.List(ctx, req)
}

func (n *notifier) Read(ctx context.Context, req seamfs.ReadRequest) (seamfs.ReadResult, error) {
	return n.inner.Read(ctx, req)
}

func (n *notifier) Write(ctx context.Context, req seamfs.WriteRequest) (seamfs.WriteResult, error) {
	res, err := n.inner.Write(ctx, req)
	if err == nil {
		n.notify(ctx, req.Path)
	}
	return res, err
}

func (n *notifier) Edit(ctx context.Context, req seamfs.EditRequest) (seamfs.EditResult, error) {
	res, err := n.inner.Edit(ctx, req)
	if err == nil {
		n.notify(ctx, req.Path)
	}
	return res, err
}

func (n *notifier) Search(ctx context.Context, req seamfs.SearchRequest) (seamfs.SearchResult, error) {
	return n.inner.Search(ctx, req)
}

// hostToucher 把通知转成宿主反向方法 index.touch。
//
// 静默跳过(不记日志)的情形:没有 host 服务、没有宿主连接、宿主
// 不支持扩展调用、宿主已声明扩展清单但没有 index、调用没有会话
// 身份——这些都是「索引没启用」的常态,每次写都报错只会刷屏。
// 真正发起了调用却失败(超时/宿主报错)才记日志,且只记第一次:
// 索引持续故障时写路径不能被日志淹没,轮询兜底仍在。
type hostToucher struct {
	reg     *seamhost.Registry
	timeout time.Duration
	logf    func(msg string)
	once    sync.Once
}

func (h *hostToucher) touch(ctx context.Context, path string) error {
	if h.reg == nil {
		return nil
	}
	sess, ok := seamsession.FromContext(ctx)
	if !ok {
		return nil
	}
	client, err := h.reg.Get()
	if err != nil {
		return nil
	}
	inv, ok := client.(seamhost.HostInvoker)
	if !ok {
		return nil
	}
	if exts := client.Capabilities().Extensions; len(exts) > 0 && !client.Capabilities().HasExtension("index") {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	err = inv.Invoke(callCtx, sess.ID(), "index.touch",
		map[string]any{"paths": []string{path}}, nil)
	if err != nil {
		h.once.Do(func() {
			if h.logf != nil {
				h.logf(fmt.Sprintf("fs-index-touch: index.touch 失败(后续同类失败不再提示,索引靠轮询兜底): %v", err))
			}
		})
	}
	return err
}

// Plugin 返回 fs-index-touch 插件:inject fs seam 注册装饰器,
// host 是可选依赖——没有宿主时插件照常装配、通知静默跳过,
// 所以它可以进任何带 fs 的 preset,不必与 index-helper 绑死启停。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		conf, err := policykit.DecodeConfig[Config](PolicyName, cfg)
		if err != nil {
			return nil, err
		}
		timeout := time.Duration(conf.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = DefaultTimeoutMs * time.Millisecond
		}
		chain, err := contract.Service[*seamfs.Chain](ctx, "fs")
		if err != nil {
			return nil, err
		}
		var reg *seamhost.Registry
		if v, ok := ctx.TryService(seamhost.ServiceName); ok {
			reg, _ = v.(*seamhost.Registry)
		}
		toucher := &hostToucher{
			reg: reg, timeout: timeout,
			logf: func(msg string) { ctx.Log().Warn(msg) },
		}
		return chain.Decorate(func(inner seamfs.FS) seamfs.FS {
			return New(inner, toucher.touch)
		}, Priority)
	}).WithInject("fs").WithOptional(seamhost.ServiceName)
}
