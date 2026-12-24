package main

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_mobile/internal/voice"
)

// fakeDictation 是 dictationService 的内存替身：记录调用，测试手动驱动
// partial/final/error 回调。started 在每次 StartDictation 时发信号，
// 因为 toggleDictation 在 goroutine 里启动（生产要等权限弹窗）。
type fakeDictation struct {
	mu        sync.Mutex
	available bool
	startErr  error
	handlers  voice.Handlers
	starts    int
	stops     int
	cancels   int
	started   chan struct{}
}

func newFakeDictation() *fakeDictation {
	return &fakeDictation{available: true, started: make(chan struct{}, 8)}
}

func (f *fakeDictation) Available() bool { return f.available }

func (f *fakeDictation) StartDictation(h voice.Handlers) error {
	f.mu.Lock()
	f.handlers = h
	f.starts++
	err := f.startErr
	f.mu.Unlock()
	f.started <- struct{}{}
	return err
}

func (f *fakeDictation) StopDictation() {
	f.mu.Lock()
	f.stops++
	f.mu.Unlock()
}

func (f *fakeDictation) CancelDictation() {
	f.mu.Lock()
	f.cancels++
	f.mu.Unlock()
}

func (f *fakeDictation) waitStarted(t *testing.T) voice.Handlers {
	t.Helper()
	select {
	case <-f.started:
	case <-time.After(3 * time.Second):
		t.Fatal("等待听写启动超时")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handlers
}

func (f *fakeDictation) counts() (starts, stops, cancels int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops, f.cancels
}

func newDictationApp(t *testing.T) (*app, *fakeDictation, *chatState) {
	t.Helper()
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	fake := newFakeDictation()
	a.dictation = fake
	st := a.ensureChat("s1", "会话")
	a.currentChat.Set(st)
	a.screen.Set(int(screenChat))
	return a, fake, st
}

func TestAppendDictation(t *testing.T) {
	cases := []struct{ base, text, want string }{
		{"", "你好", "你好"},
		{"已有草稿", "你好", "已有草稿 你好"},
		{"已有草稿 ", "你好", "已有草稿 你好"},
		{"已有草稿。", "你好", "已有草稿。你好"},
		{"已有草稿，", "你好", "已有草稿，你好"},
		{"hello", "world", "hello world"},
		{"hello.", "world", "hello.world"},
		{"已有草稿", "，继续", "已有草稿，继续"},
		{"已有草稿", "  ", "已有草稿"},
		{"", "  你好  ", "你好"},
	}
	for _, c := range cases {
		if got := appendDictation(c.base, c.text); got != c.want {
			t.Errorf("appendDictation(%q, %q) = %q，期望 %q", c.base, c.text, got, c.want)
		}
	}
}

func TestDictationPartialFinalFillsDraftWithoutSending(t *testing.T) {
	a, fake, st := newDictationApp(t)
	st.draft.Set("已有草稿")
	a.toggleDictation(st)
	h := fake.waitStarted(t)
	if !a.dictating.Peek() {
		t.Fatal("开始听写后 dictating 应为 true")
	}
	h.OnPartial("你好")
	if got := st.draft.Peek(); got != "已有草稿 你好" {
		t.Fatalf("partial 后草稿 = %q", got)
	}
	// partial 是整句最新文本，以同一基线替换，不累积。
	h.OnPartial("你好世界")
	if got := st.draft.Peek(); got != "已有草稿 你好世界" {
		t.Fatalf("第二次 partial 后草稿 = %q", got)
	}
	h.OnFinal("你好世界。")
	if got := st.draft.Peek(); got != "已有草稿 你好世界。" {
		t.Fatalf("final 后草稿 = %q", got)
	}
	if a.dictating.Peek() {
		t.Fatal("final 后 dictating 应复位")
	}
	// 只进草稿：不产生用户消息、不入离线队列，并已记入落盘表。
	if len(st.messages.Peek()) != 0 || len(a.outbox.Peek()) != 0 {
		t.Fatal("听写结果不应自动发送或入队")
	}
	if got := a.drafts[draftKey(a.activeBot.Peek(), "s1")]; got != "已有草稿 你好世界。" {
		t.Fatalf("final 后草稿应落盘，实际 %q", got)
	}
}

func TestDictationStopWaitsFinal(t *testing.T) {
	a, fake, st := newDictationApp(t)
	a.toggleDictation(st)
	h := fake.waitStarted(t)
	h.OnPartial("说到一半")
	// 听写中再点麦克风：请求停止，等 final 回来才复位。
	a.toggleDictation(st)
	if _, stops, _ := fake.counts(); stops != 1 {
		t.Fatalf("第二次点按应 StopDictation 一次，实际 %d", stops)
	}
	if !a.dictating.Peek() {
		t.Fatal("stop 后 final 未回时 dictating 应保持")
	}
	h.OnFinal("说到一半就停")
	if a.dictating.Peek() || st.draft.Peek() != "说到一半就停" {
		t.Fatalf("final 后状态/草稿不对: dictating=%v draft=%q", a.dictating.Peek(), st.draft.Peek())
	}
}

func TestDictationErrorToastsAndKeepsPartial(t *testing.T) {
	a, fake, st := newDictationApp(t)
	a.toggleDictation(st)
	h := fake.waitStarted(t)
	h.OnPartial("已经说的")
	h.OnError(&voice.Error{Code: voice.CodeNetwork, Message: "语音识别网络不可用"})
	if a.dictating.Peek() {
		t.Fatal("error 后 dictating 应复位")
	}
	if got := st.draft.Peek(); got != "已经说的" {
		t.Fatalf("error 后应保留 partial 草稿，实际 %q", got)
	}
	if got := a.lastToast.Peek(); got != "语音输入失败：语音识别网络不可用" {
		t.Fatalf("error toast = %q", got)
	}
}

func TestDictationStartFailuresToastActionableText(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{voice.CodePermissionDenied, "请去系统设置开启麦克风与语音识别权限"},
		{voice.CodeNoService, "当前设备没有可用的语音识别服务"},
		{voice.CodeStartFailed, "语音输入失败：启动失败"},
	}
	for _, c := range cases {
		a, fake, st := newDictationApp(t)
		fake.startErr = &voice.Error{Code: c.code, Message: "启动失败"}
		// 启动失败在 goroutine 里经 postRun 回 UI 线程；无窗口时 postRun
		// 会在 goroutine 直写信号与测试读信号竞态。改成队列，测试线程 drain，
		// 与生产 post 到 UI 线程的语义一致。
		var mu sync.Mutex
		var queued []func()
		a.setPost(func(fn func()) {
			mu.Lock()
			queued = append(queued, fn)
			mu.Unlock()
		})
		a.toggleDictation(st)
		fake.waitStarted(t)
		deadline := time.Now().Add(3 * time.Second)
		for {
			mu.Lock()
			n := len(queued)
			mu.Unlock()
			if n > 0 || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		mu.Lock()
		fns := queued
		queued = nil
		mu.Unlock()
		if len(fns) == 0 {
			t.Fatalf("%s 启动失败未回 UI 线程", c.code)
		}
		for _, fn := range fns {
			fn()
		}
		if a.dictating.Peek() {
			t.Fatalf("%s 启动失败后 dictating 未复位", c.code)
		}
		if got := a.lastToast.Peek(); !strings.Contains(got, c.want) {
			t.Fatalf("%s toast = %q，应包含 %q", c.code, got, c.want)
		}
	}
}

func TestDictationSendCancelsAndLateFinalDropped(t *testing.T) {
	a, fake, st := newDictationApp(t)
	a.toggleDictation(st)
	h := fake.waitStarted(t)
	h.OnPartial("发出去的话")
	// 未连接时发送进离线队列；发送前必须先取消听写。
	a.send()
	if _, _, cancels := fake.counts(); cancels != 1 {
		t.Fatalf("发送前应 CancelDictation 一次，实际 %d", cancels)
	}
	if a.dictating.Peek() {
		t.Fatal("发送后 dictating 应复位")
	}
	if len(a.outbox.Peek()) != 1 {
		t.Fatalf("应入离线队列一条，实际 %d", len(a.outbox.Peek()))
	}
	// 迟到 final 不复活已发送草稿。
	h.OnFinal("发出去的话。")
	if got := st.draft.Peek(); got != "" {
		t.Fatalf("迟到 final 不应写回草稿，实际 %q", got)
	}
}

func TestDictationOpenOtherSessionCancels(t *testing.T) {
	a, fake, st := newDictationApp(t)
	a.toggleDictation(st)
	h := fake.waitStarted(t)
	h.OnPartial("留在原会话")
	other := a.ensureChat("s2", "另一个会话")
	a.openChat(other)
	if _, _, cancels := fake.counts(); cancels != 1 {
		t.Fatalf("离开会话应 CancelDictation 一次，实际 %d", cancels)
	}
	if a.dictating.Peek() {
		t.Fatal("离开会话后 dictating 应复位")
	}
	h.OnFinal("不该串过来")
	if got := other.draft.Peek(); got != "" {
		t.Fatalf("迟到 final 不应串到新会话，实际 %q", got)
	}
	if got := st.draft.Peek(); got != "留在原会话" {
		t.Fatalf("原会话 partial 应保留，实际 %q", got)
	}
}

func TestDictationHintAndroidVendorNote(t *testing.T) {
	old := dictationPlatform
	defer func() { dictationPlatform = old }()
	dictationPlatform = "android"
	if hint := dictationHint(); !strings.Contains(hint, "识别可能由手机厂商服务处理") ||
		!strings.Contains(hint, "不会自动发送") {
		t.Fatalf("Android 听写提示应明示厂商服务与不自动发送: %q", hint)
	}
	dictationPlatform = "ios"
	if hint := dictationHint(); strings.Contains(hint, "厂商") {
		t.Fatalf("iOS 提示不应提厂商服务: %q", hint)
	}
}

// TestDictationComposerMicButton 覆盖 composer 接线：可用时麦克风钮
// 44×44 展示、点按进入听写并显示提示行、final 后复位；未注入
// （桌面预览口径）时入口隐藏。
func TestDictationComposerMicButton(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", UpdatedAt: time.Now(), BotID: 1})
	a := newTestApp(t, fake)
	dict := newFakeDictation()
	a.dictation = dict
	st := a.ensureChat("s1", "旧对话")
	a.openChat(st)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	assertTouchTarget(t, tt, "开始语音输入", "发送")
	if _, ok := accessInfo(tt, "停止语音输入"); ok {
		t.Fatal("未听写时不应有停止语音输入钮")
	}
	if err := tt.Click("开始语音输入"); err != nil {
		t.Fatal(err)
	}
	h := dict.waitStarted(t)
	waitUntil(t, tt, "进入听写", func() bool {
		_, ok := accessInfo(tt, "停止语音输入")
		return ok && hasTextContaining(tt, "正在聆听")
	})
	assertTouchTarget(t, tt, "停止语音输入")
	h.OnPartial("界面听写")
	waitUntil(t, tt, "partial 进草稿", func() bool { return st.draft.Peek() == "界面听写" })
	h.OnFinal("界面听写。")
	waitUntil(t, tt, "final 后复位", func() bool {
		_, ok := accessInfo(tt, "开始语音输入")
		return ok && !a.dictating.Peek() && st.draft.Peek() == "界面听写。"
	})
	if hasTextContaining(tt, "正在聆听") {
		t.Fatal("final 后聆听提示应消失")
	}

	// 未注入 dictation（桌面预览）时麦克风入口隐藏。
	a2 := newTestApp(t, newFakeTransport(control.SessionInfo{ID: "s1", Title: "旧对话", BotID: 1}))
	a2.openChat(a2.ensureChat("s1", "旧对话"))
	tt2 := ui.NewTesterWith(a2.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt2.Close()
	tt2.Frame()
	if _, ok := accessInfo(tt2, "开始语音输入"); ok {
		t.Fatal("dictation 未注入时不应展示麦克风钮")
	}
	assertTouchTarget(t, tt2, "发送")
}
