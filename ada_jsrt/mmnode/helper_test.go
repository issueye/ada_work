package mmnode_test

import (
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// readOnlyPerms 构造一个只读的 FS 权限:用于断言写入真的被拒。
//
// 这里刻意走 mmnode 的选项而不是改 DefaultPermissions:默认值属于产品决定,
// 测试要守的是「选项能被正确翻译成执行层权限」。
func readOnlyPerms(root string) jsrt.Permissions {
	return jsrt.Permissions{FS: jsrt.FSPermission{
		Enabled: true,
		Root:    root,
		Mount:   "/workspace",
		Cwd:     "/workspace",
		Access:  jsrt.FSReadOnly,
		Allow:   []string{"/workspace/**"},
	}}
}

// 说明:mmnode 的默认值(可写、env 全开)由 defaults.go 覆盖,
// 这里只补测试需要的构造。若将来默认值改动,ReadOnlyPermission 仍应通过。
var _ = mmnode.Options{}
