package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	hostrelay "github.com/issueye/ada_go_v2/platform/host/relay"
	"github.com/issueye/ada_go_v2/platform/tts"
)

func TestRelayHTTPAuthAndTTSPaths(t *testing.T) {
	clearRelayEnv(t)
	var relaySrv atomic.Pointer[hostrelay.Server]
	api, err := tts.NewAPIServer(tts.APIConfig{
		CacheDir: t.TempDir(),
	}, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	h := buildHTTPHandler(config{Token: "secret-token"}, &relaySrv, api)

	// 健康检查公开。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz 期望 200，实际 %d", rec.Code)
	}

	// 无令牌 / 错令牌访问 TTS 应拒绝。
	for _, tc := range []struct {
		name   string
		path   string
		method string
		auth   string
	}{
		{"语音无令牌", "/v1/audio/speech", http.MethodPost, ""},
		{"语音错令牌", "/v1/audio/speech", http.MethodPost, "Bearer wrong"},
		{"音色目录无令牌", "/v1/voices", http.MethodGet, ""},
		{"运行概况无令牌", "/v1/tts/overview", http.MethodGet, ""},
		{"清缓存无令牌", "/v1/tts/cache/clear", http.MethodPost, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"input":"你好"}`))
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("期望 401，实际 %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	// 正确令牌应进入 TTS 处理器（参数校验失败返回 400，说明鉴权已放行）。
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", bytes.NewReader([]byte(`{"input":""}`)))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("鉴权通过后期望参数错误 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// X-API-Key 也应可用。
	req = httptest.NewRequest(http.MethodGet, "/v1/voices", nil)
	req.Header.Set("X-API-Key", "secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("X-API-Key 期望 200，实际 %d", rec.Code)
	}

	// 公网来源查询 /api/rooms 仍应被回环限制拒绝。
	req = httptest.NewRequest(http.MethodGet, "/api/rooms", nil)
	req.RemoteAddr = "43.142.64.87:12345"
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("公网 /api/rooms 期望 403，实际 %d", rec.Code)
	}
}

func TestRelayTTSTokenEnvAndConfig(t *testing.T) {
	clearRelayEnv(t)
	t.Setenv("ADA_RELAY_LISTEN", "127.0.0.1:36000")
	t.Setenv("ADA_RELAY_TTS_LISTEN", "0.0.0.0:36100")
	cfg, err := parseOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTSListen != "0.0.0.0:36100" {
		t.Fatalf("环境变量未生效: %+v", cfg)
	}
	if _, err := validateConfig(cfg); err == nil || !strings.Contains(err.Error(), "必须设置") {
		t.Fatalf("公网 TTS 监听缺少令牌应报错，实际: %v", err)
	}

	dir := t.TempDir()
	conf := `{"listen":"127.0.0.1:36000","token":"tok","ttsListen":"0.0.0.0:36100","tts":{"defaultProvider":"edge","providers":{"edge":{"voice":"zh-CN-XiaoxiaoNeural"}}}}`
	p := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(p, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = parseOptions([]string{"-config", p})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTSListen != "0.0.0.0:36100" || cfg.TTS.DefaultProvider != "edge" ||
		cfg.TTS.Providers["edge"].Voice != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("配置文件解析异常: %+v", cfg)
	}
	if _, err := validateConfig(cfg); err != nil {
		t.Fatalf("合法配置应通过校验: %v", err)
	}
}

func TestRelayTTSAdminRoutes(t *testing.T) {
	clearRelayEnv(t)
	var relaySrv atomic.Pointer[hostrelay.Server]
	api, err := tts.NewAPIServer(tts.APIConfig{CacheDir: t.TempDir()}, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	h := buildHTTPHandler(config{Token: "admin-token"}, &relaySrv, api)

	req := httptest.NewRequest(http.MethodGet, "/v1/tts/overview", nil)
	req.Header.Set("Authorization", "Bearer admin-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"defaultEngine"`) {
		t.Fatalf("overview 期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/tts/cache/clear", nil)
	req.Header.Set("Authorization", "Bearer admin-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed"`) {
		t.Fatalf("清缓存期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
}
