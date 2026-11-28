package plugins

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

func writeManifest(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHasUI(t *testing.T) {
	cases := map[string]struct {
		manifest string
		want     bool
	}{
		"新清单 ui 段":  {`{"id":"ui","version":"0.1.0","kind":"ui","ui":{"apiVersion":1,"entry":"E"}}`, true},
		"旧清单无 kind": {`{"id":"old","version":"0.1.0","entry":"E","slots":[]}`, true},
		"agent 清单":  {`{"id":"tool","version":"0.1.0","kind":"ts","entry":"plugin.ts","inject":{"required":["tools"]}}`, false},
	}
	for name, c := range cases {
		dir := t.TempDir()
		writeManifest(t, dir, c.manifest)
		got, err := hasUI(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != c.want {
			t.Fatalf("%s: hasUI = %v, want %v", name, got, c.want)
		}
	}
}

func TestPluginTrustFromKeyring(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]map[string]string{"k1": {"public": base64.StdEncoding.EncodeToString(pub), "trust": "official"}}
	raw, _ := json.Marshal(doc)
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", path)
	t.Setenv("ADA_CHAT_REQUIRE_SIGNATURE", "")

	tr := pluginTrust()
	if !tr.RequireSignature || !tr.RequirePrebuilt {
		t.Fatalf("有 keyring 时应要求签名与预编译: %+v", tr)
	}
	if len(tr.Keys) != 1 {
		t.Fatalf("keyring 未解析: %+v", tr.Keys)
	}
}

func TestPluginTrustMalformedKeyringFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", path)
	tr := pluginTrust()
	if !tr.RequireSignature || len(tr.Keys) != 0 {
		t.Fatalf("坏 keyring 应 fail-closed: %+v", tr)
	}
}

func TestPluginTrustDisabled(t *testing.T) {
	t.Setenv("ADA_CHAT_PLUGIN_KEYS", "")
	if tr := pluginTrust(); tr.RequireSignature || len(tr.Keys) != 0 {
		t.Fatalf("未配置 keyring 时不应要求签名: %+v", tr)
	}
}

// 内置任务面板插件随宿主启动装载,并把当前会话的任务发布进快照。
func TestBuiltinTodoPlugin(t *testing.T) {
	a := &app.App{ActiveID: 1}
	a.Sessions = []*app.Session{{ID: 1, Title: "t", Todo: &app.Todo{
		Title: "发布", Steps: []app.TodoStep{
			{Content: "写代码", Status: "completed"},
			{Content: "跑测试", Status: "in_progress"},
		},
	}}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	found := false
	for _, p := range h.Plugins() {
		if p.ID == todoPluginID {
			found = true
		}
	}
	if !found {
		t.Fatalf("内置任务面板未装载: %+v", h.Plugins())
	}
	h.Publish(a)
	snap := h.snapshot()
	if snap.Todo.SessionID != 1 || snap.Todo.Done != 1 || snap.Todo.Total != 2 || len(snap.Todo.Steps) != 2 {
		t.Fatalf("任务快照不正确: %+v", snap.Todo)
	}
	if snap.TodoKey == "" {
		t.Fatal("TodoKey 应非空,供变化检测使用")
	}

	// 插件视图确实绘制出任务标题与步骤(embed 后端快照 → 宿主 Context 重放)。
	views := h.adat.SlotViews(SlotTodoPanel)
	if len(views) != 1 {
		t.Fatalf("任务面板槽位视图 = %+v", views)
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.embed.Tree(views[0].ID) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	tt := mui.NewTester(func(c *mui.Context) { h.embed.Draw(c, views[0].ID) }, 300, 400)
	for i := 0; i < 100; i++ {
		tt.Frame()
		if _, ok := tt.Find("任务"); ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("任务面板未绘制出标题: %v", tt.Texts())
}
