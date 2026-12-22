package plugins

import (
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// TestHostWindowServices 守住桌面宠物窗口依赖的两个宿主服务：
// 能力已暴露、回调可注入并被调用；未注入时明确报错而不是静默成功。
func TestHostWindowServices(t *testing.T) {
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	caps := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
		caps[c] = true
	}
	for _, want := range []string{"host.window.showMain", "host.window.setPetPanel"} {
		if !caps[want] {
			t.Fatalf("宿主应暴露 %s: %v", want, caps)
		}
	}
	if _, err := h.windowShowMain(); err == nil {
		t.Fatal("未注入主窗回调时 showMain 应报错")
	}
	if _, err := h.windowSetPetPanel(PetPanelInput{Open: true}); err == nil {
		t.Fatal("未注入面板回调时 setPetPanel 应报错")
	}

	shows := 0
	var panelOpen []bool
	h.SetMainWindowHooks(
		func() { shows++ },
		func(open bool) bool { panelOpen = append(panelOpen, open); return true },
	)
	if ok, err := h.windowShowMain(); err != nil || !ok || shows != 1 {
		t.Fatalf("showMain 调用不符: ok=%v err=%v shows=%d", ok, err, shows)
	}
	if ok, err := h.windowSetPetPanel(PetPanelInput{Open: true}); err != nil || !ok {
		t.Fatalf("setPetPanel(true) 失败: ok=%v err=%v", ok, err)
	}
	if ok, err := h.windowSetPetPanel(PetPanelInput{Open: false}); err != nil || !ok {
		t.Fatalf("setPetPanel(false) 失败: ok=%v err=%v", ok, err)
	}
	if len(panelOpen) != 2 || !panelOpen[0] || panelOpen[1] {
		t.Fatalf("面板回调顺序不符: %v", panelOpen)
	}
}

func TestHostSyncPetWindowCallback(t *testing.T) {
	h := &Host{}
	// 没有桌面入口注入时应是 no-op，不能因停用槽位而 panic。
	h.SyncPetWindow()
	calls := 0
	h.SetPetWindowSync(func() { calls++ })
	h.SyncPetWindow()
	if calls != 1 {
		t.Fatalf("SyncPetWindow 应调用注入的回调一次，实际 %d", calls)
	}
}
