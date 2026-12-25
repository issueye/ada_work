package app

// 批 G3 桌面侧 consent 与激活通知的无头测试:记录读写格式与
// 机器人进程 G2 的解析口径兼容、待同意读文件展示、同意/拒绝
// 写回、挡板判定、bus 宿主识别(不依赖 UI 插件订阅)。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/bus"
)

// g2Surface/g2Record/g2File 镜像机器人进程
// ada_go/platform/assemble/consent.go 的记录 schema 与 load()
// 校验口径(version=1、status 词表):桌面写回的文件必须能被
// 那边原样读。桌面不 import 装配实现,所以在测试里镜像断言。
type g2Surface struct {
	Caps           []string          `json:"caps,omitempty"`
	Host           []string          `json:"host,omitempty"`
	HostMethods    []string          `json:"hostMethods,omitempty"`
	UICapabilities []string          `json:"uiCapabilities,omitempty"`
	Assets         []json.RawMessage `json:"assets,omitempty"`
}

type g2Record struct {
	PluginID        string     `json:"pluginId"`
	Dir             string     `json:"dir"`
	Scope           string     `json:"scope"`
	Name            string     `json:"name,omitempty"`
	PluginVersion   string     `json:"pluginVersion,omitempty"`
	Status          string     `json:"status"`
	Surface         g2Surface  `json:"surface"`
	ApprovedSurface *g2Surface `json:"approvedSurface,omitempty"`
	Expansion       []string   `json:"expansion,omitempty"`
	RequestedAt     string     `json:"requestedAt,omitempty"`
	DecidedAt       string     `json:"decidedAt,omitempty"`
	DecidedBy       string     `json:"decidedBy,omitempty"`
	Note            string     `json:"note,omitempty"`
}

type g2File struct {
	Version int        `json:"version"`
	Records []g2Record `json:"records"`
}

func parseAsG2(t *testing.T, path string) g2File {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读记录文件失败: %v", err)
	}
	var f g2File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("G2 口径解析失败: %v\n%s", err, raw)
	}
	if f.Version != 1 {
		t.Fatalf("version=%d,G2 只认 1", f.Version)
	}
	for _, r := range f.Records {
		switch r.Status {
		case "pending", "approved", "rejected":
		default:
			t.Fatalf("状态 %q 不在 G2 词表内", r.Status)
		}
	}
	return f
}

func consentTestApp(t *testing.T) (*App, string) {
	t.Helper()
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张", State: BotRunning}}}
	a.Prefs.HomeRoot = t.TempDir()
	pluginDir := filepath.Join(a.BotPluginsDir(1), "fullstack-check")
	path := a.BotPluginConsentFile(1)
	if want := filepath.Join(a.BotDataDir(1), "plugin-consent.json"); path != want {
		t.Fatalf("consent 文件路径=%s,应为 BotDataDir 下的 %s", path, want)
	}
	// 机器人进程写的 pending 记录(§5.3 示例形状)。
	doc := `{
  "version": 1,
  "records": [{
    "pluginId": "fullstack-check",
    "dir": ` + jsonString(pluginDir) + `,
    "scope": "private",
    "name": "检查面板示例",
    "pluginVersion": "0.1.0",
    "status": "pending",
    "surface": {"host": ["host"], "hostMethods": ["bus.publish"],
                "uiCapabilities": ["host.bus.poll", "host.bus.subscribe"]},
    "approvedSurface": null,
    "expansion": ["host:host", "hostMethods:bus.publish",
                  "ui:host.bus.poll", "ui:host.bus.subscribe"],
    "requestedAt": "2026-12-25T16:37:59+08:00",
    "decidedAt": "", "decidedBy": "", "note": ""
  }]
}
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return a, pluginDir
}

func jsonString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// TestPluginConsentPendingFromFile 守住:待同意项读记录文件
// 展示(桌面重启后仍在,不只靠事件),expansion 明细齐全。
func TestPluginConsentPendingFromFile(t *testing.T) {
	a, pluginDir := consentTestApp(t)
	pending, err := a.PluginConsentPending(1)
	if err != nil {
		t.Fatalf("读待同意失败: %v", err)
	}
	if len(pending) != 1 || pending[0].PluginID != "fullstack-check" ||
		pending[0].Dir != pluginDir || len(pending[0].Expansion) != 4 {
		t.Fatalf("待同意项不符: %+v", pending)
	}
	if blocked, _ := a.PluginConsentBlocked("fullstack-check", pluginDir); !blocked {
		t.Fatal("pending 记录应挡住桌面挂载")
	}
}

// TestPluginConsentApproveWriteback 守住同意写回:G2 口径能读,
// approvedSurface=surface、expansion 清空、decidedBy=desktop。
func TestPluginConsentApproveWriteback(t *testing.T) {
	a, pluginDir := consentTestApp(t)
	if err := a.DecidePluginConsent(1, "fullstack-check", pluginDir, true); err != nil {
		t.Fatalf("同意写回失败: %v", err)
	}
	f := parseAsG2(t, a.BotPluginConsentFile(1))
	if len(f.Records) != 1 {
		t.Fatalf("记录数=%d", len(f.Records))
	}
	r := f.Records[0]
	if r.Status != "approved" || r.DecidedBy != "desktop" || len(r.Expansion) != 0 {
		t.Fatalf("同意记录不符: %+v", r)
	}
	if r.ApprovedSurface == nil || len(r.ApprovedSurface.HostMethods) != 1 ||
		r.ApprovedSurface.HostMethods[0] != "bus.publish" ||
		len(r.ApprovedSurface.UICapabilities) != 2 {
		t.Fatalf("approvedSurface 应等于被同意的 surface: %+v", r.ApprovedSurface)
	}
	if _, err := time.Parse(time.RFC3339, r.DecidedAt); err != nil {
		t.Fatalf("decidedAt 应为 RFC3339: %q", r.DecidedAt)
	}
	if pending, _ := a.PluginConsentPending(1); len(pending) != 0 {
		t.Fatalf("同意后不应再有待同意项: %+v", pending)
	}
	if blocked, _ := a.PluginConsentBlocked("fullstack-check", pluginDir); blocked {
		t.Fatal("已同意不应再挡住挂载")
	}
	// 已决定过的记录不能再改。
	if err := a.DecidePluginConsent(1, "fullstack-check", pluginDir, false); err == nil {
		t.Fatal("重复决定应明示错误")
	}
}

// TestPluginConsentRejectWriteback 守住拒绝写回:保留被拒绝的
// surface 与 approvedSurface,挡板继续挡。
func TestPluginConsentRejectWriteback(t *testing.T) {
	a, pluginDir := consentTestApp(t)
	if err := a.DecidePluginConsent(1, "fullstack-check", pluginDir, false); err != nil {
		t.Fatalf("拒绝写回失败: %v", err)
	}
	r := parseAsG2(t, a.BotPluginConsentFile(1)).Records[0]
	if r.Status != "rejected" || r.DecidedBy != "desktop" ||
		len(r.Surface.HostMethods) != 1 || r.ApprovedSurface != nil {
		t.Fatalf("拒绝记录不符: %+v", r)
	}
	if blocked, reason := a.PluginConsentBlocked("fullstack-check", pluginDir); !blocked ||
		!strings.Contains(reason, "拒绝") {
		t.Fatalf("已拒绝应继续挡住挂载: blocked=%v reason=%q", blocked, reason)
	}
}

// TestPluginConsentCorruptFailsClosed 守住记录损坏明示且挡板
// fail-closed,不静默当成没有申请。
func TestPluginConsentCorruptFailsClosed(t *testing.T) {
	a, pluginDir := consentTestApp(t)
	if err := os.WriteFile(a.BotPluginConsentFile(1), []byte("{坏了"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PluginConsentPending(1); err == nil {
		t.Fatal("损坏记录应明示错误")
	}
	if blocked, _ := a.PluginConsentBlocked("fullstack-check", pluginDir); !blocked {
		t.Fatal("记录损坏应 fail-closed 挡住挂载")
	}
}

// TestBusPluginNoticeHostHook 守住宿主在 bus publish 处理里
// 识别激活/待同意主题(不依赖 UI 插件订阅),且 UI 插件发布
// 同一主题不触发(防冒充)。
func TestBusPluginNoticeHostHook(t *testing.T) {
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "小张", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1, Title: "会话", Updated: time.Now()}},
	)
	var got []PluginNotice
	a.SetPluginNoticeHook(func(n PluginNotice) { got = append(got, n) })

	text := `{"pluginId":"fullstack-check","name":"检查面板","version":"0.1.0",` +
		`"dir":"/bots/1/plugins/fullstack-check","scope":"private","status":"activated","generation":2}`
	if _, err := a.BusPublish(1, 5, bus.PublishRequest{
		Topic: TopicPluginActivated, Text: text,
		Attrs: map[string]string{"plugin": "fullstack-check", "status": "activated"},
	}); err != nil {
		t.Fatalf("发布激活通知失败: %v", err)
	}
	if len(got) != 1 || got[0].BotID != 1 || got[0].PluginID != "fullstack-check" ||
		got[0].Scope != "private" || got[0].Generation != 2 {
		t.Fatalf("钩子通知不符: %+v", got)
	}

	if _, err := a.BusPublish(1, 5, bus.PublishRequest{
		Topic: TopicPluginConsentPending,
		Text:  `{"pluginId":"fullstack-check","dir":"/x/fullstack-check","scope":"private","status":"pending_consent","expansion":["host:host"]}`,
	}); err != nil {
		t.Fatalf("发布待同意通知失败: %v", err)
	}
	if len(got) != 2 || got[1].Topic != TopicPluginConsentPending || len(got[1].Expansion) != 1 {
		t.Fatalf("待同意钩子不符: %+v", got)
	}

	// UI 插件冒充激活通知:不触发宿主重扫。
	if _, err := a.BusPublishPlugin("bus-panel", TopicPluginActivated, text, nil); err != nil {
		t.Fatalf("插件发布失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("UI 插件发布不应触发宿主钩子: %+v", got)
	}
	// 普通主题不触发。
	if _, err := a.BusPublish(1, 5, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布普通主题失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("普通主题不应触发钩子: %+v", got)
	}
}
