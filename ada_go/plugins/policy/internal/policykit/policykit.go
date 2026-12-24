// Package policykit 是 policy 装饰器插件的共享骨架:fs/shell 的
// observe 与 redact 四件同构(取 seam Chain、解配置、按优先级注册
// 装饰器;观察记录的 skip/归因/错误填充),骨架抽到这里,各策略只
// 留自己的 Record 形状、事件 payload 与改写逻辑。
//
// 住 plugins/policy/internal:只有 policy 插件能 import,不进
// 插件注册表(无 plugin.json),不是新插件。
package policykit

import (
	"context"
	"fmt"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/redact"
)

// DecoratorPlugin 构造「inject seam 服务、注册一个装饰器」的插件。
// C 是 seam 的 Chain 类型,T 是 seam 接口;decorate 传方法表达式
// 如 (*seamfs.Chain).Decorate。build 在 apply 期解配置并构造
// 装饰器工厂(闭包捕获 emit/redactor 等 apply 期状态)。
func DecoratorPlugin[C any, T any](
	name, service string,
	priority int,
	decorate func(C, func(T) T, int) (contract.Dispose, error),
	build func(ctx contract.Context, cfg contract.Config) (func(T) T, error),
) contract.Plugin {
	return contract.Func(name, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[C](ctx, service)
		if err != nil {
			return nil, err
		}
		fn, err := build(ctx, cfg)
		if err != nil {
			return nil, err
		}
		return decorate(chain, fn, priority)
	}).WithInject(service)
}

// DecodeConfig 解策略配置,失败统一报 CodeInvalid 并带策略名。
func DecodeConfig[T any](name string, cfg contract.Config) (T, error) {
	var conf T
	if err := cfg.Decode(&conf); err != nil {
		return conf, contract.Fail(contract.CodeInvalid, "%s: 解析配置失败: %v", name, err)
	}
	return conf, nil
}

// ObserveConfig 是观察策略的共享配置:skipOps 命中的 op 只透传不记录。
type ObserveConfig struct {
	SkipOps []string `json:"skipOps,omitempty"`
}

// Observer 是观察装饰器的共享记录骨架:R 是各策略自己的 Record
// 形状,fill 把归因插件 id 与错误文本填进 Record(字段名各异)。
// emit 为 nil 或 op 被 skip 时只透传——观察不是门禁。
type Observer[R any] struct {
	emit func(context.Context, R)
	skip map[string]bool
	fill func(rec *R, plugin, errText string)
}

// NewObserver 构造观察骨架。
func NewObserver[R any](
	emit func(context.Context, R),
	skipOps []string,
	fill func(rec *R, plugin, errText string),
) *Observer[R] {
	skip := make(map[string]bool, len(skipOps))
	for _, op := range skipOps {
		skip[op] = true
	}
	return &Observer[R]{emit: emit, skip: skip, fill: fill}
}

// Enabled 判断该 op 是否记录(emit 在场且未被 skip)。
// shell 会话 Open 需要先判再决定是否包装会话,故单独暴露。
func (o *Observer[R]) Enabled(op string) bool {
	return o.emit != nil && !o.skip[op]
}

// Record 填充归因/错误并发出一条记录;未 Enabled 时无操作。
func (o *Observer[R]) Record(ctx context.Context, op string, rec R, err error) {
	if !o.Enabled(op) {
		return
	}
	plugin := ""
	if id, ok := contract.Principal(ctx); ok {
		plugin = id
	}
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	o.fill(&rec, plugin, errText)
	o.emit(ctx, rec)
}

// RedactConfig 是脱敏策略的共享配置。
type RedactConfig struct {
	Patterns    []string `json:"patterns,omitempty"`
	Replacement string   `json:"replacement,omitempty"`
}

// NewRedactor 编译脱敏器,错误带策略名前缀;patterns 为空用默认模式。
func NewRedactor(name string, conf RedactConfig) (*redact.Redactor, error) {
	rd, err := redact.New(conf.Patterns, conf.Replacement)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return rd, nil
}

// RedactPlugin 构造脱敏策略插件:配置期先编译模式,避免把错误
// 藏到第一次调用;wrap 把编译好的脱敏器包成 seam 装饰器工厂。
func RedactPlugin[C any, T any](
	name, service string,
	priority int,
	decorate func(C, func(T) T, int) (contract.Dispose, error),
	wrap func(rd *redact.Redactor) func(T) T,
) contract.Plugin {
	return DecoratorPlugin(name, service, priority, decorate,
		func(_ contract.Context, cfg contract.Config) (func(T) T, error) {
			conf, err := DecodeConfig[RedactConfig](name, cfg)
			if err != nil {
				return nil, err
			}
			rd, err := NewRedactor(name, conf)
			if err != nil {
				return nil, contract.Fail(contract.CodeInvalid, "%v", err)
			}
			return wrap(rd), nil
		})
}
