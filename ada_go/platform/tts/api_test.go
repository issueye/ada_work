package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func newTestAPI(t *testing.T, cfg APIConfig) *APIServer {
	t.Helper()
	if cfg.CacheDir == "" {
		cfg.CacheDir = t.TempDir()
	}
	s, err := NewAPIServer(cfg, func(string, ...any) {})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s
}

func postSpeech(t *testing.T, h http.Handler, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func fakeSynth(t *testing.T, calls *atomic.Int32, data []byte) {
	t.Helper()
	old := synthFn
	synthFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		calls.Add(1)
		p := filepath.Join(outDir, "fake.wav")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return "", err
		}
		return p, nil
	}
	t.Cleanup(func() { synthFn = old })
}

func TestAPISpeechCacheAndConfigMerge(t *testing.T) {
	var calls atomic.Int32
	fakeSynth(t, &calls, []byte("RIFFfakeWAVEdata"))
	api := newTestAPI(t, APIConfig{
		DefaultProvider: ProviderEdge,
		Providers: map[string]Config{
			ProviderEdge: {Voice: "zh-CN-XiaoxiaoNeural"},
		},
	})
	h := api.Handler()

	// 使用服务端托管配置，客户端不传任何凭据与音色。
	req := SpeechRequest{Model: "", Input: "你好，世界"}
	w := postSpeech(t, h, req)
	if w.Code != http.StatusOK {
		t.Fatalf("首次合成期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Ada-TTS-Cache") != "MISS" || w.Header().Get("X-Ada-TTS-Engine") != ProviderEdge {
		t.Fatalf("响应头异常: %v", w.Header())
	}
	if w.Body.String() != "RIFFfakeWAVEdata" {
		t.Fatalf("音频内容不符: %q", w.Body.String())
	}
	if calls.Load() != 1 {
		t.Fatalf("期望调用 1 次合成，实际 %d", calls.Load())
	}

	// 相同文本与配置应命中缓存。
	w2 := postSpeech(t, h, req)
	if w2.Code != http.StatusOK || w2.Header().Get("X-Ada-TTS-Cache") != "HIT" {
		t.Fatalf("期望缓存命中，实际 %d %v", w2.Code, w2.Header())
	}
	if calls.Load() != 1 {
		t.Fatalf("缓存命中不应再调上游，实际 %d", calls.Load())
	}

	// noCache 跳过缓存。
	w3 := postSpeech(t, h, SpeechRequest{Input: "你好，世界", NoCache: true})
	if w3.Code != http.StatusOK || w3.Header().Get("X-Ada-TTS-Cache") != "MISS" || calls.Load() != 2 {
		t.Fatalf("noCache 未生效: status=%d calls=%d", w3.Code, calls.Load())
	}

	// 切换音色应生成不同缓存键。
	w4 := postSpeech(t, h, SpeechRequest{Input: "你好，世界", Voice: "zh-CN-YunxiNeural"})
	if w4.Code != http.StatusOK || w4.Header().Get("X-Ada-TTS-Cache") != "MISS" || calls.Load() != 3 {
		t.Fatalf("音色变化未刷新缓存: status=%d calls=%d", w4.Code, calls.Load())
	}
}

func TestAPIValidationAndErrors(t *testing.T) {
	var calls atomic.Int32
	fakeSynth(t, &calls, []byte("RIFFfakeWAVEdata"))
	api := newTestAPI(t, APIConfig{
		DefaultProvider: ProviderEdge,
		MaxTextRunes:    10,
		Providers:       map[string]Config{ProviderEdge: {Voice: "zh-CN-XiaoxiaoNeural"}},
	})
	h := api.Handler()

	cases := []struct {
		name string
		req  SpeechRequest
		code int
	}{
		{"空文本", SpeechRequest{Input: "  "}, http.StatusBadRequest},
		{"文本超长", SpeechRequest{Input: strings.Repeat("字", 11)}, http.StatusBadRequest},
		{"未知引擎", SpeechRequest{Model: "unknown", Input: "你好"}, http.StatusBadRequest},
		{"不支持格式", SpeechRequest{Input: "你好", Format: "ogg"}, http.StatusBadRequest},
		{"引擎与格式冲突", SpeechRequest{Input: "你好", Format: "wav"}, http.StatusBadRequest},
		{"缺少密钥", SpeechRequest{Model: ProviderDeepSeek, Input: "你好"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postSpeech(t, h, tc.req)
			if w.Code != tc.code {
				t.Fatalf("期望 %d，实际 %d: %s", tc.code, w.Code, w.Body.String())
			}
			var env errorEnvelope
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Error.Code == "" || env.Error.Message == "" {
				t.Fatalf("错误响应格式异常: %s", w.Body.String())
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("非法请求不应触发合成，实际 %d", calls.Load())
	}

	// 上游审核拒绝映射为 422 + ContentRejected，便于客户端跳过该句。
	old := synthFn
	synthFn = func(context.Context, Config, string, string) (string, error) {
		return "", &Error{Code: CodeContentRejected, Message: "内容审核拒绝"}
	}
	t.Cleanup(func() { synthFn = old })
	w := postSpeech(t, h, SpeechRequest{Input: "你好"})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("审核拒绝期望 422，实际 %d: %s", w.Code, w.Body.String())
	}
	var env errorEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	if env.Error.Code != CodeContentRejected {
		t.Fatalf("错误码不符: %s", w.Body.String())
	}
}

func TestAPIVoicesAndHealth(t *testing.T) {
	api := newTestAPI(t, APIConfig{DefaultProvider: ProviderEdge})
	h := api.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/voices", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("voices 期望 200，实际 %d", rec.Code)
	}
	var v voicesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.DefaultEngine != ProviderEdge || len(v.Providers) < 5 {
		t.Fatalf("voices 内容异常: %+v", v)
	}
	health := api.Health()
	if health.Version == "" || health.DefaultEngine != ProviderEdge {
		t.Fatalf("health 异常: %+v", health)
	}
}

func TestAPISynthesizeEmptyAudioAndContextCancel(t *testing.T) {
	api := newTestAPI(t, APIConfig{DefaultProvider: ProviderEdge})
	old := synthFn
	synthFn = func(context.Context, Config, string, string) (string, error) {
		return "", errors.New("upstream down")
	}
	t.Cleanup(func() { synthFn = old })
	w := postSpeech(t, api.Handler(), SpeechRequest{Input: "你好"})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("上游失败期望 502，实际 %d", w.Code)
	}
	synthFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		p := filepath.Join(outDir, "empty.wav")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			return "", err
		}
		return p, nil
	}
	w = postSpeech(t, api.Handler(), SpeechRequest{Input: "你好"})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("空音频期望 502，实际 %d", w.Code)
	}
}

func TestAPIFallbackOnUpstreamFailure(t *testing.T) {
	old := synthFn
	t.Cleanup(func() { synthFn = old })
	api := newTestAPI(t, APIConfig{
		DefaultProvider: ProviderEdge,
		Fallbacks:       []string{ProviderDeepSeek},
		Providers: map[string]Config{
			ProviderEdge:     {Voice: "zh-CN-XiaoxiaoNeural"},
			ProviderDeepSeek: {APIKey: "ds-key", Voice: "stella"},
		},
	})
	synthFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		if cfg.Provider == ProviderEdge {
			return "", &Error{Code: CodeSpeakFailed, Message: "Edge 网络中断"}
		}
		p := filepath.Join(outDir, "fallback.wav")
		if err := os.WriteFile(p, []byte("RIFFfallbackWAVEdata"), 0o600); err != nil {
			return "", err
		}
		return p, nil
	}
	w := postSpeech(t, api.Handler(), SpeechRequest{Input: "你好，降级测试"})
	if w.Code != http.StatusOK {
		t.Fatalf("降级后期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Ada-TTS-Engine") != ProviderDeepSeek || w.Header().Get("X-Ada-TTS-Format") != "wav" {
		t.Fatalf("降级响应头异常: %v", w.Header())
	}
	if w.Body.String() != "RIFFfallbackWAVEdata" {
		t.Fatalf("降级音频内容异常: %q", w.Body.String())
	}
}

func TestAPIOverviewAndCacheClear(t *testing.T) {
	var calls atomic.Int32
	fakeSynth(t, &calls, []byte("RIFFfakeWAVEdata"))
	api := newTestAPI(t, APIConfig{
		DefaultProvider: ProviderEdge,
		Fallbacks:       []string{ProviderDeepSeek},
		Providers: map[string]Config{
			ProviderEdge:     {Voice: "zh-CN-XiaoxiaoNeural"},
			ProviderDeepSeek: {APIKey: "ds-key", Voice: "stella"},
		},
	})
	h := api.Handler()

	// 首次合成 + 缓存命中
	body := SpeechRequest{Input: "管理页测试"}
	if w := postSpeech(t, h, body); w.Code != http.StatusOK {
		t.Fatalf("首次合成失败: %d %s", w.Code, w.Body.String())
	}
	if w := postSpeech(t, h, body); w.Code != http.StatusOK {
		t.Fatalf("缓存命中失败: %d %s", w.Code, w.Body.String())
	}
	// 一次失败请求
	if w := postSpeech(t, h, SpeechRequest{Input: "   "}); w.Code != http.StatusBadRequest {
		t.Fatalf("空文本期望 400，实际 %d", w.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/tts/overview", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("overview 期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	var ov APIOverview
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Stats.Requests != 3 || ov.Stats.Succeeded != 2 || ov.Stats.Failed != 1 || ov.Stats.CacheHits != 1 {
		t.Fatalf("统计不符: %+v", ov.Stats)
	}
	if ov.CacheEntries != 1 || ov.CacheBytes != int64(len("RIFFfakeWAVEdata")) {
		t.Fatalf("缓存统计不符: entries=%d bytes=%d", ov.CacheEntries, ov.CacheBytes)
	}
	if len(ov.Configured) != 2 || len(ov.Fallbacks) != 1 || ov.Limits.MaxConcurrent != 4 {
		t.Fatalf("概况配置不符: %+v", ov)
	}
	if ov.EngineVoices[ProviderEdge] != "zh-CN-XiaoxiaoNeural" || ov.EngineVoices[ProviderDeepSeek] != "stella" {
		t.Fatalf("当前音色缺失: %+v", ov.EngineVoices)
	}
	if strings.Contains(w.Body.String(), "ds-key") {
		t.Fatal("overview 不应包含密钥")
	}
	if ov.Stats.LastError == "" {
		t.Fatal("失败请求应记录最近错误")
	}

	vr := httptest.NewRequest(http.MethodGet, "/v1/voices", nil)
	vw := httptest.NewRecorder()
	h.ServeHTTP(vw, vr)
	var voices voicesResponse
	if err := json.Unmarshal(vw.Body.Bytes(), &voices); err != nil {
		t.Fatal(err)
	}
	if len(voices.Configured) != 2 || len(voices.Providers) == 0 {
		t.Fatalf("voices 响应不符: %+v", voices)
	}

	cr := httptest.NewRequest(http.MethodPost, "/v1/tts/cache/clear", nil)
	cw := httptest.NewRecorder()
	h.ServeHTTP(cw, cr)
	if cw.Code != http.StatusOK {
		t.Fatalf("清缓存期望 200，实际 %d: %s", cw.Code, cw.Body.String())
	}
	var cleared cacheClearResponse
	if err := json.Unmarshal(cw.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Removed != 1 || cleared.Bytes != int64(len("RIFFfakeWAVEdata")) {
		t.Fatalf("清缓存结果不符: %+v", cleared)
	}
	if ov2 := api.Health(); ov2.CacheEntries != 0 || ov2.CacheBytes != 0 {
		t.Fatalf("清缓存后统计未归零: %+v", ov2)
	}
}

func TestAPICleansMarkdownBeforeSynth(t *testing.T) {
	old := synthFn
	t.Cleanup(func() { synthFn = old })
	var gotTexts []string
	synthFn = func(ctx context.Context, cfg Config, text, outDir string) (string, error) {
		gotTexts = append(gotTexts, text)
		p := filepath.Join(outDir, "clean.wav")
		if err := os.WriteFile(p, []byte("RIFFcleanWAVEdata"), 0o600); err != nil {
			return "", err
		}
		return p, nil
	}
	api := newTestAPI(t, APIConfig{DefaultProvider: ProviderEdge})
	h := api.Handler()

	md := "# 标题\n\n这是 **重点**，详见 [文档](https://example.com)。\n\n```go\nfmt.Println(1)\n```"
	w := postSpeech(t, h, SpeechRequest{Input: md})
	if w.Code != http.StatusOK {
		t.Fatalf("Markdown 输入期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Ada-TTS-Cleaned") != "1" {
		t.Fatal("Markdown 清洗后应标记 X-Ada-TTS-Cleaned: 1")
	}
	if len(gotTexts) != 1 || strings.Contains(gotTexts[0], "**") ||
		strings.Contains(gotTexts[0], "```") || strings.Contains(gotTexts[0], "https://") ||
		!strings.Contains(gotTexts[0], "代码块，1 行。") {
		t.Fatalf("合成文本未正确清洗: %q", gotTexts)
	}
	// 用清洗后的等价纯文本再请求，应命中同一缓存。
	w2 := postSpeech(t, h, SpeechRequest{Input: gotTexts[0]})
	if w2.Code != http.StatusOK || w2.Header().Get("X-Ada-TTS-Cache") != "HIT" {
		t.Fatalf("等价纯文本应命中缓存: %d %v", w2.Code, w2.Header())
	}
	if w2.Header().Get("X-Ada-TTS-Cleaned") != "" || w2.Header().Get("X-Ada-TTS-Engine") != ProviderEdge {
		t.Fatalf("缓存命中响应头异常: %v", w2.Header())
	}
	// 纯 Markdown 标记（清洗后为空）应返回 400。
	if w3 := postSpeech(t, h, SpeechRequest{Input: "---\n\n![img](https://example.com/a.png)\n"}); w3.Code != http.StatusBadRequest {
		t.Fatalf("清洗后无可读内容期望 400，实际 %d", w3.Code)
	}
}
