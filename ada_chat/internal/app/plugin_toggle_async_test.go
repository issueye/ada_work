package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func readDisabledPlugins(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取偏好失败: %v", err)
	}
	var p Prefs
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("解析偏好失败: %v", err)
	}
	return p.DisabledPlugins
}

// TestPluginTogglePersistsBeforeQueuedFrame 守住桌面异步调度下的启停时序。
// 真实窗口的 dispatch 只排队，不能把状态修改拖到下一帧：调用返回时内存、磁盘与
// 宿主紧跟着的重载都必须看到新值，否则启用会被当成仍停用而跳过，列表行随即消失。
func TestPluginTogglePersistsBeforeQueuedFrame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	restore := SetConfigPath(path)
	t.Cleanup(restore)

	a := New()
	a.Prefs.DisabledPlugins = []string{"token-weather"}
	if err := a.SavePrefs(); err != nil {
		t.Fatalf("准备停用配置失败: %v", err)
	}
	var queued []func()
	a.SetDispatch(func(fn func()) { queued = append(queued, fn) })

	changed, err := a.SetPluginEnabled("token-weather", true)
	if err != nil || !changed {
		t.Fatalf("启用应成功且有变化: changed=%v err=%v", changed, err)
	}
	if !a.PluginEnabled("token-weather") {
		t.Fatal("启用返回后内存仍显示停用，宿主重载会再次跳过")
	}
	if got := readDisabledPlugins(t, path); len(got) != 0 {
		t.Fatalf("启用返回后磁盘仍保留旧停用值: %v", got)
	}
	if b := New(); !b.PluginEnabled("token-weather") {
		t.Fatalf("模拟重启后 token-weather 仍被停用: %v", b.DisabledPluginIDs())
	}
	if len(queued) != 0 {
		t.Fatalf("启停状态应同步提交，不该排到下一帧: pending=%d", len(queued))
	}

	changed, err = a.SetPluginEnabled("token-weather", false)
	if err != nil || !changed {
		t.Fatalf("停用应成功且有变化: changed=%v err=%v", changed, err)
	}
	if a.PluginEnabled("token-weather") || !slices.Equal(readDisabledPlugins(t, path), []string{"token-weather"}) {
		t.Fatalf("停用返回后内存或磁盘仍是旧值: memory=%v disk=%v", a.DisabledPluginIDs(), readDisabledPlugins(t, path))
	}
}

// TestPluginToggleRollsBackWhenSaveFails 守住落盘失败不留下半提交的内存状态。
func TestPluginToggleRollsBackWhenSaveFails(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	restore := SetConfigPath(filepath.Join(blocker, "config.json"))
	t.Cleanup(restore)

	a := &App{Prefs: Prefs{DisabledPlugins: []string{"token-weather"}}}
	changed, err := a.SetPluginEnabled("token-weather", true)
	if err == nil || !changed {
		t.Fatalf("写盘失败应返回错误且报告已有变化: changed=%v err=%v", changed, err)
	}
	if a.PluginEnabled("token-weather") {
		t.Fatal("写盘失败后内存应恢复原停用值，不能假装已启用")
	}
}
