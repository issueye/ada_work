package plugins

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
