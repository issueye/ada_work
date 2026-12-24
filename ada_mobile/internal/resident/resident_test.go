package resident

import (
	"context"
	"sync"
	"testing"
	"time"
)

func waitSignal[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatalf("等待 %s 超时", what)
		var zero T
		return zero
	}
}

func TestControllerDesktopHoldsPowerOnceAndReleases(t *testing.T) {
	oldGOOS, oldHold := currentGOOS, holdKeepAwake
	currentGOOS = "windows"
	started := make(chan string, 8)
	released := make(chan struct{}, 8)
	holdKeepAwake = func(reason string) func() {
		started <- reason
		var once sync.Once
		return func() { once.Do(func() { released <- struct{}{} }) }
	}
	defer func() { currentGOOS, holdKeepAwake = oldGOOS, oldHold }()

	c := New("A哒正在后台保持连接", "保持连接", "A哒后台常驻测试")
	c.Enable()
	c.Enable()
	if got := waitSignal(t, started, "KeepRunning 申请"); got != "A哒后台常驻测试" {
		t.Fatalf("KeepRunning 原因 = %q", got)
	}
	select {
	case <-started:
		t.Fatal("重复 Enable 不应重复持有 KeepRunning")
	case <-time.After(40 * time.Millisecond):
	}
	c.Disable()
	c.Disable()
	waitSignal(t, released, "KeepRunning 释放")
	select {
	case <-released:
		t.Fatal("重复 Disable 不应重复释放")
	case <-time.After(40 * time.Millisecond):
	}
	// 手动断开后再次连接可以重新申请。
	c.Enable()
	waitSignal(t, started, "再次申请 KeepRunning")
	c.Disable()
	waitSignal(t, released, "再次释放 KeepRunning")
}

func TestControllerAndroidStartsRefreshesAndStops(t *testing.T) {
	oldGOOS, oldCall := currentGOOS, callNative
	currentGOOS = "android"
	calls := make(chan string, 16)
	callNative = func(_ context.Context, method string, args any) error {
		calls <- method
		return nil
	}
	defer func() { currentGOOS, callNative = oldGOOS, oldCall }()

	c := New("A哒正在后台保持连接", "通知正文", "reason")
	c.Enable()
	if got := waitSignal(t, calls, "Android start"); got != "start" {
		t.Fatalf("首次应调用 start，实际 %q", got)
	}
	// 回到前台再次 Enable：即便已申请，也重新下发 start 以刷新可能被系统回收的前台服务。
	c.Enable()
	if got := waitSignal(t, calls, "Android 刷新 start"); got != "start" {
		t.Fatalf("回前台应重新调用 start，实际 %q", got)
	}
	c.Disable()
	if got := waitSignal(t, calls, "Android stop"); got != "stop" {
		t.Fatalf("Disable 应调用 stop，实际 %q", got)
	}
	c.Disable()
	if got := waitSignal(t, calls, "重复停止"); got != "stop" {
		t.Fatalf("Android 停止是幂等的系统调用，实际 %q", got)
	}
}

func TestControllerStopDuringAndroidStartDoesNotLeaveService(t *testing.T) {
	oldGOOS, oldCall := currentGOOS, callNative
	currentGOOS = "android"
	entered := make(chan struct{})
	unblock := make(chan struct{})
	calls := make(chan string, 8)
	callNative = func(_ context.Context, method string, _ any) error {
		calls <- method
		if method == "start" {
			close(entered)
			<-unblock
		}
		return nil
	}
	defer func() { currentGOOS, callNative = oldGOOS, oldCall }()
	c := New("t", "x", "r")
	c.Enable()
	<-entered
	c.Disable()
	close(unblock)
	var got []string
	for i := 0; i < 3; i++ {
		select {
		case m := <-calls:
			got = append(got, m)
		case <-time.After(3 * time.Second):
			t.Fatalf("等待调用超时: %v", got)
		}
	}
	// 第一个 start 仍在途时 Disable 会先发一个 stop；start 返回后发现已禁用会再补一个 stop。
	if got[0] != "start" || got[len(got)-1] != "stop" {
		t.Fatalf("停止与启动竞态后最终必须是 stop，实际 %v", got)
	}
}
