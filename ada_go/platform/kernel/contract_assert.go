package kernel

import "github.com/issueye/ada_go_v2/platform/kernel/contract"

// 编译期断言:内核具体类型实现 contract 契约的每一面,
// 且 *Context 整体满足 contract.Context 组合接口。
var (
	_ contract.ServiceLookup = (*Context)(nil)
	_ contract.Provider      = (*Context)(nil)
	_ contract.Events        = (*Context)(nil)
	_ contract.Waterfall     = (*Context)(nil)
	_ contract.Effector      = (*Context)(nil)
	_ contract.Host          = (*Context)(nil)
	_ contract.Context       = (*Context)(nil)
	_ contract.Fiber         = (*Fiber)(nil)
	_ contract.Plugin        = (*contract.FuncPlugin)(nil)
)
