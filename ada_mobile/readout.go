package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"ada_mobile/internal/tts"
)

// 本文件是报告语音输出的 App 集成：报告完成消息旁的「朗读」钮、
// 模型未下载时的内联引导条（弹窗深度 0）、分句队列推进、暂停/
// 继续/停止、读全文/读摘要与语速档，以及新一轮开始/离开会话/
// 审批提问到达时自动停止。原生合成在 internal/tts（sherpa-onnx +
// Kokoro 反射绑定，运行时嵌入见该包注释），模型下载管理也在
// internal/tts/model.go。

// ttsService 是 App 对语音输出的最小依赖；生产由 main 注入
// tts.New()，测试注入假实现。nil 或不可用（桌面预览）时入口隐藏。
type ttsService interface {
	Available() bool
	Speak(modelDir, text string, speed float64, onDone func(error)) error
	Pause()
	Resume()
	Stop()
}

// ttsModelService 是 App 对模型下载管理的最小依赖；生产由
// ensureTTSModel 按配置目录创建 tts.ModelManager，测试注入假实现。
type ttsModelService interface {
	ModelDir() string
	Refresh() tts.ModelStatus
	Start(onUpdate func(tts.ModelStatus)) error
	Cancel()
}

// speechMode 是朗读状态机：空闲/下载引导/朗读中/已暂停。
type speechMode int

const (
	speechIdle speechMode = iota
	speechGuide
	speechPlaying
	speechPaused
)

// speechSpeeds 是语速档（循环钮依次切换），默认 1.0。
var speechSpeeds = []float64{0.8, 1.0, 1.25}

const speechDefaultSpeedIdx = 1

// ttsAvailable 报告朗读入口是否展示：未注入（测试默认）或平台不
// 支持（桌面预览）时隐藏，不放点了没反应的假按钮。Android 运行时
// 由载体模块随包；iOS 未接入时 Speak 回 RuntimeMissing 明示。
func (a *app) ttsAvailable() bool {
	return a.ttsSvc != nil && a.ttsSvc.Available()
}

// ensureTTSModel 懒创建模型管理器：目录在配置目录下 tts/（与
// mobile.json 同目录）。配置路径不可用时返回 nil。
func (a *app) ensureTTSModel() ttsModelService {
	if a.ttsModel != nil {
		return a.ttsModel
	}
	path := a.configPath()
	if path == "" {
		return nil
	}
	a.ttsModel = tts.NewModelManager(filepath.Dir(path))
	return a.ttsModel
}

// reportTextOf 取报告正文：最终报告块优先，否则整段助手正文
// （与 finalReport/复制同口径）。
func reportTextOf(m *chatMessage) string {
	if blk := finalTextBlock(m); blk != nil {
		return blk.text.Peek()
	}
	return m.text.Peek()
}

// toggleReadout 是「朗读」钮动作：未下载模型时展开内联引导条；
// 就绪时默认读摘要。正在读这条时由暂停/停止钮接管，不走这里。
func (a *app) toggleReadout(st *chatState, m *chatMessage) {
	if !a.ttsAvailable() || m == nil {
		return
	}
	model := a.ensureTTSModel()
	if model == nil {
		a.toast("无法确定语音模型目录")
		return
	}
	a.speechChat = st
	a.speechMsg.Set(m)
	a.speechText = reportTextOf(m)
	if model.Refresh().State != tts.StateReady {
		a.stopSpeechPlayback()
		a.speechStatus.Set(model.Refresh())
		a.speechMode.Set(speechGuide)
		return
	}
	a.startSpeech(false)
}

// startSpeech 以摘要或全文开始朗读当前 speechMsg；队列逐句推进，
// onDone 后读下一句。模型未就绪时退回引导条。
func (a *app) startSpeech(full bool) {
	model := a.ensureTTSModel()
	if model == nil || a.ttsSvc == nil {
		return
	}
	if model.Refresh().State != tts.StateReady {
		a.speechStatus.Set(model.Refresh())
		a.speechMode.Set(speechGuide)
		return
	}
	// 先停掉上一条朗读的原生播放，避免新句撞上 Busy。
	a.stopSpeechPlayback()
	queue := reportSpeechText(a.speechText, !full)
	if len(queue) == 0 {
		a.toast("这条报告没有可朗读的内容")
		a.finishSpeech()
		return
	}
	a.speechGen++
	a.speechQueue = queue
	a.speechIdx = 0
	a.speechFull.Set(full)
	a.speechMode.Set(speechPlaying)
	a.speakNext(a.speechGen)
}

// speakNext 读队列当前句；播完推进，失败 toast 并复位。gen 作废
// 停止/切换后迟到的 onDone，不串到新一轮朗读。
func (a *app) speakNext(gen int) {
	if gen != a.speechGen || a.speechMode.Peek() != speechPlaying {
		return
	}
	if a.speechIdx >= len(a.speechQueue) {
		a.finishSpeech()
		return
	}
	model := a.ensureTTSModel()
	if model == nil {
		a.finishSpeech()
		return
	}
	text := a.speechQueue[a.speechIdx]
	speed := speechSpeeds[a.speechSpeedIdx.Peek()]
	err := a.ttsSvc.Speak(model.ModelDir(), text, speed, func(err error) {
		a.postRun(func() {
			if gen != a.speechGen {
				return
			}
			if err != nil {
				a.finishSpeech()
				a.toast(speechErrorText(err))
				return
			}
			a.speechIdx++
			a.speakNext(gen)
		})
	})
	if err != nil {
		if gen == a.speechGen {
			a.finishSpeech()
			a.toast(speechErrorText(err))
		}
	}
}

// toggleSpeechPause 在暂停/继续间切换当前句。
func (a *app) toggleSpeechPause() {
	switch a.speechMode.Peek() {
	case speechPlaying:
		a.ttsSvc.Pause()
		a.speechMode.Set(speechPaused)
	case speechPaused:
		a.speechMode.Set(speechPlaying)
		a.ttsSvc.Resume()
	}
}

// toggleSpeechFull 在读全文/读摘要间切换，从头重读。
func (a *app) toggleSpeechFull() {
	if a.speechMode.Peek() != speechPlaying && a.speechMode.Peek() != speechPaused {
		return
	}
	a.stopSpeechPlayback()
	a.startSpeech(!a.speechFull.Peek())
}

// cycleSpeechSpeed 循环语速档 0.8/1.0/1.25；朗读中立即以新语速
// 重读当前句，暂停中只记档位（继续后当前句仍旧速，下一句生效）。
func (a *app) cycleSpeechSpeed() {
	a.speechSpeedIdx.Set((a.speechSpeedIdx.Peek() + 1) % len(speechSpeeds))
	if a.speechMode.Peek() != speechPlaying {
		return
	}
	a.speechGen++
	gen := a.speechGen
	a.ttsSvc.Stop()
	a.speakNext(gen)
}

// stopSpeech 自动停止朗读：新一轮开始（send）、离开会话
// （openChat/返回）、审批/提问到达（notifyPending）时调用。
// 下载引导与模型下载本身不受影响。
func (a *app) stopSpeech() {
	if a.speechMode.Peek() == speechPlaying || a.speechMode.Peek() == speechPaused {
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

// finishSpeech 复位朗读状态（读完/失败/手动停止共用，UI 线程调用）。
func (a *app) finishSpeech() {
	a.speechGen++
	a.speechQueue = nil
	a.speechIdx = 0
	a.speechMode.Set(speechIdle)
	a.speechMsg.Set(nil)
	a.speechChat = nil
	a.speechText = ""
}

// closeSpeechGuide 关闭下载引导条（不取消进行中的下载）。
func (a *app) closeSpeechGuide() {
	if a.speechMode.Peek() == speechGuide {
		a.finishSpeech()
	}
}

// downloadSpeechModel 开始/重试模型下载；进度经 postRun 回 UI
// 线程刷新引导条，就绪后若引导还开着自动开始读摘要。
func (a *app) downloadSpeechModel() {
	model := a.ensureTTSModel()
	if model == nil {
		a.toast("无法确定语音模型目录")
		return
	}
	err := model.Start(func(st tts.ModelStatus) {
		a.postRun(func() {
			a.speechStatus.Set(st)
			if st.State == tts.StateReady && a.speechMode.Peek() == speechGuide && a.speechMsg.Peek() != nil {
				a.startSpeech(false)
			}
		})
	})
	if err != nil {
		a.toast(err.Error())
		return
	}
	a.speechStatus.Set(model.Refresh())
}

// cancelSpeechModelDownload 取消下载（.part 保留，可续传重试）。
func (a *app) cancelSpeechModelDownload() {
	if model := a.ensureTTSModel(); model != nil {
		model.Cancel()
	}
}

// speechGuideText 是引导条说明：大小、许可、Wi-Fi 建议如实写；
// 运行时未嵌入的平台（iOS）额外警告，不让用户下完 140MB 才发现
// 播不了。
func speechGuideText(st tts.ModelStatus) string {
	switch st.State {
	case tts.StateDownloading:
		return fmt.Sprintf("正在下载语音模型… %d%%（约 140MB，可取消后断点续传）", st.Percent())
	case tts.StateVerifying:
		return "下载完成，正在校验并解压语音模型…"
	case tts.StateFailed:
		if st.Err != "" {
			return "语音模型下载失败：" + st.Err
		}
		return "语音模型下载失败，可重试。"
	default:
		text := "朗读需要先下载 Kokoro 语音模型（约 140MB，Apache-2.0），" +
			"建议在 Wi-Fi 下下载，下载后本地合成不联网。"
		if !tts.RuntimeEmbedded() {
			text += "注意：当前平台尚未嵌入 sherpa-onnx 运行时，" +
				"下载后也可能暂不能播放。"
		}
		return text
	}
}

// speechErrorText 把 TTS 错误映射成明确文案。
func speechErrorText(err error) string {
	var te *tts.Error
	if errors.As(err, &te) {
		switch te.Code {
		case tts.CodeRuntimeMissing:
			return "语音运行时不在包内，暂不能朗读"
		case tts.CodeUnavailable:
			return "当前平台不支持语音朗读"
		case tts.CodeModelMissing:
			return "语音模型不完整，请重新下载"
		}
		if te.Message != "" {
			return "朗读失败：" + te.Message
		}
		return "朗读失败：" + te.Code
	}
	return "朗读失败：" + strings.TrimSpace(err.Error())
}
