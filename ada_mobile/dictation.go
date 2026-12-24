package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"ada_mobile/internal/voice"
)

// 本文件是语音输入的 App 集成：听写文本只追加进当前会话草稿，绝不自动
// 发送；final 后落盘草稿，用户检查后再自己点发送。原生识别在
// internal/voice（Android SpeechRecognizer / iOS SFSpeechRecognizer）。

// dictationService 是 App 对语音输入的最小依赖；生产由 main 注入
// voice.New()，测试注入假实现。nil 或不可用（桌面预览）时入口隐藏。
type dictationService interface {
	Available() bool
	StartDictation(voice.Handlers) error
	StopDictation()
	CancelDictation()
}

// dictationPlatform 决定听写提示的隐私口径；测试可改成 android 验证文案。
var dictationPlatform = runtime.GOOS

// dictationAvailable 报告麦克风入口是否展示：未注入（测试默认）或
// 平台不支持（桌面预览）时隐藏，不放点了没反应的假按钮。
func (a *app) dictationAvailable() bool {
	return a.dictation != nil && a.dictation.Available()
}

// dictationHint 是听写中输入胶囊上方的一行提示。Android 识别可能由
// 手机厂商服务处理（不强制离线，中文离线包常缺），必须明示；iOS
// 支持时走端侧识别，不加这句。
func dictationHint() string {
	hint := "正在聆听，点麦克风结束；识别结果只进草稿，不会自动发送"
	if dictationPlatform == "android" {
		hint += "；识别可能由手机厂商服务处理"
	}
	return hint
}

// appendDictation 把识别文本追加到听写基线草稿末尾。partial 是整句的
// 最新文本而非增量，所以每次都以同一基线重新拼接，不会越拼越长。
// 基线非空且不以空格/标点结尾（且识别文本不以标点开头）时补一个空格。
func appendDictation(base, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return base
	}
	if base == "" {
		return text
	}
	last, _ := lastRune(base)
	if unicode.IsSpace(last) || isDictationPunct(last) {
		return base + text
	}
	if first, _ := firstRune(text); isDictationPunct(first) {
		return base + text
	}
	return base + " " + text
}

func isDictationPunct(r rune) bool {
	return strings.ContainsRune("，。！？；：、,.!?;:…—·」』）)】》\"'”’", r)
}

func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

func lastRune(s string) (rune, bool) {
	var last rune
	ok := false
	for _, r := range s {
		last, ok = r, true
	}
	return last, ok
}

// toggleDictation 是麦克风钮的动作：未听写时以当前草稿为基线开始，
// 听写中点按则请求结束并等 final 回来落草稿。启动要等权限弹窗，
// 放 goroutine 里跑，失败回 UI 线程 toast 并复位状态。
func (a *app) toggleDictation(st *chatState) {
	if a.dictation == nil || st == nil {
		return
	}
	if a.dictating.Peek() {
		a.dictation.StopDictation()
		return
	}
	if !a.dictation.Available() {
		a.toast("当前设备没有可用的语音识别服务")
		return
	}
	a.dictationGen++
	gen := a.dictationGen
	a.dictationBase = st.draft.Peek()
	a.dictationChat = st
	a.dictating.Set(true)
	// 回调按 gen 校验：发送/离开会话取消后，迟到的 partial/final/error
	// 不再写回草稿。事件本就在主线程，postRun 只为统一测试/假实现路径。
	live := func() bool { return gen == a.dictationGen && a.dictating.Peek() }
	handlers := voice.Handlers{
		OnPartial: func(text string) {
			a.postRun(func() {
				if live() {
					st.draft.Set(appendDictation(a.dictationBase, text))
				}
			})
		},
		OnFinal: func(text string) {
			a.postRun(func() {
				if !live() {
					return
				}
				st.draft.Set(appendDictation(a.dictationBase, text))
				a.finishDictation()
				a.persistDraft(st)
			})
		},
		OnError: func(err *voice.Error) {
			a.postRun(func() {
				if !live() {
					return
				}
				a.finishDictation()
				// 已识别出的 partial 已在草稿里，落盘保留，不让用户白说。
				a.persistDraft(st)
				a.toast(dictationErrorText(err))
			})
		},
	}
	go func() {
		if err := a.dictation.StartDictation(handlers); err != nil {
			a.postRun(func() {
				if live() {
					a.finishDictation()
					a.toast(dictationErrorText(err))
				}
			})
		}
	}()
}

// finishDictation 复位听写状态（final/error/启动失败共用，UI 线程调用）。
func (a *app) finishDictation() {
	a.dictating.Set(false)
	a.dictationChat = nil
	a.dictationBase = ""
}

// stopDictation 立即取消听写：发送、离开会话、退后台前调用。已识别的
// partial 保留在草稿并落盘；gen 作废让迟到 final 不复活已发送草稿。
func (a *app) stopDictation() {
	if !a.dictating.Peek() {
		return
	}
	a.dictationGen++
	st := a.dictationChat
	a.finishDictation()
	if st != nil {
		a.persistDraft(st)
	}
	if a.dictation != nil {
		a.dictation.CancelDictation()
	}
}

// dictationErrorText 把语音错误映射成明确文案：权限与无服务给可行动的
// 指引，其它带上原生说明。
func dictationErrorText(err error) string {
	var ve *voice.Error
	if errors.As(err, &ve) {
		switch ve.Code {
		case voice.CodePermissionDenied:
			return "没有麦克风或语音识别权限，请去系统设置开启麦克风与语音识别权限"
		case voice.CodeNoService, voice.CodeUnavailable:
			return "当前设备没有可用的语音识别服务"
		}
		if ve.Message != "" {
			return fmt.Sprintf("语音输入失败：%s", ve.Message)
		}
		return fmt.Sprintf("语音输入失败：%s", ve.Code)
	}
	return fmt.Sprintf("语音输入失败：%s", err.Error())
}
