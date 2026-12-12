// Package bus 是 ada_chat 宿主内的消息总线：主题匹配、订阅表、队列与限额。
//
// 它只认主题、信封与订阅，不认识会话、机器人或 UI；把消息投进会话是
// internal/app 的事。所有状态按设计只在 UI 线程改（见 docs/message-bus.md §4.4），
// 所以这里不加锁、不起 goroutine。
//
// 错误带跨进程错误码的语义（EINVALID/ELIMIT/ERATELIMIT/EDENIED/EUNIMPLEMENTED），
// 由 internal/bot 的适配层映射成 seamerr；broker 本身只依赖标准库。
package bus

import "fmt"

// Code 是总线的错误码，取值与 seamerr 的字符串码一致。
type Code string

const (
	CodeInvalid       Code = "EINVALID"
	CodeLimit         Code = "ELIMIT"
	CodeRateLimit     Code = "ERATELIMIT"
	CodeDenied        Code = "EDENIED"
	CodeUnimplemented Code = "EUNIMPLEMENTED"
	CodeUnavailable   Code = "EUNAVAILABLE"
)

// Error 是带码的总线错误。
type Error struct {
	Code Code
	Msg  string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Msg }

// Invalid 构造 EINVALID。
func Invalid(format string, args ...any) error {
	return &Error{Code: CodeInvalid, Msg: fmt.Sprintf(format, args...)}
}

// Limit 构造 ELIMIT（尺寸/数量/队列上限）。
func Limit(format string, args ...any) error {
	return &Error{Code: CodeLimit, Msg: fmt.Sprintf(format, args...)}
}

// RateLimit 构造 ERATELIMIT。
func RateLimit(format string, args ...any) error {
	return &Error{Code: CodeRateLimit, Msg: fmt.Sprintf(format, args...)}
}

// Denied 构造 EDENIED。
func Denied(format string, args ...any) error {
	return &Error{Code: CodeDenied, Msg: fmt.Sprintf(format, args...)}
}

// Unimplemented 构造 EUNIMPLEMENTED。
func Unimplemented(format string, args ...any) error {
	return &Error{Code: CodeUnimplemented, Msg: fmt.Sprintf(format, args...)}
}

// Unavailable 构造 EUNAVAILABLE（宿主忙/UI 线程超时）。
func Unavailable(format string, args ...any) error {
	return &Error{Code: CodeUnavailable, Msg: fmt.Sprintf(format, args...)}
}

// CodeOf 返回错误链上的总线错误码；不是总线错误时返回空串。
func CodeOf(err error) Code {
	for err != nil {
		if e, ok := err.(*Error); ok {
			return e.Code
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return ""
		}
		err = u.Unwrap()
	}
	return ""
}
