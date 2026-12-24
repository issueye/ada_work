package tts

import (
	"context"
	"errors"
	"sync"
	"testing"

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
	handlers  map[string]func([]byte)
	subs      int
}

func installFake(t *testing.T, f *fakeNative) {
	t.Helper()
	oldGOOS, oldAvail, oldCall, oldSub := currentGOOS, nativeAvailable, callNative, subscribeNative
	currentGOOS = f.goos
	nativeAvailable = func() bool { return f.available }
	callNative = func(_ context.Context, method string, args any) error {
		f.mu.Lock()
		f.calls = append(f.calls, method)
		if a, ok := args.(speakArgs); ok {
			f.lastArgs = a
		}
		err := f.speakErr
		f.mu.Unlock()
		if method == "speak" {
			return err
		}
		return nil
	}
	subscribeNative = func(name string, fn func([]byte)) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.handlers == nil {
			f.handlers = map[string]func([]byte){}
		}
		f.handlers[name] = fn
		f.subs++
	}
	t.Cleanup(func() {
		currentGOOS, nativeAvailable, callNative, subscribeNative = oldGOOS, oldAvail, oldCall, oldSub
	})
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

func TestAvailableOnlyOnMobileWithNativePlugin(t *testing.T) {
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
	if !c.Available() {
		t.Fatal("iOS + 原生插件在包内应可用")
	}
	var nilController *Controller
	if nilController.Available() {
		t.Fatal("nil Controller 不应可用")
	}
}

func TestSpeakUnavailableAndValidationDoNotCallNative(t *testing.T) {
	f := &fakeNative{goos: "linux", available: false}
	installFake(t, f)
	err := New().Speak("/model", "你好", 1, nil)
	var te *Error
	if !errors.As(err, &te) || te.Code != CodeUnavailable {
		t.Fatalf("桌面朗读应回 Unavailable，实际 %v", err)
	}
	currentGOOS, f.available = "android", true
	if err := New().Speak("", "你好", 1, nil); !errors.As(err, &te) || te.Code != CodeModelMissing {
		t.Fatalf("无模型目录应回 ModelMissing，实际 %v", err)
	}
	if err := New().Speak("/model", "  ", 1, nil); !errors.As(err, &te) || te.Code != CodeSpeakFailed {
		t.Fatalf("空文本应回 SpeakFailed，实际 %v", err)
	}
	if len(f.callList()) != 0 {
		t.Fatalf("校验失败不应调用原生，实际 %v", f.callList())
	}
}

func TestSpeakDoneDispatchSpeedClampAndResubscribeOnce(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	c := New()
	var dones []error
	onDone := func(err error) { dones = append(dones, err) }
	if err := c.Speak("/model", "第一句", 5, onDone); err != nil {
		t.Fatal(err)
	}
	if f.lastArgs.Speed != 2 || f.lastArgs.SID != DefaultSpeakerID || f.lastArgs.Text != "第一句" {
		t.Fatalf("speak 参数不对: %+v", f.lastArgs)
	}
	// 重复 speak 报错（不幂等静默），且不打扰进行中的句子。
	err := c.Speak("/model", "插队", 1, onDone)
	var te *Error
	if !errors.As(err, &te) || te.Code != CodeBusy {
		t.Fatalf("重复 speak 应回 Busy，实际 %v", err)
	}
	c.Pause()
	c.Resume()
	f.emit("done", `{}`)
	if len(dones) != 1 || dones[0] != nil {
		t.Fatalf("done 分发不对: %v", dones)
	}
	// done 后会话关闭：迟到事件丢弃，可以朗读下一句。
	f.emit("done", `{}`)
	if len(dones) != 1 {
		t.Fatalf("done 后的迟到事件不应分发: %v", dones)
	}
	if err := c.Speak("/model", "第二句", 0, onDone); err != nil {
		t.Fatalf("done 后应可朗读下一句: %v", err)
	}
	if f.lastArgs.Speed != 1 {
		t.Fatalf("speed 0 应按 1.0，实际 %v", f.lastArgs.Speed)
	}
	f.emit("done", `{}`)
	if len(dones) != 2 {
		t.Fatalf("第二句 done 未分发: %v", dones)
	}
	if f.subs != 2 {
		t.Fatalf("事件订阅应只订一次（done/error），实际 %d 次", f.subs)
	}
	want := []string{"speak", "pause", "resume", "speak"}
	got := f.callList()
	if len(got) != len(want) {
		t.Fatalf("原生调用 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("原生调用 = %v，期望 %v", got, want)
		}
	}
}

func TestSpeakRuntimeMissingKeepsCodeAndAllowsRetry(t *testing.T) {
	f := &fakeNative{goos: "android", available: true,
		speakErr: &mygo.NativeError{Code: CodeRuntimeMissing, Message: "sherpa-onnx 运行时未随包提供"}}
	installFake(t, f)
	c := New()
	called := false
	err := c.Speak("/model", "你好", 1, func(error) { called = true })
	var te *Error
	if !errors.As(err, &te) || te.Code != CodeRuntimeMissing {
		t.Fatalf("运行时缺失应保留 Code，实际 %v", err)
	}
	if called {
		t.Fatal("同步失败不应再调 onDone")
	}
	f.speakErr = nil
	if err := c.Speak("/model", "你好", 1, func(error) {}); err != nil {
		t.Fatalf("失败后应可重试: %v", err)
	}
	c.Stop()
}

func TestErrorEventAndStopDropsLateEvents(t *testing.T) {
	f := &fakeNative{goos: "ios", available: true}
	installFake(t, f)
	c := New()
	// 空闲时 pause/resume/stop 是空操作，不调用原生。
	c.Pause()
	c.Resume()
	c.Stop()
	if len(f.callList()) != 0 {
		t.Fatalf("空闲控制不应调用原生: %v", f.callList())
	}

	var got error
	if err := c.Speak("/model", "一句", 1, func(err error) { got = err }); err != nil {
		t.Fatal(err)
	}
	f.emit("error", `{"code":"SpeakFailed","message":"合成失败"}`)
	var te *Error
	if !errors.As(got, &te) || te.Code != CodeSpeakFailed {
		t.Fatalf("error 事件分发不对: %v", got)
	}

	called := false
	if err := c.Speak("/model", "再一句", 1, func(error) { called = true }); err != nil {
		t.Fatal(err)
	}
	c.Stop()
	f.emit("done", `{}`)
	if called {
		t.Fatal("stop 后的迟到 done 不应调 onDone")
	}
	if err := c.Speak("/model", "第三句", 1, func(error) {}); err != nil {
		t.Fatalf("stop 后应可再次朗读: %v", err)
	}
	c.Stop()
}
