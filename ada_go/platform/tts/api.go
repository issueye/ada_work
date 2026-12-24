package tts

// HTTP TTS 服务：由 ada-relay 聚合托管，对外提供 OpenAI 兼容的
// /v1/audio/speech 接口。统一托管各厂商密钥、集中处理网络重试与内容审核清洗，
// 并用磁盘缓存复用重复文本（报告朗读场景命中率很高）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	APIVersion     = "0.1.0"
	maxRequestBody = 1 << 20 // 1 MiB
)

// synthFn 可在单测中替换，避免依赖外网。
var synthFn = Synthesize

// APIConfig 是中继配置里的 tts 段：托管各引擎凭据与运行参数。
type APIConfig struct {
	DefaultProvider string            `json:"defaultProvider,omitempty"`
	Providers       map[string]Config `json:"providers,omitempty"`
	Fallbacks       []string          `json:"fallbacks,omitempty"` // 主引擎失败时的降级顺序（需配置对应凭据）
	CacheDir        string            `json:"cacheDir,omitempty"`
	CacheTTLHours   int               `json:"cacheTTLHours,omitempty"`
	CacheMaxBytes   int64             `json:"cacheMaxBytes,omitempty"`
	MaxConcurrent   int               `json:"maxConcurrent,omitempty"`
	MaxTextRunes    int               `json:"maxTextRunes,omitempty"`
	RequestTimeout  int               `json:"requestTimeout,omitempty"` // 秒
}

// SpeechRequest 兼容 OpenAI /v1/audio/speech 并扩展各引擎凭据字段。
// 凭据字段为可选：留空时使用服务端 providers 配置，避免手机端保存密钥。
type SpeechRequest struct {
	Model     string `json:"model"`
	Input     string `json:"input"`
	Voice     string `json:"voice"`
	Format    string `json:"format"`
	APIKey    string `json:"apiKey,omitempty"`
	BaseURL   string `json:"baseUrl,omitempty"`
	SecretID  string `json:"secretId,omitempty"`
	SecretKey string `json:"secretKey,omitempty"`
	Region    string `json:"region,omitempty"`
	NoCache   bool   `json:"noCache,omitempty"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

// APIHealth 是 TTS 子系统的运行概况，供中继状态接口汇总。
type APIHealth struct {
	Version        string   `json:"version"`
	DefaultEngine  string   `json:"defaultEngine"`
	Configured     []string `json:"configured"`
	CacheEntries   int      `json:"cacheEntries"`
	CacheBytes     int64    `json:"cacheBytes"`
	ActiveRequests int      `json:"activeRequests"`
}

type voicesResponse struct {
	DefaultEngine string         `json:"defaultEngine"`
	Configured    []string       `json:"configured"`
	Providers     []ProviderInfo `json:"providers"`
}

// APILimits 是脱敏后的运行限额配置，供管理页展示。
type APILimits struct {
	MaxConcurrent  int   `json:"maxConcurrent"`
	MaxTextRunes   int   `json:"maxTextRunes"`
	RequestTimeout int   `json:"requestTimeout"`
	CacheTTLHours  int   `json:"cacheTTLHours"`
	CacheMaxBytes  int64 `json:"cacheMaxBytes"`
}

// APIStats 是累计请求统计（进程内计数，重启清零）。
type APIStats struct {
	Requests  int64  `json:"requests"`
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
	CacheHits int64  `json:"cacheHits"`
	Fallbacks int64  `json:"fallbacks"`
	LastError string `json:"lastError,omitempty"`
}

// APIOverview 是 TTS 管理页使用的运行概况，不含任何密钥。
type APIOverview struct {
	APIHealth
	Fallbacks    []string          `json:"fallbacks"`
	EngineVoices map[string]string `json:"engineVoices"`
	Limits       APILimits         `json:"limits"`
	CacheDir     string            `json:"cacheDir"`
	Stats        APIStats          `json:"stats"`
}

type cacheClearResponse struct {
	Removed int   `json:"removed"`
	Bytes   int64 `json:"bytes"`
}

// APIServer 持有运行时状态，所有字段并发安全。
type APIServer struct {
	cfg        atomic.Pointer[APIConfig] // 配置可经管理接口热更新，读取一律取快照
	configFile string                    // 可选：管理接口保存配置时写回的 JSON 配置文件路径
	sem        chan struct{}
	cacheDir   string
	cacheTTL   time.Duration
	cacheMax   int64
	mu         sync.Mutex // 保护缓存清理、统计与 lastError
	active     int
	lastErr    string
	requests   atomic.Int64
	ok         atomic.Int64
	failed     atomic.Int64
	hits       atomic.Int64
	degrade    atomic.Int64
	logf       func(format string, args ...any)
}

// NewAPIServer 校验并初始化 TTS HTTP 子系统；调用方负责鉴权。
// configFile 可选，传入后管理接口 /v1/tts/config 会把改动持久化到该 JSON 配置文件。
func NewAPIServer(cfg APIConfig, logf func(format string, args ...any), configFile ...string) (*APIServer, error) {
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = DefaultTTSProvider
	}
	if ProviderByID(cfg.DefaultProvider) == nil {
		return nil, fmt.Errorf("tts.defaultProvider 未知: %s", cfg.DefaultProvider)
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]Config{}
	}
	for k, v := range cfg.Providers {
		if ProviderByID(k) == nil {
			return nil, fmt.Errorf("tts.providers 中存在未知引擎: %s", k)
		}
		if k == ProviderAda {
			return nil, errors.New("tts.providers 不能配置 ada 引擎（会导致服务递归调用自身）")
		}
		cfg.Providers[k] = NormalizeConfig(v)
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 4
	}
	if cfg.MaxTextRunes <= 0 {
		cfg.MaxTextRunes = 8000
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 90
	}
	if cfg.CacheTTLHours <= 0 {
		cfg.CacheTTLHours = 24
	}
	if cfg.CacheMaxBytes <= 0 {
		cfg.CacheMaxBytes = 256 << 20 // 256 MiB
	}
	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "ada-tts-cache")
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建 TTS 缓存目录失败: %w", err)
	}
	if logf == nil {
		logf = log.Printf
	}
	s := &APIServer{
		sem:      make(chan struct{}, cfg.MaxConcurrent),
		cacheDir: cacheDir,
		cacheTTL: time.Duration(cfg.CacheTTLHours) * time.Hour,
		cacheMax: cfg.CacheMaxBytes,
		logf:     logf,
	}
	if len(configFile) > 0 {
		s.configFile = strings.TrimSpace(configFile[0])
	}
	s.cfg.Store(&cfg)
	s.sweepCache()
	return s, nil
}

func (s *APIServer) config() *APIConfig {
	return s.cfg.Load()
}

// Handler 返回已挂载 TTS 路由的 http.Handler（鉴权由中继统一中间件完成）。
func (s *APIServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/voices", s.handleVoices)
	mux.HandleFunc("POST /v1/audio/speech", s.handleSpeech)
	mux.HandleFunc("POST /v1/audio/synthesize", s.handleSpeech)
	mux.HandleFunc("GET /v1/tts/overview", s.handleOverview)
	mux.HandleFunc("GET /v1/tts/config", s.handleGetConfig)
	mux.HandleFunc("POST /v1/tts/config", s.handleUpdateConfig)
	mux.HandleFunc("POST /v1/tts/cache/clear", s.handleClearCache)
	return mux
}

func (s *APIServer) configuredEngines() []string {
	var names []string
	for k, v := range s.config().Providers {
		c := v
		c.Provider = k
		if ValidateConfig(c) == nil {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

func (s *APIServer) handleOverview(w http.ResponseWriter, r *http.Request) {
	snap := s.config()
	h := s.Health()
	s.mu.Lock()
	lastErr := s.lastErr
	s.mu.Unlock()
	voices := make(map[string]string, len(snap.Providers))
	for k, v := range snap.Providers {
		voices[k] = v.Voice
	}
	writeJSON(w, http.StatusOK, APIOverview{
		APIHealth:    h,
		Fallbacks:    append([]string(nil), snap.Fallbacks...),
		EngineVoices: voices,
		Limits: APILimits{
			MaxConcurrent:  snap.MaxConcurrent,
			MaxTextRunes:   snap.MaxTextRunes,
			RequestTimeout: snap.RequestTimeout,
			CacheTTLHours:  snap.CacheTTLHours,
			CacheMaxBytes:  snap.CacheMaxBytes,
		},
		CacheDir: s.cacheDir,
		Stats: APIStats{
			Requests:  s.requests.Load(),
			Succeeded: s.ok.Load(),
			Failed:    s.failed.Load(),
			CacheHits: s.hits.Load(),
			Fallbacks: s.degrade.Load(),
			LastError: lastErr,
		},
	})
}

func (s *APIServer) handleClearCache(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取缓存目录失败: "+err.Error())
		return
	}
	var removed int
	var bytes int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(s.cacheDir, e.Name())
		if err := os.Remove(p); err == nil {
			removed++
			bytes += info.Size()
		}
	}
	s.logf("[tts] 清理缓存: 删除 %d 个文件，释放 %d 字节", removed, bytes)
	writeJSON(w, http.StatusOK, cacheClearResponse{Removed: removed, Bytes: bytes})
}

// Health 返回 TTS 子系统的状态概况（不含任何密钥）。
func (s *APIServer) Health() APIHealth {
	names := s.configuredEngines()
	s.mu.Lock()
	entries, bytes := s.cacheStatsLocked()
	active := s.active
	s.mu.Unlock()
	return APIHealth{
		Version:        APIVersion,
		DefaultEngine:  s.config().DefaultProvider,
		Configured:     names,
		CacheEntries:   entries,
		CacheBytes:     bytes,
		ActiveRequests: active,
	}
}

func (s *APIServer) handleVoices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, voicesResponse{
		DefaultEngine: s.config().DefaultProvider,
		Configured:    s.configuredEngines(),
		Providers:     Providers(),
	})
}

func (s *APIServer) handleSpeech(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	status := http.StatusOK
	cacheState := "-"
	errCode := ""
	s.requests.Add(1)
	defer func() {
		s.logf("[tts] %s %s -> %d (%v) cache=%s code=%s",
			r.Method, r.URL.Path, status, time.Since(start).Round(time.Millisecond), cacheState, errCode)
	}()
	fail := func(code int, ec, msg string) {
		status, errCode = code, ec
		s.failed.Add(1)
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		s.mu.Lock()
		s.lastErr = msg
		s.mu.Unlock()
		writeAPIError(w, code, ec, msg)
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		fail(http.StatusRequestEntityTooLarge, "invalid_request", "请求体过大（上限 1 MiB）")
		return
	}
	var req SpeechRequest
	if err := json.Unmarshal(body, &req); err != nil {
		fail(http.StatusBadRequest, "invalid_request", "请求不是合法 JSON: "+err.Error())
		return
	}
	snap := s.config()
	cfg, ext, contentType, err := s.resolveConfig(req, snap)
	if err != nil {
		fail(http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	// 统一把 Markdown 转为适合 Edge/SSML 朗读的纯文本，避免标记符号被念出或引发上游错误。
	text := CleanText(req.Input)
	cleaned := text != req.Input
	if text == "" {
		fail(http.StatusBadRequest, "invalid_request", "input 不能为空（或清洗后无可读内容）")
		return
	}
	if n := len([]rune(text)); n > snap.MaxTextRunes {
		fail(http.StatusBadRequest, "invalid_request",
			fmt.Sprintf("文本过长（%d 字，上限 %d 字）", n, snap.MaxTextRunes))
		return
	}
	if err := ValidateConfig(cfg); err != nil {
		fail(http.StatusBadRequest, "config_missing", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(snap.RequestTimeout)*time.Second)
	defer cancel()
	select {
	case s.sem <- struct{}{}:
		s.mu.Lock()
		s.active++
		s.mu.Unlock()
		defer func() {
			<-s.sem
			s.mu.Lock()
			s.active--
			s.mu.Unlock()
		}()
	case <-ctx.Done():
		fail(http.StatusRequestTimeout, "timeout", "排队等待超时，请稍后重试")
		return
	}

	cacheKey := speechCacheKey(cfg, text)
	if !req.NoCache {
		if data, ok := s.readCache(cacheKey, ext); ok {
			cacheState = "HIT"
			s.hits.Add(1)
			s.ok.Add(1)
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("X-Ada-TTS-Cache", "HIT")
			w.Header().Set("X-Ada-TTS-Engine", cfg.Provider)
			w.Header().Set("X-Ada-TTS-Format", ext)
			if cleaned {
				w.Header().Set("X-Ada-TTS-Cleaned", "1")
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
	}

	// 合成写到独立临时目录，避免并发请求争用同一文件名。
	tmpDir, err := os.MkdirTemp("", "ada-tts-req-")
	if err != nil {
		fail(http.StatusInternalServerError, "internal_error", "创建临时目录失败")
		return
	}
	defer os.RemoveAll(tmpDir)

	attempts := []Config{cfg}
	for _, fb := range snap.Fallbacks {
		if fb == cfg.Provider {
			continue
		}
		fc := snap.Providers[fb]
		fc.Provider = fb
		fc = NormalizeConfig(fc)
		if ValidateConfig(fc) == nil {
			attempts = append(attempts, fc)
		}
	}
	var path string
	for i, attempt := range attempts {
		path, err = synthFn(ctx, attempt, text, tmpDir)
		if err == nil {
			if i > 0 {
				cfg = attempt
				ext, contentType = apiFormat(cfg.Provider)
				cacheKey = speechCacheKey(cfg, text)
			}
			break
		}
		var te *Error
		if ctx.Err() != nil || i == len(attempts)-1 || (errors.As(err, &te) && te.Code == CodeContentRejected) {
			break
		}
		s.degrade.Add(1)
		s.logf("[tts] 引擎 %s 失败，降级到 %s: %v", attempt.Provider, attempts[i+1].Provider, err)
	}
	if err != nil {
		code := CodeSpeakFailed
		var te *Error
		if errors.As(err, &te) && te.Code != "" {
			code = te.Code
		}
		status := http.StatusBadGateway
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			status, code = http.StatusGatewayTimeout, "Timeout"
		case code == CodeContentRejected:
			status = http.StatusUnprocessableEntity
		case code == CodeConfigMissing:
			status = http.StatusBadRequest
		}
		fail(status, code, err.Error())
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fail(http.StatusInternalServerError, "internal_error", "读取合成结果失败")
		return
	}
	if len(data) == 0 {
		fail(http.StatusBadGateway, "empty_audio", "上游返回了空音频")
		return
	}
	cacheState = "MISS"
	s.ok.Add(1)
	if !req.NoCache {
		s.writeCache(cacheKey, ext, data)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Ada-TTS-Cache", "MISS")
	w.Header().Set("X-Ada-TTS-Engine", cfg.Provider)
	w.Header().Set("X-Ada-TTS-Format", ext)
	if cleaned {
		w.Header().Set("X-Ada-TTS-Cleaned", "1")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// resolveConfig 合并服务端托管配置与请求覆盖项，并返回音频扩展名与 MIME。
func (s *APIServer) resolveConfig(req SpeechRequest, snap *APIConfig) (Config, string, string, error) {
	if snap == nil {
		snap = s.config()
	}
	provider := strings.ToLower(strings.TrimSpace(req.Model))
	switch provider {
	case "", "tts-1", "tts-1-hd", "gpt-4o-mini-tts":
		provider = snap.DefaultProvider
	case ProviderAda, ProviderEdge, ProviderDeepSeek, ProviderStepFun, ProviderTencent, ProviderOpenAI:
	default:
		return Config{}, "", "", fmt.Errorf("不支持的 model/引擎: %s（可选 edge/deepseek/stepfun/tencent/openai）", provider)
	}
	cfg := snap.Providers[provider]
	cfg.Provider = provider
	if req.Voice != "" {
		cfg.Voice = strings.TrimSpace(req.Voice)
	}
	if req.APIKey != "" {
		cfg.APIKey = strings.TrimSpace(req.APIKey)
	}
	if req.BaseURL != "" {
		cfg.BaseURL = strings.TrimSpace(req.BaseURL)
	}
	if req.SecretID != "" {
		cfg.SecretID = strings.TrimSpace(req.SecretID)
	}
	if req.SecretKey != "" {
		cfg.SecretKey = strings.TrimSpace(req.SecretKey)
	}
	if req.Region != "" {
		cfg.Region = strings.TrimSpace(req.Region)
	}
	cfg = NormalizeConfig(cfg)

	ext, contentType := apiFormat(provider)
	if req.Format != "" {
		f := strings.ToLower(strings.TrimSpace(req.Format))
		switch f {
		case "auto":
		case "mp3", "mpeg":
			if ext != "mp3" {
				return Config{}, "", "", fmt.Errorf("引擎 %s 输出 WAV，不支持 format=mp3（Edge 引擎可直接输出 MP3）", provider)
			}
		case "wav":
			if ext != "wav" {
				return Config{}, "", "", fmt.Errorf("引擎 %s 输出 MP3，不支持 format=wav", provider)
			}
		default:
			return Config{}, "", "", fmt.Errorf("不支持的 format: %s（可选 auto/mp3/wav）", req.Format)
		}
	}
	return cfg, ext, contentType, nil
}

func apiFormat(provider string) (string, string) {
	if provider == ProviderEdge {
		return "mp3", "audio/mpeg"
	}
	return "wav", "audio/wav"
}

func speechCacheKey(cfg Config, text string) string {
	h := sha256.New()
	for _, s := range []string{cfg.Provider, cfg.Voice, cfg.Model, cfg.BaseURL, text} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *APIServer) cachePath(key, ext string) string {
	return filepath.Join(s.cacheDir, key+"."+ext)
}

func (s *APIServer) readCache(key, ext string) ([]byte, bool) {
	p := s.cachePath(key, ext)
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return nil, false
	}
	if time.Since(info.ModTime()) > s.cacheTTL {
		_ = os.Remove(p)
		return nil, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	return data, len(data) > 0
}

func (s *APIServer) writeCache(key, ext string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.cachePath(key, ext)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
	s.sweepCache()
}

// sweepCache 按 mtime 清理过期与超总量缓存；调用方需持有 s.mu。
func (s *APIServer) sweepCache() {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	now := time.Now()
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > s.cacheTTL {
			_ = os.Remove(filepath.Join(s.cacheDir, e.Name()))
			continue
		}
		items = append(items, item{path: filepath.Join(s.cacheDir, e.Name()), size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	if total <= s.cacheMax {
		return
	}
	// 最旧优先淘汰，直到降到上限的 80%。
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	target := s.cacheMax * 4 / 5
	for _, it := range items {
		if total <= target {
			break
		}
		if err := os.Remove(it.path); err == nil {
			total -= it.size
		}
	}
}

func (s *APIServer) cacheStatsLocked() (int, int64) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return 0, 0
	}
	var total int64
	var count int
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		count++
		total += info.Size()
	}
	return count, total
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorEnvelope{Error: apiError{Code: code, Message: msg, Type: "tts_error"}})
}
