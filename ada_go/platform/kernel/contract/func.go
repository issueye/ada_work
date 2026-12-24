package contract

import "github.com/issueye/ada_go_v2/platform/kernel/schema"

// FuncPlugin 是函数式 Go 插件的构造器,便于内置插件与测试。
// 它只是 Plugin 接口的纯构造器、无内核状态,所以住在契约包:
// 插件构造自己时不需要 import 内核本体。
type FuncPlugin struct {
	name    string
	inject  Inject
	provide []string
	schema  *schema.Schema
	apply   func(ctx Context, cfg Config) (Dispose, error)
}

// Func 构造一个 Go 插件。
func Func(name string, apply func(ctx Context, cfg Config) (Dispose, error)) *FuncPlugin {
	return &FuncPlugin{name: name, apply: apply}
}

// WithInject 声明必需依赖,可链式调用。
func (p *FuncPlugin) WithInject(names ...string) *FuncPlugin {
	p.inject.Names = append(p.inject.Names, names...)
	return p
}

// WithOptional 声明可选依赖。
func (p *FuncPlugin) WithOptional(names ...string) *FuncPlugin {
	p.inject.Optional = append(p.inject.Optional, names...)
	return p
}

// WithProvide 声明将提供的服务名。
func (p *FuncPlugin) WithProvide(names ...string) *FuncPlugin {
	p.provide = append(p.provide, names...)
	return p
}

// WithSchema 设置配置 schema。
func (p *FuncPlugin) WithSchema(s *schema.Schema) *FuncPlugin {
	p.schema = s
	return p
}

func (p *FuncPlugin) Name() string           { return p.name }
func (p *FuncPlugin) Inject() Inject         { return p.inject }
func (p *FuncPlugin) Provide() []string      { return p.provide }
func (p *FuncPlugin) Config() *schema.Schema { return p.schema }
func (p *FuncPlugin) Apply(ctx Context, cfg Config) (Dispose, error) {
	if p.apply == nil {
		return nil, nil
	}
	return p.apply(ctx, cfg)
}
