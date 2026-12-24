package kernel

import (
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
)

// Inject 的定义已迁入 contract 契约包;别名保证现有调用方零改动。
type Inject = contract.Inject

func injectHas(i Inject, name string) bool {
	for _, n := range i.Names {
		if n == name {
			return true
		}
	}
	for _, n := range i.Optional {
		if n == name {
			return true
		}
	}
	return false
}

func injectMinVersion(i Inject, name string) int {
	if i.MinVersion == nil {
		return 0
	}
	return i.MinVersion[name]
}

// Plugin 是内核认得的唯一插件形态:contract.Plugin 以具体上下文
// 类型实例化的过渡形态,第二批切换为 contract.Plugin[contract.Context]。
type Plugin = contract.Plugin[*Context]

// FuncPlugin 是函数式 Go 插件的构造器，便于内置插件与测试。
type FuncPlugin struct {
	name    string
	inject  Inject
	provide []string
	schema  *schema.Schema
	apply   func(ctx *Context, cfg Config) (Dispose, error)
}

// Func 构造一个 Go 插件。
func Func(name string, apply func(ctx *Context, cfg Config) (Dispose, error)) *FuncPlugin {
	return &FuncPlugin{name: name, apply: apply}
}

// WithInject 声明必需依赖，可链式调用。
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
func (p *FuncPlugin) Apply(ctx *Context, cfg Config) (Dispose, error) {
	if p.apply == nil {
		return nil, nil
	}
	return p.apply(ctx, cfg)
}
