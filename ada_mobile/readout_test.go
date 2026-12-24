package main

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_mobile/internal/tts"
)

// fakeTTS 是 ttsService 的内存替身：记录每句与控制调用，测试手动
// 驱动 onDone 推进队列。
type fakeTTS struct {
	mu        sync.Mutex
	available bool
	speakErr  error
	spoken    []string
	speeds    []float64
	onDone    func(error)
	pauses    int
	resumes   int
	stops     int
}

func (f *fakeTTS) Available() bool { return f.available }

func (f *fakeTTS) Speak(modelDir, text string, speed float64, onDone func(error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.speakErr != nil {
		return f.speakErr
	}
	f.spoken = append(f.spoken, text)
	f.speeds = append(f.speeds, speed)
	f.onDone = onDone
	return nil
}

func (f *fakeTTS) Pause()  { f.mu.Lock(); f.pauses++; f.mu.Unlock() }
func (f *fakeTTS) Resume() { f.mu.Lock(); f.resumes++; f.mu.Unlock() }
func (f *fakeTTS) Stop()   { f.mu.Lock(); f.stops++; f.mu.Unlock() }

// done 模拟原生播完当前句。
func (f *fakeTTS) done(err error) {
	f.mu.Lock()
	fn := f.onDone
	f.mu.Unlock()
	if fn != nil {
		fn(err)
	}
}

func (f *fakeTTS) counts() (spoken []string, pauses, resumes, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.spoken...), f.pauses, f.resumes, f.stops
}

// fakeTTSModel 是 ttsModelService 的内存替身：状态可控，Start 记录
// 回调供测试推送进度/就绪。
type fakeTTSModel struct {
	mu      sync.Mutex
	status  tts.ModelStatus
	onProg  func(tts.ModelStatus)
	starts  int
	cancels int
}

func (f *fakeTTSModel) ModelDir() string { return "/fake/model" }

func (f *fakeTTSModel) Refresh() tts.ModelStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeTTSModel) Start(onUpdate func(tts.ModelStatus)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	f.onProg = onUpdate
	f.status = tts.ModelStatus{State: tts.StateDownloading, Total: tts.ModelSize}
	return nil
}

func (f *fakeTTSModel) Cancel() {
	f.mu.Lock()
	f.cancels++
	f.status = tts.ModelStatus{State: tts.StateNotDownloaded, Total: tts.ModelSize}
	f.mu.Unlock()
}

func (f *fakeTTSModel) push(st tts.ModelStatus) {
	f.mu.Lock()
	f.status = st
	fn := f.onProg
	f.mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

func newReadoutApp(t *testing.T, modelReady bool) (*app, *fakeTTS, *fakeTTSModel, *chatState, *chatMessage) {
	t.Helper()
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	fake := &fakeTTS{available: true}
	a.ttsSvc = fake
	state := tts.StateNotDownloaded
	if modelReady {
		state = tts.StateReady
	}
	model := &fakeTTSModel{status: tts.ModelStatus{State: state, Total: tts.ModelSize}}
	a.ttsModel = model
	st := a.ensureChat("s1", "会话")
	a.currentChat.Set(st)
	a.screen.Set(int(screenChat))
	m := st.addAssistant("")
	m.appendTextDelta("结论是已修复。细节在第二段。\n\n第二段内容，不进摘要。")
	m.done.Set(true)
	st.streaming.Set(false)
	return a, fake, model, st, m
}

func TestReadoutSummaryQueueAdvancePauseResumeStop(t *testing.T) {
	a, fake, _, st, m := newReadoutApp(t, true)
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechPlaying || a.speechFull.Peek() {
		t.Fatalf("就绪后应默认读摘要: mode=%v full=%v", a.speechMode.Peek(), a.speechFull.Peek())
	}
	spoken, _, _, _ := fake.counts()
	if len(spoken) != 1 || spoken[0] != "结论是已修复。" {
		t.Fatalf("第一句 = %v", spoken)
	}
	// 暂停/继续透传原生，状态同步。
	a.toggleSpeechPause()
	if a.speechMode.Peek() != speechPaused {
		t.Fatal("暂停后 mode 应为 paused")
	}
	a.toggleSpeechPause()
	if a.speechMode.Peek() != speechPlaying {
		t.Fatal("继续后 mode 应为 playing")
	}
	_, pauses, resumes, _ := fake.counts()
	if pauses != 1 || resumes != 1 {
		t.Fatalf("pause/resume = %d/%d", pauses, resumes)
	}
	// 播完推进到摘要第二句，摘要不含第二段。
	fake.done(nil)
	spoken, _, _, _ = fake.counts()
	if len(spoken) != 2 || spoken[1] != "细节在第二段。" {
		t.Fatalf("第二句 = %v", spoken)
	}
	// 停止打断：迟到 onDone 不再推进、不复活状态。
	a.stopSpeech()
	if a.speechMode.Peek() != speechIdle || a.speechMsg.Peek() != nil {
		t.Fatal("停止后应复位")
	}
	fake.done(nil)
	spoken, _, _, stops := fake.counts()
	if len(spoken) != 2 || stops == 0 {
		t.Fatalf("停止后不应再朗读: spoken=%v stops=%d", spoken, stops)
	}
}

func TestReadoutFullAndSpeedCycle(t *testing.T) {
	a, fake, _, st, m := newReadoutApp(t, true)
	a.toggleReadout(st, m)
	a.toggleSpeechFull()
	if !a.speechFull.Peek() {
		t.Fatal("读全文后 full 应为 true")
	}
	spoken, _, _, _ := fake.counts()
	if spoken[len(spoken)-1] != "结论是已修复。" {
		t.Fatalf("全文应从头读: %v", spoken)
	}
	// 语速循环 1.0 -> 1.25 并以新语速重读当前句。
	a.cycleSpeechSpeed()
	if got := speechSpeeds[a.speechSpeedIdx.Peek()]; got != 1.25 {
		t.Fatalf("语速 = %v", got)
	}
	fake.mu.Lock()
	lastSpeed := fake.speeds[len(fake.speeds)-1]
	fake.mu.Unlock()
	if lastSpeed != 1.25 {
		t.Fatalf("重读语速 = %v", lastSpeed)
	}
	a.cycleSpeechSpeed()
	a.cycleSpeechSpeed()
	if got := speechSpeeds[a.speechSpeedIdx.Peek()]; got != 1.0 {
		t.Fatalf("语速循环一圈应回 1.0，实际 %v", got)
	}
	// 全文队列含第二段。
	for i := 0; i < 6 && a.speechMode.Peek() == speechPlaying; i++ {
		fake.done(nil)
	}
	spoken, _, _, _ = fake.counts()
	if !strings.Contains(strings.Join(spoken, ""), "第二段内容") {
		t.Fatalf("全文应含第二段: %v", spoken)
	}
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("读完应复位 idle")
	}
}

func TestReadoutGuideDownloadThenAutoSpeak(t *testing.T) {
	a, fake, model, st, m := newReadoutApp(t, false)
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechGuide {
		t.Fatalf("未下载应展开引导条，mode=%v", a.speechMode.Peek())
	}
	if spoken, _, _, _ := fake.counts(); len(spoken) != 0 {
		t.Fatalf("未下载不应朗读: %v", spoken)
	}
	guide := speechGuideText(a.speechStatus.Peek())
	for _, want := range []string{"140MB", "Apache-2.0", "Wi-Fi", "尚未嵌入"} {
		if !strings.Contains(guide, want) {
			t.Fatalf("引导文案缺 %q: %q", want, guide)
		}
	}
	a.downloadSpeechModel()
	if model.starts != 1 {
		t.Fatal("应开始下载")
	}
	model.push(tts.ModelStatus{State: tts.StateDownloading, Downloaded: tts.ModelSize / 2, Total: tts.ModelSize})
	if got := a.speechStatus.Peek().Percent(); got != 49 {
		t.Fatalf("下载进度 = %d%%", got)
	}
	// 取消后回未下载，引导保留可重试。
	a.cancelSpeechModelDownload()
	if model.cancels != 1 {
		t.Fatal("应取消下载")
	}
	a.downloadSpeechModel()
	model.push(tts.ModelStatus{State: tts.StateReady, Downloaded: tts.ModelSize, Total: tts.ModelSize})
	if a.speechMode.Peek() != speechPlaying {
		t.Fatalf("就绪后应自动读摘要，mode=%v", a.speechMode.Peek())
	}
	if spoken, _, _, _ := fake.counts(); len(spoken) != 1 {
		t.Fatalf("就绪后应朗读第一句: %v", spoken)
	}
	a.stopSpeech()
}

func TestReadoutAutoStopOnSendOpenChatAndPending(t *testing.T) {
	a, fake, _, st, m := newReadoutApp(t, true)

	// 审批/提问到达（notifyPending）自动停止，即使通知器未注入。
	a.toggleReadout(st, m)
	a.notifyPending("s1", "需要审批", "执行命令")
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("审批到达应停止朗读")
	}

	// 离开会话（openChat 到别的会话）自动停止。
	a.toggleReadout(st, m)
	other := a.ensureChat("s2", "别的会话")
	a.openChat(other)
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("离开会话应停止朗读")
	}
	a.openChat(st)

	// 新一轮开始（send）自动停止。未连接时进离线队列也算开始。
	a.toggleReadout(st, m)
	st.draft.Set("下一句")
	a.send()
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("发送新一轮应停止朗读")
	}
	if _, _, _, stops := fake.counts(); stops < 3 {
		t.Fatalf("三次自动停止都应停原生播放，stops=%d", stops)
	}
}

func TestReadoutRuntimeMissingToastAndReset(t *testing.T) {
	a, fake, _, st, m := newReadoutApp(t, true)
	fake.speakErr = &tts.Error{Code: tts.CodeRuntimeMissing, Message: "sherpa-onnx 运行时未随包提供"}
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("运行时缺失应复位 idle")
	}
	if !strings.Contains(a.lastToast.Peek(), "不在包内") {
		t.Fatalf("应明示运行时不在包内，toast=%q", a.lastToast.Peek())
	}
	// 异步合成失败同样复位并 toast。
	fake.speakErr = nil
	a.toggleReadout(st, m)
	fake.done(errors.New("合成崩了"))
	if a.speechMode.Peek() != speechIdle || !strings.Contains(a.lastToast.Peek(), "合成崩了") {
		t.Fatalf("异步失败应复位并提示: mode=%v toast=%q", a.speechMode.Peek(), a.lastToast.Peek())
	}
}

// TestReadoutButtonInMessageActions 覆盖界面接线：TTS 可用时报告
// 末尾有 44 高朗读钮，点击进入朗读并出现暂停/停止/读全文/语速；
// 未注入（桌面预览）时隐藏。
func TestReadoutButtonInMessageActions(t *testing.T) {
	a, fake, _, st, m := newReadoutApp(t, true)
	_ = m
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	assertTouchTarget(t, tt, "复制回复", "朗读报告")
	if err := tt.Click("朗读报告"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "进入朗读", func() bool {
		_, ok := accessInfo(tt, "暂停朗读")
		return ok && a.speechMode.Peek() == speechPlaying
	})
	assertTouchTarget(t, tt, "暂停朗读", "停止朗读", "朗读全文", "切换语速")
	if err := tt.Click("暂停朗读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "暂停", func() bool {
		_, ok := accessInfo(tt, "继续朗读")
		return ok && a.speechMode.Peek() == speechPaused
	})
	if err := tt.Click("停止朗读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "停止后朗读钮回来", func() bool {
		_, ok := accessInfo(tt, "朗读报告")
		return ok && a.speechMode.Peek() == speechIdle
	})
	if spoken, _, _, _ := fake.counts(); len(spoken) == 0 {
		t.Fatal("点击朗读应调用 TTS")
	}
	_ = st

	// 未注入 TTS（桌面预览）时朗读入口隐藏，复制仍在。
	a2 := newTestApp(t, newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", BotID: 1}))
	st2 := a2.ensureChat("s1", "旧对话")
	a2.openChat(st2)
	m2 := st2.addAssistant("")
	m2.appendTextDelta("报告正文。")
	m2.done.Set(true)
	tt2 := ui.NewTesterWith(a2.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt2.Close()
	tt2.Frame()
	if _, ok := accessInfo(tt2, "朗读报告"); ok {
		t.Fatal("TTS 未注入时不应展示朗读钮")
	}
	assertTouchTarget(t, tt2, "复制回复")
}
