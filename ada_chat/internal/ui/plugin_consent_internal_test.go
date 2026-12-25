package ui

// 批 G3 界面侧无头测试:待同意记录成行(重启后读文件展示)、
// consent-pending 通知让缓存失效、expansion 明细文案。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/app"
)

func consentUIApp(t *testing.T) *app.App {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	a := &app.App{
		ActiveID: 1,
		Bots:     []*app.Bot{{ID: 1, Name: "小张", State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 1, BotID: 1, Title: "会话", Updated: time.Now()}},
	}
	a.Prefs.HomeRoot = t.TempDir()
	return a
}

func writeConsentDoc(t *testing.T, a *app.App, records string) {
	t.Helper()
	path := a.BotPluginConsentFile(1)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{"version":1,"records":[` + records + `]}`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pendingRecordJSON(t *testing.T, a *app.App, id, scope string) string {
	t.Helper()
	dir := filepath.Join(a.BotPluginsDir(1), id)
	dirJSON, _ := json.Marshal(dir)
	return `{"pluginId":"` + id + `","dir":` + string(dirJSON) + `,"scope":"` + scope +
		`","name":"待同意插件","pluginVersion":"0.1.0","status":"pending",` +
		`"surface":{"host":["host"],"hostMethods":["bus.publish"]},` +
		`"expansion":["host:host","hostMethods:bus.publish","ui:host.bus.poll"]}`
}

func findRow(rows []pluginRow, id string) *pluginRow {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

// TestPluginRowsIncludeConsentPending 守住:还没装配的待同意
// 插件在列表里成行,带 expansion 明细与等级标注;这条路径只
// 读记录文件,桌面重启后同样展示。
func TestPluginRowsIncludeConsentPending(t *testing.T) {
	a := consentUIApp(t)
	writeConsentDoc(t, a, pendingRecordJSON(t, a, "dyn-card", "private"))
	u := New(a)
	rows, bot, _ := u.pluginRows()
	if bot == nil || bot.ID != 1 {
		t.Fatalf("当前机器人不符: %+v", bot)
	}
	r := findRow(rows, "dyn-card")
	if r == nil || r.Consent == nil {
		t.Fatalf("待同意插件应成行且带 Consent: %+v", rows)
	}
	if len(r.Consent.Expansion) != 3 || r.Level != levelPrivate || r.Name != "待同意插件" {
		t.Fatalf("待同意行不符: %+v consent=%+v", r, r.Consent)
	}
}

// TestConsentPendingNoticeInvalidatesCache 守住:列表打开期间
// 新申请到达(consent-pending 通知),缓存失效后新行出现,
// 不等关页重开。
func TestConsentPendingNoticeInvalidatesCache(t *testing.T) {
	a := consentUIApp(t)
	writeConsentDoc(t, a, pendingRecordJSON(t, a, "first-card", "private"))
	u := New(a)
	rows, _, _ := u.pluginRows()
	if findRow(rows, "second-card") != nil {
		t.Fatal("前置条件:second-card 还不该出现")
	}
	writeConsentDoc(t, a,
		pendingRecordJSON(t, a, "first-card", "private")+","+
			pendingRecordJSON(t, a, "second-card", "workspace"))
	u.onPluginNotice(app.PluginNotice{
		BotID: 1, Topic: app.TopicPluginConsentPending,
		PluginID: "second-card", Scope: "workspace", Status: "pending_consent",
	})
	rows, _, _ = u.pluginRows()
	r := findRow(rows, "second-card")
	if r == nil || r.Consent == nil || r.Level != levelWorkspace {
		t.Fatalf("通知后新待同意行应出现(项目层标注): %+v", r)
	}
	if u.pluginNoticeText == "" {
		t.Fatal("通知应留下结果说明")
	}
}

// TestConsentExpansionLabel 守住 expansion 明细翻成人话且
// 未知前缀不吞信息。
func TestConsentExpansionLabel(t *testing.T) {
	cases := map[string]string{
		"caps:fs.read":            "能力 fs.read",
		"host:host":               "宿主命名空间 host",
		"hostMethods:bus.publish": "宿主方法 bus.publish",
		"ui:host.bus.poll":        "界面能力 host.bus.poll",
		"assets:model":            "资产下载 model",
		"mystery:x":               "mystery:x",
	}
	for in, want := range cases {
		if got := consentExpansionLabel(in); got != want {
			t.Fatalf("consentExpansionLabel(%q)=%q, want %q", in, got, want)
		}
	}
}
