package tts

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// fakeNative 注入假的平台/原生调用/事件订阅，驱动 Controller 的会话分发。
type fakeNative struct {
	mu        sync.Mutex
	goos      string
	available bool
	speakErr  error
	calls     []string
	lastArgs  speakArgs
	spokeCh   chan speakArgs
	handlers  map[string]func([]byte)
	subs      int
}

func installFake(t *testing.T, f *fakeNative) {
	t.Helper()
	oldGOOS, oldAvail, oldCall, oldSub := currentGOOS, nativeAvailable, callNative, subscribeNative
	oldSynth := synthesizeFn
	currentGOOS = f.goos
	nativeAvailable = func() bool { return f.available }
	spokeCh := make(chan speakArgs, 16)
	f.spokeCh = spokeCh
	callNative = func(_ context.Context, method string, args any) error {
		f.mu.Lock()
		f.calls = append(f.calls, method)
		if a, ok := args.(speakArgs); ok {
			f.lastArgs = a
		}
		err := f.speakErr
		f.mu.Unlock()
		if method == "speak" {
			if err != nil {
				return err
			}
			spokeCh <- args.(speakArgs)
		}
		return nil
	}
	subscribeNative = func(name string, fn func(data []byte)) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.handlers == nil {
			f.handlers = map[string]func([]byte){}
		}
		f.handlers[name] = fn
		f.subs++
	}
	// 默认合成假实现：写一个临时文件即可，不联网。
	synthesizeFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		p := filepath.Join(outDir, testAudioName())
		if err := os.WriteFile(p, testWAV(320), 0o600); err != nil {
			return "", err
		}
		return p, nil
	}
	t.Cleanup(func() {
		currentGOOS, nativeAvailable, callNative, subscribeNative = oldGOOS, oldAvail, oldCall, oldSub
		synthesizeFn = oldSynth
	})
}

func awaitNativeSpeak(t *testing.T, f *fakeNative) speakArgs {
	t.Helper()
	select {
	case a := <-f.spokeCh:
		return a
	case <-time.After(3 * time.Second):
		t.Fatal("超时未等到原生 speak 调用")
		return speakArgs{}
	}
}

func TestAvailableOnlyAndroid(t *testing.T) {
	f := &fakeNative{goos: "windows", available: true}
	installFake(t, f)
	c := New()
	if c.Available() {
		t.Fatal("桌面预览不应可用")
	}
	currentGOOS = "android"
	if !c.Available() {
		t.Fatal("Android + 原生插件在包内应可用")
	}
	f.available = false
	if c.Available() {
		t.Fatal("原生插件不在包内不应可用")
	}
	f.available = true
	currentGOOS = "ios"
	if c.Available() {
		t.Fatal("iOS 尚未接入播放封装，应返回不可用")
	}
	var nilController *Controller
	if nilController.Available() {
		t.Fatal("nil Controller 不应可用")
	}
}

func TestSpeakValidationAndBusy(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	c := New()
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: ""}, "你好", 1, nil); err == nil {
		t.Fatal("聚合服务缺令牌应同步报 ConfigMissing")
	} else {
		var te *Error
		if !errors.As(err, &te) || te.Code != CodeConfigMissing {
			t.Fatalf("缺 Key 错误码 = %v", err)
		}
	}
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "   ", 1, nil); err == nil {
		t.Fatal("空文本应报错")
	}
	// 配置齐全：可发起合成，合成完成后才调原生 speak。
	called := false
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "你好世界", 5, func(err error) { called = true }); err != nil {
		t.Fatal(err)
	}
	args := awaitNativeSpeak(t, f)
	if args.Speed != 2 || args.Path == "" {
		t.Fatalf("原生 speak 参数不对: %+v", args)
	}
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "插队", 1, nil); err == nil {
		t.Fatal("正在朗读时应回 Busy")
	}
	f.emit("done", `{}`)
	if !called {
		t.Fatal("done 事件应触发 onDone(nil)")
	}
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "第二句", 0, func(error) {}); err != nil {
		t.Fatalf("done 后应可继续下一句: %v", err)
	}
	awaitNativeSpeak(t, f)
	c.Stop()
}

func TestSynthesisFailureCallsOnDoneAndAllowsRetry(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	synthesizeFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		return "", &Error{Code: CodeSpeakFailed, Message: "DeepSeek：API Key 无效"}
	}
	c := New()
	resCh := make(chan error, 1)
	if err := c.Speak(Config{Provider: ProviderDeepSeek, APIKey: "bad"}, "你好", 1, func(err error) { resCh <- err }); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-resCh:
		if err == nil || !containsText(err.Error(), "API Key 无效") {
			t.Fatalf("应回调合成失败原因: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超时未收到合成失败回调")
	}
	if len(f.callList()) != 0 {
		t.Fatalf("合成失败不应调原生播放: %v", f.callList())
	}
}

func TestStopCancelsInflightSynthesisAndDropsLateEvents(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	started := make(chan struct{})
	synthesizeFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	c := New()
	called := false
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "在合成时停止", 1, func(error) { called = true }); err != nil {
		t.Fatal(err)
	}
	<-started
	c.Stop()
	time.Sleep(50 * time.Millisecond)
	if called {
		t.Fatal("Stop 后不应再触发 onDone")
	}
	// 已回到可再次朗读状态（此处恢复默认快速合成桩）。
	synthesizeFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		p := filepath.Join(os.TempDir(), testAudioName())
		_ = os.WriteFile(p, testWAV(64), 0o600)
		return p, nil
	}
	if err := c.Speak(Config{Provider: ProviderAda, APIKey: "test-token", BaseURL: "http://127.0.0.1:36100"}, "再来", 1, func(error) {}); err != nil {
		t.Fatalf("Stop 后应可重试: %v", err)
	}
	awaitNativeSpeak(t, f)
	f.emit("error", `{"code":"SpeakFailed","message":"播放失败"}`)
	c.Stop()
}

func (f *fakeNative) emit(name, payload string) {
	f.mu.Lock()
	fn := f.handlers[name]
	f.mu.Unlock()
	if fn != nil {
		fn([]byte(payload))
	}
}

func (f *fakeNative) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func containsText(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

var _ = mygo.NativeError{}

var testAudioSeq int64

func testAudioName() string {
	return fmt.Sprintf("fake-tts-%d-%d.wav", time.Now().UnixNano(), atomic.AddInt64(&testAudioSeq, 1))
}

func testWAV(pcmLen int) []byte {
	out := make([]byte, 44, 44+pcmLen)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+pcmLen))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], 1)
	binary.LittleEndian.PutUint32(out[24:28], 24000)
	binary.LittleEndian.PutUint32(out[28:32], 48000)
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(pcmLen))
	return append(out, make([]byte, pcmLen)...)
}

func TestMobileExposesOnlyAggregatedProvider(t *testing.T) {
	list := Providers()
	if len(list) != 1 || list[0].ID != ProviderAda {
		t.Fatalf("移动端应只暴露聚合服务引擎，实际 %+v", list)
	}
	if ProviderByID("edge") == nil || ProviderByID("edge").ID != ProviderAda {
		t.Fatal("旧引擎 ID 应映射到聚合服务")
	}
	old := Config{Provider: "edge", APIKey: "relay-tok"}
	c := NormalizeConfig(old)
	if c.Provider != ProviderAda || c.APIKey != "relay-tok" || c.BaseURL == "" {
		t.Fatalf("旧配置归一异常: %+v", c)
	}
	if err := ValidateConfig(old); err != nil {
		t.Fatalf("旧配置应可直接归一并通过校验: %v", err)
	}
	if err := ValidateConfig(Config{Provider: ProviderAda, BaseURL: "http://127.0.0.1:36100"}); err == nil {
		t.Fatal("缺少令牌应报错")
	}
}
