package voice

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
	startErr  error
	calls     []string
	handlers  map[string]func([]byte)
	subs      int
}

func installFake(t *testing.T, f *fakeNative) {
	t.Helper()
	oldGOOS, oldAvail, oldCall, oldSub := currentGOOS, nativeAvailable, callNative, subscribeNative
	currentGOOS = f.goos
	nativeAvailable = func() bool { return f.available }
	callNative = func(_ context.Context, method string, _ any) error {
		f.mu.Lock()
		f.calls = append(f.calls, method)
		err := f.startErr
		f.mu.Unlock()
		if method == "start" {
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

func TestStartUnavailableDoesNotCallNative(t *testing.T) {
	f := &fakeNative{goos: "linux", available: false}
	installFake(t, f)
	err := New().StartDictation(Handlers{})
	var ve *Error
	if !errors.As(err, &ve) || ve.Code != CodeUnavailable {
		t.Fatalf("桌面启动应回 Unavailable，实际 %v", err)
	}
	if len(f.callList()) != 0 {
		t.Fatalf("不可用时不应调用原生，实际 %v", f.callList())
	}
}

func TestPartialFinalDispatchAndResubscribeOnce(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	c := New()
	var partials []string
	var final string
	h := Handlers{
		OnPartial: func(text string) { partials = append(partials, text) },
		OnFinal:   func(text string) { final = text },
	}
	if err := c.StartDictation(h); err != nil {
		t.Fatal(err)
	}
	// 重复 start 报错（不幂等静默），且不打扰进行中的会话。
	err := c.StartDictation(h)
	var ve *Error
	if !errors.As(err, &ve) || ve.Code != CodeBusy {
		t.Fatalf("重复 start 应回 Busy，实际 %v", err)
	}
	f.emit("partial", `{"text":"你好"}`)
	f.emit("partial", `{"text":"你好世界"}`)
	f.emit("final", `{"text":"你好世界。"}`)
	if len(partials) != 2 || partials[1] != "你好世界" || final != "你好世界。" {
		t.Fatalf("partial/final 分发不对: partials=%v final=%q", partials, final)
	}
	// final 后会话关闭：迟到事件丢弃，可以开始下一次听写。
	f.emit("partial", `{"text":"迟到"}`)
	if len(partials) != 2 {
		t.Fatalf("final 后的迟到 partial 不应分发: %v", partials)
	}
	if err := c.StartDictation(h); err != nil {
		t.Fatalf("final 后应可再次听写: %v", err)
	}
	f.emit("final", `{"text":"第二句"}`)
	if final != "第二句" {
		t.Fatalf("第二次 final = %q", final)
	}
	// 两次会话只订一次事件（partial/final/error 共 3 个）。
	if f.subs != 3 {
		t.Fatalf("事件订阅应只订一次，实际 %d 次", f.subs)
	}
	if got := f.callList(); len(got) != 2 || got[0] != "start" || got[1] != "start" {
		t.Fatalf("原生调用 = %v", got)
	}
}

func TestStartNativeFailureKeepsCodeAndAllowsRetry(t *testing.T) {
	f := &fakeNative{goos: "ios", available: true,
		startErr: &mygo.NativeError{Code: CodePermissionDenied, Message: "麦克风权限被拒绝"}}
	installFake(t, f)
	c := New()
	err := c.StartDictation(Handlers{})
	var ve *Error
	if !errors.As(err, &ve) || ve.Code != CodePermissionDenied {
		t.Fatalf("原生权限错误应保留 Code，实际 %v", err)
	}
	f.startErr = nil
	if err := c.StartDictation(Handlers{}); err != nil {
		t.Fatalf("启动失败后应可重试: %v", err)
	}
	c.CancelDictation()
}

func TestErrorEventDispatchAndClose(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	c := New()
	var got *Error
	if err := c.StartDictation(Handlers{OnError: func(err *Error) { got = err }}); err != nil {
		t.Fatal(err)
	}
	f.emit("error", `{"code":"NoService","message":"当前设备没有可用的语音识别服务"}`)
	if got == nil || got.Code != CodeNoService {
		t.Fatalf("error 事件分发不对: %v", got)
	}
	if err := c.StartDictation(Handlers{}); err != nil {
		t.Fatalf("error 后应可再次听写: %v", err)
	}
	c.CancelDictation()
}

func TestStopWaitsFinalCancelDropsLateEvents(t *testing.T) {
	f := &fakeNative{goos: "android", available: true}
	installFake(t, f)
	c := New()
	// 空闲时 stop/cancel 是空操作，不调用原生。
	c.StopDictation()
	c.CancelDictation()
	if len(f.callList()) != 0 {
		t.Fatalf("空闲 stop/cancel 不应调用原生: %v", f.callList())
	}

	var final string
	if err := c.StartDictation(Handlers{OnFinal: func(text string) { final = text }}); err != nil {
		t.Fatal(err)
	}
	c.StopDictation()
	// stop 后 final 仍要分发（stopListening 的收尾）。
	f.emit("final", `{"text":"停下后的话"}`)
	if final != "停下后的话" {
		t.Fatalf("stop 后 final = %q", final)
	}

	if err := c.StartDictation(Handlers{OnFinal: func(text string) { final = text }}); err != nil {
		t.Fatal(err)
	}
	c.CancelDictation()
	f.emit("final", `{"text":"不该出现"}`)
	if final != "停下后的话" {
		t.Fatalf("cancel 后的迟到 final 不应分发，final = %q", final)
	}
	if err := c.StartDictation(Handlers{}); err != nil {
		t.Fatalf("cancel 后应可再次听写: %v", err)
	}
	c.CancelDictation()
	want := []string{"start", "stop", "start", "cancel", "start", "cancel"}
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
