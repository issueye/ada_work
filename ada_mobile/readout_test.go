package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_mobile/internal/tts"
)

// fakeTTS 是 ttsService 的内存替身：记录每句与控制调用，测试手动驱动 onDone 推进队列。
type fakeTTS struct {
	mu             sync.Mutex
	available      bool
	speakErr       error
	speakErrByText map[string]error
	spoken         []string
	speeds         []float64
	cfgs           []tts.Config
	onDone         func(error)
	pauses         int
	resumes        int
	stops          int
}

func (f *fakeTTS) Available() bool { return f.available }

func (f *fakeTTS) Speak(cfg tts.Config, text string, speed float64, onDone func(error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.speakErrByText != nil {
		if e := f.speakErrByText[text]; e != nil {
			return e
		}
	}
	if f.speakErr != nil {
		return f.speakErr
	}
	f.spoken = append(f.spoken, text)
	f.speeds = append(f.speeds, speed)
	f.cfgs = append(f.cfgs, cfg)
	f.onDone = onDone
	return nil
}

func (f *fakeTTS) Pause()  { f.mu.Lock(); f.pauses++; f.mu.Unlock() }
func (f *fakeTTS) Resume() { f.mu.Lock(); f.resumes++; f.mu.Unlock() }
func (f *fakeTTS) Stop()   { f.mu.Lock(); f.stops++; f.mu.Unlock() }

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

func newReadoutApp(t *testing.T, configReady bool) (*app, *fakeTTS, *chatState, *chatMessage) {
	t.Helper()
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	fake := &fakeTTS{available: true}
	a.ttsSvc = fake
	if configReady {
		a.ttsProvider.Set(tts.DefaultTTSProvider)
		a.ttsKey.Set("test-relay-token")
		a.ttsBaseURL.Set("http://127.0.0.1:36100")
	} else {
		a.ttsProvider.Set(tts.DefaultTTSProvider)
		a.ttsKey.Set("") // 缺聚合服务令牌触发引导
	}
	st := a.ensureChat("s1", "会话")
	a.currentChat.Set(st)
	a.screen.Set(int(screenChat))
	m := st.addAssistant("")
	m.appendTextDelta("结论是已修复。细节在第二段。\n\n第二段内容，不进摘要。")
	m.done.Set(true)
	st.streaming.Set(false)
	return a, fake, st, m
}

func TestReadoutDefaultFullQueueAdvanceAndStop(t *testing.T) {
	a, fake, st, m := newReadoutApp(t, true)
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechPlaying {
		t.Fatalf("配置就绪后应开始朗读: mode=%v", a.speechMode.Peek())
	}
	spoken, _, _, _ := fake.counts()
	if len(spoken) != 1 || spoken[0] != "结论是已修复。" {
		t.Fatalf("第一句 = %v", spoken)
	}
	fake.mu.Lock()
	speed := fake.speeds[0]
	fake.mu.Unlock()
	if speed != speechSpeed {
		t.Fatalf("默认语速应为 %v，实际 %v", speechSpeed, speed)
	}
	fake.done(nil)
	spoken, _, _, _ = fake.counts()
	if len(spoken) != 2 || spoken[1] != "细节在第二段。" {
		t.Fatalf("第二句 = %v", spoken)
	}
	fake.done(nil)
	spoken, _, _, _ = fake.counts()
	if len(spoken) != 3 || spoken[2] != "第二段内容，不进摘要。" {
		t.Fatalf("默认应读全文（含第二段）: %v", spoken)
	}
	a.stopSpeech()
	if a.speechMode.Peek() != speechIdle || a.speechMsg.Peek() != nil {
		t.Fatal("停止后应复位")
	}
	fake.done(nil)
	spoken, _, _, stops := fake.counts()
	if len(spoken) != 3 || stops == 0 {
		t.Fatalf("停止后不应再朗读: spoken=%v stops=%d", spoken, stops)
	}
}

func TestReadoutGuideForMissingTokenAndOpenSettings(t *testing.T) {
	a, fake, st, m := newReadoutApp(t, false)
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechGuide {
		t.Fatalf("缺令牌应展开引导条，mode=%v", a.speechMode.Peek())
	}
	if spoken, _, _, _ := fake.counts(); len(spoken) != 0 {
		t.Fatalf("未配置完整不应朗读: %v", spoken)
	}
	if !strings.Contains(a.speechGuideReason.Peek(), "令牌") {
		t.Fatalf("引导原因应说明缺聚合服务令牌: %q", a.speechGuideReason.Peek())
	}

	a.ttsKey.Set("test-relay-token")
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechPlaying {
		t.Fatalf("补齐令牌后应开始朗读: mode=%v", a.speechMode.Peek())
	}
	if spoken, _, _, _ := fake.counts(); len(spoken) != 1 {
		t.Fatalf("补齐令牌后应朗读第一句: %v", spoken)
	}
	a.openTTSSettings()
	if a.screen.Peek() != int(screenMe) || a.speechMode.Peek() != speechIdle {
		t.Fatalf("去设置应跳到我的页并复位状态: screen=%v mode=%v", a.screen.Peek(), a.speechMode.Peek())
	}
}

func TestReadoutAutoStopOnSendOpenChatAndPending(t *testing.T) {
	a, fake, st, m := newReadoutApp(t, true)

	a.toggleReadout(st, m)
	a.notifyPending("s1", "需要审批", "执行命令")
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("审批到达应停止朗读")
	}

	a.toggleReadout(st, m)
	other := a.ensureChat("s2", "别的会话")
	a.openChat(other)
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("离开会话应停止朗读")
	}
	a.openChat(st)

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

func TestReadoutErrorToastAndReset(t *testing.T) {
	a, fake, st, m := newReadoutApp(t, true)
	fake.speakErr = &tts.Error{Code: tts.CodeSpeakFailed, Message: "DeepSeek：API Key 无效"}
	a.toggleReadout(st, m)
	if a.speechMode.Peek() != speechIdle {
		t.Fatal("同步失败应复位 idle")
	}
	if !strings.Contains(a.lastToast.Peek(), "API Key 无效") {
		t.Fatalf("toast 应展示可读原因，实际 %q", a.lastToast.Peek())
	}
	fake.speakErr = nil
	a.toggleReadout(st, m)
	fake.done(errors.New("网络连接中断"))
	if a.speechMode.Peek() != speechIdle || !strings.Contains(a.lastToast.Peek(), "网络连接中断") {
		t.Fatalf("异步失败应复位并提示: mode=%v toast=%q", a.speechMode.Peek(), a.lastToast.Peek())
	}
}

func TestTTSSettingsAggregatedProviderPersist(t *testing.T) {
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	if len(tts.Providers()) != 1 || tts.Providers()[0].ID != tts.ProviderAda {
		t.Fatalf("移动端应只暴露聚合服务引擎: %+v", tts.Providers())
	}

	a.ttsKey.Set("relay-token-123")
	a.ttsBaseURL.Set("http://43.142.64.87:36100")
	a.ttsVoice.Set("zh-CN-YunxiNeural")
	a.ttsModelName.Set("edge")
	a.saveTTSSettingsSilent()

	// 旧配置里遗留的直连引擎在重载时应归一到唯一的聚合服务，并保留令牌。
	raw, err := os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved mobileConfig
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	saved.TTSProvider = "deepseek"
	saved.TTSProfiles = map[string]tts.Config{
		"deepseek": {Provider: "deepseek", APIKey: "old-key", Voice: "tide"},
	}
	patched, _ := json.Marshal(saved)
	if err := os.WriteFile(a.configFile, patched, 0o600); err != nil {
		t.Fatal(err)
	}

	b := newApp()
	b.configFile = a.configFile
	b.loadConfig()
	if b.ttsProvider.Peek() != tts.ProviderAda || b.ttsKey.Peek() != "old-key" {
		t.Fatalf("旧引擎配置未归一到聚合服务: provider=%s key=%q", b.ttsProvider.Peek(), b.ttsKey.Peek())
	}
	if b.ttsVoice.Peek() != "" || b.ttsProvider.Peek() != tts.ProviderAda {
		t.Fatalf("音色应按聚合服务目录重置: voice=%q", b.ttsVoice.Peek())
	}
}

func TestTTSTokenFallsBackToRelayToken(t *testing.T) {
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.token.Set("relay-shared-token")
	if a.currentTTSConfig().APIKey != "relay-shared-token" {
		t.Fatalf("未单独填 TTS 令牌时应沿用中继令牌: %q", a.currentTTSConfig().APIKey)
	}
}

func TestReadoutButtonInMessageActions(t *testing.T) {
	a, _, st, m := newReadoutApp(t, true)
	_ = m
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	assertTouchTarget(t, tt, "复制回复", "朗读报告")
	if err := tt.Click("朗读报告"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "进入朗读", func() bool {
		_, ok := accessInfo(tt, "停止朗读")
		return ok && a.speechMode.Peek() == speechPlaying
	})
	assertTouchTarget(t, tt, "复制回复", "停止朗读")
	for _, gone := range []string{"暂停朗读", "继续朗读", "朗读全文", "切换语速", "朗读报告"} {
		if _, ok := accessInfo(tt, gone); ok {
			t.Fatalf("朗读中不应展示 %q", gone)
		}
	}
	for _, txt := range tt.Texts() {
		if txt == "复制" || txt == "朗读" || txt == "停止" || txt == "暂停" {
			t.Fatalf("消息按钮只应展示图标，不应出现文字 %q", txt)
		}
	}
	if err := tt.Click("停止朗读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "停止后朗读钮回来", func() bool {
		_, ok := accessInfo(tt, "朗读报告")
		return ok && a.speechMode.Peek() == speechIdle
	})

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
	_ = st
}

func TestReadoutSkipsContentRejectedSentenceAndContinues(t *testing.T) {
	a, fake, _, m := newReadoutApp(t, true)
	fake.speakErrByText = map[string]error{
		"第二句触发审核。": &tts.Error{Code: tts.CodeContentRejected, Message: "该句触发了 DeepSeek 内容审核"},
	}
	a.speechMsg.Set(m)
	a.speechText = "第一句正常。第二句触发审核。第三句也正常。"
	a.startSpeech()
	if a.speechMode.Peek() != speechPlaying {
		t.Fatalf("开始应为朗读中: %v", a.speechMode.Peek())
	}
	fake.done(nil) // 第一句正常播完 -> 进入第二句并同步返回审核拒绝 -> 自动跳到第三句
	// 第二句被跳过后应立即开始第三句。
	spoken, _, _, _ := fake.counts()
	if len(spoken) != 2 || spoken[0] != "第一句正常。" || spoken[1] != "第三句也正常。" {
		t.Fatalf("被审核句应跳过并续读第三句: %v", spoken)
	}
	fake.done(nil) // 第三句播完
	if a.speechMode.Peek() != speechIdle {
		t.Fatalf("全部读完应回到空闲态: %v", a.speechMode.Peek())
	}
	if !strings.Contains(a.lastToast.Peek(), "1 句") || !strings.Contains(a.lastToast.Peek(), "跳过") {
		t.Fatalf("结束应提示有 1 句被跳过: %q", a.lastToast.Peek())
	}
}
