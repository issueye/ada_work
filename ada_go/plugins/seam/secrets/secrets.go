// Package secrets 是 `seam/secrets` 的契约层:按名读取 secret(不落日志、不进 config)。
//
// 契约来源:plugin-kernel-design §13(capability `secrets.<name>`)。实现由 provider 提供,
// 授权/审计由 policy 装饰器负责。
package secrets

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"regexp"

	"github.com/issueye/ada_go_v2/plugins/seam/chain"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// nameRe 限制 secret 名:大写字母/数字/下划线,最长 64。
var nameRe = regexp.MustCompile(`^[A-Z0-9_]{1,64}$`)

// Getter 是 secret 读取契约。
type Getter interface {
	Get(ctx context.Context, name string) (string, error)
}

// Chain 是装饰器链:provider Install 底座,policy Decorate 叠加,consumer Get。
// 实现是 seam/chain 的泛型链,嵌入保留本包类型身份与方法签名;
// ResetOnBaseDispose 保留 secrets 的历史语义(底座 disposer 清空装饰器)。
type Chain struct {
	*chain.Chain[Getter]
}

// NewChain 构造空链。
func NewChain() *Chain {
	return &Chain{Chain: chain.New[Getter](chain.Options{
		NilBase: func() error { return Invalid("secrets: 底座实现不能为 nil") },
		DuplicateBase: func() error {
			return seamerr.New(seamerr.ErrInvalid, "secrets", "secrets 底座已安装", false)
		},
		NilDecorator: func() error { return Invalid("secrets: 装饰器不能为 nil") },
		NoBase: func() error {
			return seamerr.New(seamerr.ErrUnimplemented, "secrets", "没有安装 secrets 实现", false)
		},
		ResetOnBaseDispose: true,
	})}
}

// Applied 返回当前装饰器 id(诊断用)。secrets 历史上返回 id 而非
// 优先级,与其余 seam 的 Applied 不同,此处保留原签名与语义。
func (c *Chain) Applied() []uint64 { return c.AppliedIDs() }

// ValidateName 校验 secret 名。
func ValidateName(name string) error {
	if !nameRe.MatchString(name) {
		return Invalid("secret 名非法(只允许大写字母/数字/下划线,最长 64): " + name)
	}
	return nil
}

// Invalid 构造参数错误。
func Invalid(msg string) error {
	return seamerr.New(seamerr.ErrInvalid, "secrets", msg, false)
}

// NotFound 构造「未配置」错误。
func NotFound(name string) error {
	return seamerr.New(seamerr.ErrInvalid, "secrets", "secret 未配置: "+name, false)
}

// Denied 构造拒绝错误。
func Denied(reason string) error {
	return seamerr.New(seamerr.ErrDenied, "secrets", reason, false)
}

const pluginID = "seam-secrets"

// Plugin 返回 seam/secrets 插件:只提供 secrets 服务(Chain)。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("secrets", NewChain(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("secrets")
}
