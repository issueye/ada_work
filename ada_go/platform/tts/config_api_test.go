package tts

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigAPISecretMaskingAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	initial := `{
  "listen": "0.0.0.0:36000",
  "token": "keep-me",
  "tts": {
    "defaultProvider": "edge",
    "providers": {
      "tencent": {"secretId": "FAKE_TENCENT_SECRET_ID_FOR_TEST", "secretKey": "FAKE_TENCENT_SECRET_KEY_FOR_TEST", "voice": "101001"},
      "deepseek": {"apiKey": "sk-test-1234567890"}
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := APIConfig{
		DefaultProvider: ProviderEdge,
		Providers: map[string]Config{
			ProviderTencent:  {SecretID: "FAKE_TENCENT_SECRET_ID_FOR_TEST", SecretKey: "FAKE_TENCENT_SECRET_KEY_FOR_TEST", Voice: "101001"},
			ProviderDeepSeek: {APIKey: "sk-test-1234567890"},
		},
	}
	srv, err := NewAPIServer(cfg, nil, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 明文密钥绝不出现在 GET 响应中。
	resp, body := doJSON(t, ts, http.MethodGet, "/v1/tts/config", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET config: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "FAKE_TENCENT_SECRET_KEY_FOR_TEST") || strings.Contains(body, "sk-test-1234567890") {
		t.Fatal("GET /v1/tts/config 泄露了明文密钥")
	}
	var view ConfigView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Persisted || view.ConfigFile != cfgPath {
		t.Fatalf("持久化标记错误: %+v", view)
	}
	if tc := view.Providers[ProviderTencent]; !tc.Ready || !tc.HasSecretID || !tc.HasSecretKey || tc.SecretIDHint == "" {
		t.Fatalf("腾讯云视图异常: %+v", tc)
	}

	// 部分更新：切默认引擎、配置降级顺序、更新音色。
	patch := `{"defaultProvider":"tencent","fallbacks":["edge","deepseek"],"providers":{"tencent":{"voice":"101027"}}}`
	resp, body = doJSON(t, ts, http.MethodPost, "/v1/tts/config", patch)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST config: %d %s", resp.StatusCode, body)
	}
	view = ConfigView{}
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	if view.DefaultProvider != ProviderTencent || len(view.Fallbacks) != 2 {
		t.Fatalf("更新未生效: %+v", view)
	}
	if view.Providers[ProviderTencent].Voice != "101027" {
		t.Fatalf("音色未更新: %+v", view.Providers[ProviderTencent])
	}

	// 热更新：overview 与 voices 立刻反映新默认引擎。
	_, body = doJSON(t, ts, http.MethodGet, "/v1/tts/overview", "")
	if !strings.Contains(body, `"defaultEngine":"tencent"`) {
		t.Fatalf("overview 未热更新: %s", body)
	}

	// 配置文件保留其他字段，且只更新 tts 段。
	saved, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(saved, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc["token"]), "keep-me") {
		t.Fatalf("token 字段丢失: %s", saved)
	}
	var savedTTS APIConfig
	if err := json.Unmarshal(doc["tts"], &savedTTS); err != nil {
		t.Fatal(err)
	}
	if savedTTS.DefaultProvider != ProviderTencent || savedTTS.Providers[ProviderTencent].Voice != "101027" {
		t.Fatalf("配置未持久化: %s", saved)
	}

	// 清空密钥后该引擎从已配置列表中移除。
	resp, body = doJSON(t, ts, http.MethodPost, "/v1/tts/config", `{"providers":{"tencent":{"secretKey":""}}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("清空密钥: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, `"tencent":{`) {
		t.Fatalf("清空密钥后仍显示已配置: %s", body)
	}

	// 非法引擎拒绝。
	resp, _ = doJSON(t, ts, http.MethodPost, "/v1/tts/config", `{"defaultProvider":"ada"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ada 默认引擎应被拒绝, got %d", resp.StatusCode)
	}
}

func TestConfigAPIWithoutConfigFile(t *testing.T) {
	srv, err := NewAPIServer(APIConfig{DefaultProvider: ProviderEdge}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	resp, body := doJSON(t, ts, http.MethodPost, "/v1/tts/config",
		`{"providers":{"deepseek":{"apiKey":"sk-unit-test-123456"}}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST config: %d %s", resp.StatusCode, body)
	}
	var view ConfigView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	if view.Persisted || !view.Providers[ProviderDeepSeek].Ready || !view.Providers[ProviderDeepSeek].HasAPIKey {
		t.Fatalf("内存热更新异常: %+v", view)
	}
	if strings.Contains(body, "sk-unit-test-123456") {
		t.Fatal("POST 响应泄露明文密钥")
	}
}

func doJSON(t *testing.T, ts *httptest.Server, method, path, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(raw)
}
