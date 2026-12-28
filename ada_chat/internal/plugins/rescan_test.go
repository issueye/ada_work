package plugins

// 批 G3 桌面动态发现的无头测试:模拟 activated 通知后的重扫
// ——新插件面板槽位无重启注册、已装载插件换版、目录删除动态
// 移除、consent 未同意不挂载、项目层不挂载。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// writeRescanPlugin 在 root 下写一个带 panel.right 卡的纯 UI 插件。
func writeRescanPlugin(t *testing.T, root, id, version, text string) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "` + id + `", "name": "重扫测试", "version": "` + version + `", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 2, "dir": ".", "entry": "Card", "components": ["Card"],
         "slots": [{"slot": "panel.right", "component": "Card"}], "capabilities": []}
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Card.tsx"),
		[]byte("import { Text } from \"mygo/ui\";\nexport default function Card() { return <Text>"+text+"</Text>; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func rescanHost(t *testing.T) (*app.App, *Host) {
	t.Helper()
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小张", State: app.BotRunning}}}
	a.Prefs.HomeRoot = t.TempDir()
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	return a, h
}

func hasPlugin(h *Host, id string) bool {
	for _, p := range h.Plugins() {
		if p.ID == id {
			return true
		}
	}
	return false
}

// TestRescanMountsNewPanel 守住 activated 后重扫:新插件进列表、
// panel.right 槽位注册;改版再激活换新版;删目录后重扫动态移除。
func TestRescanMountsNewPanel(t *testing.T) {
	_, h := rescanHost(t)
	root := t.TempDir()
	if ids, errs := h.LoadRoots(root); len(ids) != 0 || len(errs) != 0 {
		t.Fatalf("空根不应装载: ids=%v errs=%v", ids, errs)
	}

	dir := writeRescanPlugin(t, root, "dyn-card", "0.1.0", "v1")
	res := h.Rescan("dyn-card", dir, "private")
	if len(res.Loaded) != 1 || res.Loaded[0] != "dyn-card" || len(res.Errors) != 0 {
		t.Fatalf("重扫应新挂载 dyn-card: %+v", res)
	}
	if !hasPlugin(h, "dyn-card") {
		t.Fatal("新插件应出现在已装载列表")
	}
	if !h.Has("panel.right") {
		t.Fatal("panel.right 槽位应已注册新卡")
	}

	// agent 改版后再次激活:换新版,不重复挂载。
	writeRescanPlugin(t, root, "dyn-card", "0.2.0", "v2")
	res = h.Rescan("dyn-card", dir, "private")
	if len(res.Reloaded) != 1 || len(res.Loaded) != 0 || len(res.Errors) != 0 {
		t.Fatalf("再次激活应换版: %+v", res)
	}
	for _, p := range h.Plugins() {
		if p.ID == "dyn-card" && p.Version != "0.2.0" {
			t.Fatalf("换版后版本=%s,应为 0.2.0", p.Version)
		}
	}

	// 目录删除(卸载)后手动刷新:动态移除,不等重启。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	res = h.Rescan("", "", "")
	if len(res.Removed) != 1 || res.Removed[0] != "dyn-card" {
		t.Fatalf("删目录后重扫应动态移除: %+v", res)
	}
	if hasPlugin(h, "dyn-card") {
		t.Fatal("已删除插件不应再出现在列表")
	}
}

// TestRescanConsentBlocked 守住 consent 挡板:pending 记录在时
// 伪造的 activated 通知也不能挂载面板;同意写回后重扫才挂。
func TestRescanConsentBlocked(t *testing.T) {
	a, h := rescanHost(t)
	root := t.TempDir()
	h.LoadRoots(root)
	dir := writeRescanPlugin(t, root, "dyn-card", "0.1.0", "v1")

	consentPath := a.BotPluginConsentFile(1)
	if err := os.MkdirAll(filepath.Dir(consentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	dirJSON, _ := json.Marshal(dir)
	doc := `{"version":1,"records":[{"pluginId":"dyn-card","dir":` + string(dirJSON) +
		`,"scope":"private","status":"pending","surface":{"host":["host"]},"expansion":["host:host"]}]}`
	if err := os.WriteFile(consentPath, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	res := h.Rescan("dyn-card", dir, "private")
	if hasPlugin(h, "dyn-card") {
		t.Fatalf("consent pending 时不应挂载面板: %+v", res)
	}
	if len(res.Notes) == 0 || !strings.Contains(strings.Join(res.Notes, " "), "待同意") {
		t.Fatalf("重扫结果应明示待同意挡板: %+v", res)
	}

	if err := a.DecidePluginConsent(1, "dyn-card", dir, true); err != nil {
		t.Fatalf("同意写回失败: %v", err)
	}
	res = h.Rescan("dyn-card", dir, "private")
	if !hasPlugin(h, "dyn-card") || len(res.Loaded) != 1 {
		t.Fatalf("同意后重扫应挂载: %+v", res)
	}
}

// TestRescanWorkspaceNotMounted 守住项目层口径:桌面不扫描
// 项目层,workspace 通知不挂载面板且结果明示。
func TestRescanWorkspaceNotMounted(t *testing.T) {
	_, h := rescanHost(t)
	root := t.TempDir()
	h.LoadRoots(root)
	wsRoot := t.TempDir() // 不在搜索根内,模拟项目层
	dir := writeRescanPlugin(t, wsRoot, "ws-card", "0.1.0", "v1")

	res := h.Rescan("ws-card", dir, "workspace")
	if hasPlugin(h, "ws-card") {
		t.Fatalf("项目层插件不应挂载面板: %+v", res)
	}
	if len(res.Notes) == 0 || !strings.Contains(strings.Join(res.Notes, " "), "项目层") {
		t.Fatalf("结果应明示项目层不挂载: %+v", res)
	}
	// 同一目录以 private 通知(不在搜索根)则直装:新机器人
	// 私有层还没进根表时靠通知目录挂载。
	res = h.Rescan("ws-card", dir, "private")
	if !hasPlugin(h, "ws-card") || len(res.Loaded) != 1 {
		t.Fatalf("通知目录不在根内应直装: %+v", res)
	}
}
