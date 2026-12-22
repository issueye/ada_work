package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readDisabledSlots(t *testing.T, path string) []DisabledPluginSlot {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取偏好失败: %v", err)
	}
	var p Prefs
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("解析偏好失败: %v", err)
	}
	return p.DisabledPluginSlots
}

func TestPluginSlotTogglePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	restore := SetConfigPath(path)
	t.Cleanup(restore)

	a := New()
	if !a.PluginSlotEnabled("pet-buddy", "window.pet") {
		t.Fatal("默认应启用宠物窗口槽位")
	}
	changed, err := a.SetPluginSlotEnabled("pet-buddy", "window.pet", false)
	if err != nil || !changed {
		t.Fatalf("停用槽位应成功且有变化: changed=%v err=%v", changed, err)
	}
	if a.PluginSlotEnabled("pet-buddy", "window.pet") {
		t.Fatal("停用后槽位仍显示启用")
	}
	// 槽位停用与整个插件停用互相独立。
	if !a.PluginEnabled("pet-buddy") {
		t.Fatal("停用一个槽位不应停用整个插件")
	}
	if a.PluginSlotEnabled("pet-buddy", "chat.overlay.top_right") == false {
		t.Fatal("停用 window.pet 不应影响同一插件的其它槽位")
	}
	if got := readDisabledSlots(t, path); len(got) != 1 || got[0].PluginID != "pet-buddy" || got[0].Slot != "window.pet" {
		t.Fatalf("槽位停用未正确落盘: %+v", got)
	}
	changed, err = a.SetPluginSlotEnabled("pet-buddy", "window.pet", false)
	if err != nil || changed {
		t.Fatalf("重复停用应幂等: changed=%v err=%v", changed, err)
	}
	if b := New(); b.PluginSlotEnabled("pet-buddy", "window.pet") {
		t.Fatal("模拟重启后槽位停用状态丢失")
	}
	changed, err = a.SetPluginSlotEnabled("pet-buddy", "window.pet", true)
	if err != nil || !changed || !a.PluginSlotEnabled("pet-buddy", "window.pet") {
		t.Fatalf("重新启用槽位失败: changed=%v err=%v", changed, err)
	}
	if got := readDisabledSlots(t, path); len(got) != 0 {
		t.Fatalf("重新启用后偏好的停用表应为空: %+v", got)
	}
	if _, err := a.SetPluginSlotEnabled("", "window.pet", false); err == nil {
		t.Fatal("空插件 id 应拒绝")
	}
	if _, err := a.SetPluginSlotEnabled("pet-buddy", "", false); err == nil {
		t.Fatal("空槽位名应拒绝")
	}
}

func TestPluginSlotToggleRollsBackOnSaveFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	restore := SetConfigPath(filepath.Join(blocker, "config.json"))
	t.Cleanup(restore)

	a := New()
	changed, err := a.SetPluginSlotEnabled("pet-buddy", "window.pet", false)
	if err == nil || !changed {
		t.Fatalf("写盘失败应返回错误并报告变化: changed=%v err=%v", changed, err)
	}
	if !a.PluginSlotEnabled("pet-buddy", "window.pet") {
		t.Fatal("写盘失败后内存状态应回滚为启用")
	}
}
