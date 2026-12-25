package ui

// 常规设置里的「leader 监听」页:阈值/冷却/配额保存进 Prefs 后立即重启监听循环，
// 不要求重启整个应用；非法数字保持弹窗打开并在字段上报错。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

func TestSettingsWatchFieldsSaveAndReload(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.onboardActive = false
	u.settingsTab = settingsTabWatch
	// 先让监听循环以旧配置运行，下面保存才能验证「立即重载」。
	a.StartWatchLoop(a.WatchConfig())
	tt := mui.NewTester(u.Root, 980, 880)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{
		"leader 监听", "启用监听", "无活动提醒(分钟)", "长任务提醒(分钟)",
		"同一任务冷却(分钟)", "每任务每小时提醒上限(条)", "每个任务每小时最多提醒多少条，各任务独立计算", "当前生效：",
	} {
		if _, ok := tt.Find(want); !ok && !tt.HasText(want) {
			t.Fatalf("leader 监听设置缺少 %q: %v", want, tt.Texts())
		}
	}
	shotSettings(t, tt, "settings-team-watch.png")

	u.watchIdleDraft = "1440"
	u.watchLongDraft = "5"
	u.watchCooldownDraft = "5"
	u.watchMaxDraft = "12"
	tt.Frame() // 重画后标题栏才会从「返回对话」切换为「保存并返回」。
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.settingsPageOpen {
		t.Fatal("保存成功后设置页应关闭")
	}
	if a.Prefs.WatchIdleMinutes != 1440 || a.Prefs.WatchLongMinutes != 5 ||
		a.Prefs.WatchCooldownMinutes != 5 || a.Prefs.WatchMaxPerHour != 12 ||
		a.Prefs.WatchOff {
		t.Fatalf("leader 监听偏好没有保存: %+v", a.Prefs)
	}

	// WatchSettings 在保存前是旧值；保存后立即重载为新值，证明设置即时生效。
	cfg := a.WatchSettings()
	if !cfg.Enabled || cfg.IdleAlert != 24*time.Hour || cfg.LongAlert != 5*time.Minute ||
		cfg.Cooldown != 5*time.Minute || cfg.MaxPerHour != 12 {
		t.Fatalf("保存后应立即重载监听配置: %+v", cfg)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("读取偏好文件失败: %v", err)
	}
	var saved app.Prefs
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("偏好文件不是合法 JSON: %v", err)
	}
	if saved.WatchLongMinutes != 5 || saved.WatchCooldownMinutes != 5 ||
		saved.WatchMaxPerHour != 12 || saved.WatchIdleMinutes != 1440 {
		t.Fatalf("leader 监听设置没有落盘: %+v", saved)
	}
}

func TestSettingsWatchRejectsOutOfRange(t *testing.T) {
	u, _, _ := settingsApp(t)
	u.settingsTab = settingsTabWatch
	u.watchLongDraft = "0"
	tt := mui.NewTester(u.Root, 980, 880)
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !u.settingsPageOpen {
		t.Fatal("非法监听阈值应保持设置页打开")
	}
	if !tt.HasText("长任务提醒填 1–1440") {
		t.Fatalf("应在长任务阈值字段上报错: %v", tt.Texts())
	}
}

func TestSettingsWatchDisableTakesEffect(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabWatch
	a.StartWatchLoop(a.WatchConfig())
	u.watchOnDraft = false
	tt := mui.NewTester(u.Root, 980, 880)
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !a.Prefs.WatchOff || a.WatchSettings().Enabled {
		t.Fatalf("关闭监听保存后应立即停用: prefs=%+v cfg=%+v", a.Prefs, a.WatchSettings())
	}
}
