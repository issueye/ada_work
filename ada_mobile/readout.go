package main

import (
	"errors"
	"fmt"
	"strings"

	"ada_mobile/internal/tts"
)

// 本文件是报告语音输出的 App 集成：报告完成消息旁的「朗读」图标钮（点后变为
// 「停止」图标钮）、聚合朗读服务缺令牌/地址时的内联引导条（一键跳设置）、
// 分句队列按全文推进，以及新一轮开始/离开会话/审批提问到达时自动停止。
//
// 合成在 internal/tts 调用 A哒中继服务的 /v1/audio/speech 完成（各厂商引擎
// 由中继统一托管），原生插件只负责播放返回的音频文件，不再有本地模型下载。

// ttsService 是 App 对语音输出的最小依赖；生产由 main 注入 tts.New()，
// 测试注入假实现。nil 或不可用（桌面预览）时入口隐藏。
type ttsService interface {
	Available() bool
	Speak(cfg tts.Config, text string, speed float64, onDone func(error)) error
	Pause()
	Resume()
	Stop()
}

// speechMode 是朗读状态机：空闲/未配置引导/朗读中。
type speechMode int

const (
	speechIdle speechMode = iota
	speechGuide
	speechPlaying
)

const speechSpeed = 1.0

// ttsAvailable 报告朗读入口是否展示：未注入（测试默认）或平台不支持时隐藏。
func (a *app) ttsAvailable() bool {
	return a.ttsSvc != nil && a.ttsSvc.Available()
}

// reportTextOf 取报告正文：最终报告块优先，否则整段助手正文。
func reportTextOf(m *chatMessage) string {
	if blk := finalTextBlock(m); blk != nil {
		return blk.text.Peek()
	}
	return m.text.Peek()
}

// toggleReadout 是「朗读」钮动作：配置齐全直接朗读报告全文；缺令牌/地址
// 时展开内联引导条，不静默失败也不弹多层弹窗。
func (a *app) toggleReadout(st *chatState, m *chatMessage) {
	if !a.ttsAvailable() || m == nil {
		return
	}
	a.saveTTSSettingsSilent()
	a.speechChat = st
	a.speechMsg.Set(m)
	a.speechText = reportTextOf(m)
	if err := tts.ValidateConfig(a.currentTTSConfig()); err != nil {
		a.stopSpeechPlayback()
		a.speechGuideReason.Set(err.Error())
		a.speechMode.Set(speechGuide)
		return
	}
	a.startSpeech()
}

// startSpeech 以报告全文开始朗读当前 speechMsg；队列逐句推进，
// onDone 后读下一句。配置缺失时退回引导条。
func (a *app) startSpeech() {
	if a.ttsSvc == nil {
		return
	}
	cfg := a.currentTTSConfig()
	if err := tts.ValidateConfig(cfg); err != nil {
		a.speechGuideReason.Set(err.Error())
		a.speechMode.Set(speechGuide)
		return
	}
	// 先停掉上一条朗读的原生播放，避免新句撞上 Busy。
	a.stopSpeechPlayback()
	queue := reportSpeechText(a.speechText, false)
	if len(queue) == 0 {
		a.toast("这条报告没有可朗读的内容")
		a.finishSpeech()
		return
	}
	a.speechCfg = cfg // 整轮固定用同一引擎与音色，队列中途不改配置
	a.speechGen++
	a.speechQueue = queue
	a.speechIdx = 0
	a.speechSkipped = 0
	a.speechMode.Set(speechPlaying)
	a.speakNext(a.speechGen)
}

// speakNext 读队列当前句；播完推进。若某一句被服务端内容审核拦截
// （ContentRejected），只跳过这一句继续读后面的句子，不再整篇中止；
// 全部读完或遇到非审核类错误时统一复位状态。
func (a *app) speakNext(gen int) {
	if gen != a.speechGen || a.speechMode.Peek() != speechPlaying {
		return
	}
	if a.speechIdx >= len(a.speechQueue) {
		skipped, total := a.speechSkipped, len(a.speechQueue)
		a.finishSpeech()
		if skipped >= total {
			a.toast("文本未通过聚合服务的内容审核，可稍后重试")
		} else if skipped > 0 {
			a.toast(fmt.Sprintf("已读完，其中 %d 句因触发内容审核被自动跳过", skipped))
		}
		return
	}
	text := a.speechQueue[a.speechIdx]
	err := a.ttsSvc.Speak(a.speechCfg, text, speechSpeed, func(err error) {
		a.postRun(func() { a.onSpeechStepDone(gen, err) })
	})
	if err != nil {
		a.onSpeechStepDone(gen, err)
	}
}

func (a *app) onSpeechStepDone(gen int, err error) {
	if gen != a.speechGen {
		return
	}
	if err == nil {
		a.speechIdx++
		a.speakNext(gen)
		return
	}
	var te *tts.Error
	if errors.As(err, &te) && te.Code == tts.CodeContentRejected {
		a.speechIdx++
		a.speechSkipped++
		a.speakNext(gen)
		return
	}
	a.finishSpeech()
	if msg := speechErrorText(err); msg != "" {
		a.toast(msg)
	}
}

// stopSpeech 停止朗读：点「停止」图标钮，或新一轮开始（send）、离开会话
// （openChat/返回）、审批/提问到达（notifyPending）时自动调用。
// 引导条保持显示，由用户自行关闭。
func (a *app) stopSpeech() {
	if a.speechMode.Peek() == speechPlaying {
		a.stopSpeechPlayback()
		a.finishSpeech()
	}
}

// stopSpeechPlayback 停掉原生播放并作废队列回调，保留目标消息
// （引导条/切换全文时用）；不改 speechMode，由调用方决定。
func (a *app) stopSpeechPlayback() {
	a.speechGen++
	a.speechQueue = nil
	a.speechIdx = 0
	if a.ttsSvc != nil {
		a.ttsSvc.Stop()
	}
}

// finishSpeech 复位朗读状态（读完/失败/手动停止/去设置共用，UI 线程调用）。
func (a *app) finishSpeech() {
	a.stopSpeechPlayback()
	a.speechSkipped = 0
	a.speechMode.Set(speechIdle)
	a.speechMsg.Set(nil)
	a.speechChat = nil
	a.speechText = ""
}

// closeSpeechGuide 关闭朗读服务未配置的引导条。
func (a *app) closeSpeechGuide() {
	if a.speechMode.Peek() == speechGuide {
		a.finishSpeech()
	}
}

// openTTSSettings 关闭引导条并跳到「我的」页朗读服务分组。
func (a *app) openTTSSettings() {
	a.finishSpeech()
	a.screen.Set(int(screenMe))
}

// speechErrorText 把 TTS 错误映射成明确文案。
func speechErrorText(err error) string {
	var te *tts.Error
	if errors.As(err, &te) {
		switch te.Code {
		case tts.CodeRuntimeMissing:
			return "语音播放插件异常，暂不能朗读"
		case tts.CodeUnavailable:
			return "当前平台不支持语音朗读"
		case tts.CodeConfigMissing:
			return te.Message
		case tts.CodeContentRejected:
			return te.Message
		case tts.CodeCancelled:
			return "" // 主动停止不弹报错
		}
		if te.Message != "" {
			return "朗读失败：" + te.Message
		}
		return "朗读失败：" + te.Code
	}
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		return ""
	}
	return "朗读失败：" + strings.TrimSpace(err.Error())
}
