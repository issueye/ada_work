// Package tts 是多引擎在线语音合成核心（纯标准库，无 CGO / 无第三方依赖）：
// Edge TTS、DeepSeek、阶跃星辰 stepaudio-3-tts、腾讯云精品音色、OpenAI 兼容接口。
//
// 该包由 ada-relay（HTTP TTS 服务）与 ada_mobile（Android 朗读）共同复用。
package tts

import (
	"context"
	"errors"
)

// 错误码：客户端按 Code 映射提示或决定是否跳过当前句。
const (
	CodeRuntimeMissing  = "RuntimeMissing"
	CodeUnavailable     = "Unavailable"
	CodeBusy            = "Busy"
	CodeConfigMissing   = "ConfigMissing"
	CodeCancelled       = "Cancelled"
	CodeSpeakFailed     = "SpeakFailed"
	CodeContentRejected = "ContentRejected"
)

// Error 是带 Code 的语音输出错误；Message 是给人看的说明。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return e.Message
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func asError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: CodeSpeakFailed, Message: "语音请求超时，请检查网络后重试"}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: CodeCancelled, Message: "朗读已取消"}
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return &Error{Code: CodeSpeakFailed, Message: err.Error()}
}
