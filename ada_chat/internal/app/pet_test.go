package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPetStyleDefaultsAndPersistence 守住宠物形象的默认值、白名单校验与写入偏好文件。
func TestPetStyleDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	restore := SetConfigPath(cfg)
	t.Cleanup(restore)

	a := &App{}
	if got := a.CurrentPetStyle(); got != DefaultPetStyle {
		t.Fatalf("默认形象应为 %s，实际 %q", DefaultPetStyle, got)
	}
	// 旧配置里的未知值也要回落默认，不把坏数据透给插件。
	a.Prefs.PetStyle = "unknown"
	if got := a.CurrentPetStyle(); got != DefaultPetStyle {
		t.Fatalf("非法值应回落默认，实际 %q", got)
	}
	if err := a.SetPetStyle("dog"); err != nil {
		t.Fatalf("设置 dog 失败: %v", err)
	}
	if a.CurrentPetStyle() != "dog" || a.Prefs.PetStyle != "dog" {
		t.Fatalf("设置后形象不符: %q", a.Prefs.PetStyle)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	if !strings.Contains(string(data), `"petStyle": "dog"`) {
		t.Fatalf("配置应持久化 petStyle: %s", data)
	}
	if err := a.SetPetStyle("robot"); err == nil {
		t.Fatal("未知形象应报错")
	}
	if a.Prefs.PetStyle != "dog" {
		t.Fatalf("失败后应保留原形象: %q", a.Prefs.PetStyle)
	}
}
