package hostmod

// contributor.go 是贡献者注册样板的共享辅助:13 个贡献者(12 个
// seam/*/hostmod + sched,含 shell 包里的 jobs)此前各写一份
// pluginhost.Module 字面量、AvailableWhen 服务查找与
// New: CallFunc 包装。收敛后贡献者只声明命名空间、shim 与
// 方法实现;可用性/权限语义不变,仍由各贡献者显式选择。

import (
	"context"

	"github.com/issueye/ada_jsrt/pluginhost"
)

// Option 调整一个贡献者模块的可用性/权限声明。
type Option func(*pluginhost.Module)

// Stateless 构造无状态贡献者:每消费插件一个 CallFunc 实例,
// 状态在调用时经 CallInfo.Services 查服务链。
func Stateless(ns, shim string, call pluginhost.CallFunc, opts ...Option) pluginhost.Module {
	return build(pluginhost.Module{
		NS:     ns,
		ShimJS: shim,
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return call, nil
		},
	}, opts)
}

// Stateful 构造有状态贡献者:实例按消费插件持有(如 shell 会话表、
// jobs 表、prompt 段注册表),卸载时 Dispose。
func Stateful(
	ns, shim string,
	newInstance func(pluginhost.Consumer) (pluginhost.Instance, error),
	opts ...Option,
) pluginhost.Module {
	return build(pluginhost.Module{NS: ns, ShimJS: shim, New: newInstance}, opts)
}

func build(m pluginhost.Module, opts []Option) pluginhost.Module {
	for _, opt := range opts {
		opt(&m)
	}
	return m
}

// RequireService 声明模块仅在服务在场(且类型为 T)时进模块表:
// 服务缺席时静态 import 失败。T 为 any 时只判在场,不判类型
// (ask/fs/workspace 的历史语义)。
func RequireService[T any](name string) Option {
	return func(m *pluginhost.Module) {
		m.AvailableWhen = func(lookup pluginhost.ServiceLookup) bool {
			v, ok := lookup(name)
			if !ok {
				return false
			}
			_, ok = v.(T)
			return ok
		}
	}
}

// Permissions 声明运行时文件权限判定(node:fs 挂载),见
// pluginhost.PermissionModule。
func Permissions(fn func(ctx context.Context, lookup pluginhost.ServiceLookup) *pluginhost.Permissions) Option {
	return func(m *pluginhost.Module) {
		m.PermissionsWhen = fn
	}
}

// Service 在调用时取服务链上的服务:注册静态、装配动态,
// 服务缺席或类型不符时返回 false,由贡献者按自己的错误文案报错。
func Service[T any](info pluginhost.CallInfo, name string) (T, bool) {
	var zero T
	if info.Services == nil {
		return zero, false
	}
	v, ok := info.Services(name)
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	return typed, ok
}
