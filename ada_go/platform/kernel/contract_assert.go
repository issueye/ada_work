package kernel

import "github.com/issueye/ada_go_v2/platform/kernel/contract"

// 编译期断言:内核具体类型实现 contract 契约的每一面。
// 过渡期以具体类型实例化(C=*Context、F=*Fiber);
// 第二批签名切换后,断言改为 contract.Context/contract.Fiber 实例化,
// 且 *Context 应整体满足 contract.Context 组合接口。
var (
	_ contract.ServiceLookup          = (*Context)(nil)
	_ contract.Provider               = (*Context)(nil)
	_ contract.Events[*Context]       = (*Context)(nil)
	_ contract.Waterfall[*Context]    = (*Context)(nil)
	_ contract.Effector               = (*Context)(nil)
	_ contract.Host[*Context, *Fiber] = (*Context)(nil)
	_ contract.Fiber                  = (*Fiber)(nil)
	_ contract.Plugin[*Context]       = (*FuncPlugin)(nil)
)
