package kernel

import "github.com/issueye/ada_go_v2/platform/kernel/contract"

// 身份载体的定义已迁入 contract 契约包;别名保证现有调用方零改动。
var (
	WithPrincipal = contract.WithPrincipal
	Principal     = contract.Principal
)
