package plugins

import (
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

func hostHasPluginSlot(h *Host, id, slot string) bool {
	for _, v := range h.slotViews(slot) {
		if v.Plugin == id {
			return true
		}
	}
	return false
}

// TestHostSlotDisableFiltersOnlyOneSlot 守住桌面插件槽位停用：
// 只隐藏指定的 (插件,槽位) 贡献，插件仍装载，同一插件的其它槽位仍可用，
// 重新启用后原视图马上回来；不是卸载整个插件。
func TestHostSlotDisableFiltersOnlyOneSlot(t *testing.T) {
	if builtinRoot() == "" {
		t.Skip("找不到内置插件根")
	}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	if !hostHasPluginSlot(h, "pet-buddy", SlotWindowPet) {
		t.Fatal("初始应看到 pet-buddy 的 window.pet 槽位")
	}
	if !hostHasPluginSlot(h, "pet-buddy", SlotChatOverlayTopRight) {
		t.Fatal("初始应看到 pet-buddy 的 chat.overlay.top_right 槽位")
	}
	changed, err := a.SetPluginSlotEnabled("pet-buddy", SlotWindowPet, false)
	if err != nil || !changed {
		t.Fatalf("停用 window.pet 槽位失败: changed=%v err=%v", changed, err)
	}
	if hostHasPluginSlot(h, "pet-buddy", SlotWindowPet) {
		t.Fatal("停用后 window.pet 槽位仍被 Has/slotViews 暴露")
	}
	if !hostHasPluginSlot(h, "pet-buddy", SlotChatOverlayTopRight) {
		t.Fatal("停用 window.pet 槽位不应影响同一插件的聊天浮卡槽位")
	}
	if len(h.adat.SlotViews(SlotWindowPet)) == 0 {
		t.Fatal("槽位停用不应卸载整个插件/销毁其视图")
	}
	if a.DisabledPluginIDs() != nil && len(a.DisabledPluginIDs()) != 0 {
		t.Fatalf("停用槽位不应写入整个插件停用表: %v", a.DisabledPluginIDs())
	}
	changed, err = a.SetPluginSlotEnabled("pet-buddy", SlotWindowPet, true)
	if err != nil || !changed || !hostHasPluginSlot(h, "pet-buddy", SlotWindowPet) {
		t.Fatalf("重新启用槽位失败: changed=%v err=%v", changed, err)
	}
}
