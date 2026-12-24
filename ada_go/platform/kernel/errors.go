package kernel

import (
	"context"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// 错误码与 Dispose 的定义已迁入 contract 契约包(冻结面);
// 这里保留类型别名,现有调用方零改动。第二批 import 迁移后别名删除。
type (
	Code    = contract.Code
	Error   = contract.Error
	Dispose = contract.Dispose
)

const (
	CodeInvalid           = contract.CodeInvalid
	CodeNotInjected       = contract.CodeNotInjected
	CodeServiceMissing    = contract.CodeServiceMissing
	CodeServiceRegistered = contract.CodeServiceRegistered
	CodeNotProvider       = contract.CodeNotProvider
	CodeEffectDisposed    = contract.CodeEffectDisposed
	CodeFiberDisposed     = contract.CodeFiberDisposed
	CodeFiberFailed       = contract.CodeFiberFailed
	CodePending           = contract.CodePending
	CodeConfig            = contract.CodeConfig
	CodeTimeout           = contract.CodeTimeout
	CodePanic             = contract.CodePanic
	CodeCycle             = contract.CodeCycle
)

var (
	Fail   = contract.Fail
	Wrap   = contract.Wrap
	IsCode = contract.IsCode
)

// nopDispose 是不做任何事的 Dispose,用于「注册成功但无需清理」的情况。
// 原导出名 Nop 全仓零引用,冻结前降为私有,不进契约面。
func nopDispose(context.Context) error { return nil }
