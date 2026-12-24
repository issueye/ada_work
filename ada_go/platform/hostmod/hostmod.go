// Package hostmod 是宿主模块注册表的 L2 基础设施插件:
// 提供 kernel 服务 host.modules,贡献者在装配期往里注册
// ada:* 宿主模块,bridge 在消费 TS 插件时按白名单裁剪并 dispatch。
//
// 为什么是基础设施而不是业务插件:注册表只承载机制(注册、门禁、
// 分发),不认识任何命名空间背后的业务;模块实现由贡献者自带
// (第一批:pluginhost 自带的 env、platform/sched 自带的 sched)。
// 只有 Go 内置代码能注册,TS 插件不能——这是信任边界。
package hostmod

import (
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/sched"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// ServiceName 是注册表服务在 kernel 里的名字。
const ServiceName = "host.modules"

// DefaultRegistry 建一个预注册第一批样板模块的注册表。
// bridge 在 host.modules 服务缺席时用它兜底,保证既有 preset
// 不迁移也能跑;服务在场时以服务为准,贡献者注册进同一张表。
func DefaultRegistry() *pluginhost.Registry {
	reg := pluginhost.NewRegistry()
	// 内置贡献者注册失败是编程错误(命名空间写死),装配期直接暴露。
	if err := reg.Register(pluginhost.EnvModule()); err != nil {
		panic(err)
	}
	if err := reg.Register(sched.HostModule()); err != nil {
		panic(err)
	}
	return reg
}

// Plugin 返回提供 host.modules 服务的基础设施插件。
func Plugin() kernel.Plugin {
	return kernel.Func("host-modules", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		_, err := ctx.Provide(ServiceName, DefaultRegistry(), kernel.WithVersion(1), kernel.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
