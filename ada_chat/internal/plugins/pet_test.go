package plugins

import (
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// TestHostPetServices 守住 host.pet.get / host.pet.set：能力已暴露、读写走 App
// 偏好并校验形象 id，非法值原样报错且不改变当前形象。
func TestHostPetServices(t *testing.T) {
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	restore := app.SetConfigPath(filepath.Join(t.TempDir(), "config.json"))
	t.Cleanup(restore)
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
	for _, want := range []string{"host.pet.get", "host.pet.set"} {
		if !caps[want] {
			t.Fatalf("宿主应暴露 %s: %v", want, caps)
		}
	}
	got, err := h.petGet()
	if err != nil || got != app.DefaultPetStyle {
		t.Fatalf("初始形象不符: got=%q err=%v", got, err)
	}
	got, err = h.petSet(PetStyleInput{Style: "rabbit"})
	if err != nil || got != "rabbit" {
		t.Fatalf("设置 rabbit 失败: got=%q err=%v", got, err)
	}
	if a.Prefs.PetStyle != "rabbit" {
		t.Fatalf("偏好应写入 rabbit: %q", a.Prefs.PetStyle)
	}
	if _, err := h.petSet(PetStyleInput{Style: "dragon"}); err == nil {
		t.Fatal("未知形象应报错")
	}
	got, err = h.petGet()
	if err != nil || got != "rabbit" {
		t.Fatalf("非法设置后应保留 rabbit: got=%q err=%v", got, err)
	}
}
