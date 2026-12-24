package kernel

import "context"

// nopDispose 是不做任何事的 Dispose,用于「注册成功但无需清理」的情况。
// 原导出名 Nop 全仓零引用,冻结前降为私有,不进契约面。
func nopDispose(context.Context) error { return nil }
