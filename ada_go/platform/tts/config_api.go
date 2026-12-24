package tts

// 管理页配置接口：按引擎托管凭据与运行参数，脱敏回显、热更新并持久化到中继配置文件。
// 鉴权由外层 /v1/ 中间件完成，写入后无需重启 ada-relay 即可生效。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// ProviderConfigPatch 是单个引擎的可更新字段。
// 指针语义：nil 表示保持原值；非 nil 的空字符串表示清空该字段。
type ProviderConfigPatch struct {
	APIKey    *string `json:"apiKey,omitempty"`
	SecretID  *string `json:"secretId,omitempty"`
	SecretKey *string `json:"secretKey,omitempty"`
	BaseURL   *string `json:"baseUrl,omitempty"`
	Model     *string `json:"model,omitempty"`
	Voice     *string `json:"voice,omitempty"`
	Region    *string `json:"region,omitempty"`
}

// ConfigUpdateRequest 是管理页保存配置的请求体（支持部分更新）。
type ConfigUpdateRequest struct {
	DefaultProvider *string                        `json:"defaultProvider,omitempty"`
	Fallbacks       *[]string                      `json:"fallbacks,omitempty"`
	Providers       map[string]ProviderConfigPatch `json:"providers,omitempty"`
}

// ProviderConfigView 是脱敏后的单引擎配置视图，绝不包含明文密钥。
type ProviderConfigView struct {
	Ready        bool   `json:"ready"`
	HasAPIKey    bool   `json:"hasApiKey"`
	APIKeyHint   string `json:"apiKeyHint,omitempty"`
	HasSecretID  bool   `json:"hasSecretId"`
	SecretIDHint string `json:"secretIdHint,omitempty"`
	HasSecretKey bool   `json:"hasSecretKey"`
	Voice        string `json:"voice,omitempty"`
	Model        string `json:"model,omitempty"`
	BaseURL      string `json:"baseUrl,omitempty"`
	Region       string `json:"region,omitempty"`
}

// ConfigView 是 GET/POST /v1/tts/config 的响应体。
type ConfigView struct {
	DefaultProvider string                        `json:"defaultProvider"`
	Fallbacks       []string                      `json:"fallbacks"`
	Providers       map[string]ProviderConfigView `json:"providers"`
	Persisted       bool                          `json:"persisted"`
	ConfigFile      string                        `json:"configFile,omitempty"`
}

func (s *APIServer) configView(snap *APIConfig) ConfigView {
	view := ConfigView{
		DefaultProvider: snap.DefaultProvider,
		Fallbacks:       append([]string{}, snap.Fallbacks...),
		Providers:       make(map[string]ProviderConfigView, len(snap.Providers)),
		Persisted:       s.configFile != "",
		ConfigFile:      s.configFile,
	}
	for k, v := range snap.Providers {
		c := v
		c.Provider = k
		c = NormalizeConfig(c)
		item := ProviderConfigView{
			Ready:        ValidateConfig(c) == nil,
			HasAPIKey:    c.APIKey != "",
			APIKeyHint:   maskSecret(c.APIKey),
			HasSecretID:  c.SecretID != "",
			SecretIDHint: maskSecret(c.SecretID),
			HasSecretKey: c.SecretKey != "",
			Voice:        c.Voice,
			Model:        c.Model,
			BaseURL:      c.BaseURL,
			Region:       c.Region,
		}
		view.Providers[k] = item
	}
	return view
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= 8 {
		return "****"
	}
	prefix := 4
	if len(runes) >= 12 {
		prefix = 6
	}
	return string(runes[:prefix]) + "****" + string(runes[len(runes)-4:])
}

func (s *APIServer) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.configView(s.config()))
}

func (s *APIServer) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "invalid_request", "请求体过大（上限 1 MiB）")
		return
	}
	var req ConfigUpdateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "请求不是合法 JSON: "+err.Error())
		return
	}

	next := *s.config()
	// 复制 providers map，避免改动正在服务的旧快照。
	providers := make(map[string]Config, len(next.Providers))
	for k, v := range next.Providers {
		providers[k] = v
	}
	next.Providers = providers

	if req.DefaultProvider != nil {
		p := strings.ToLower(strings.TrimSpace(*req.DefaultProvider))
		if p == ProviderAda || ProviderByID(p) == nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "不支持的默认引擎: "+p)
			return
		}
		next.DefaultProvider = p
	}
	if req.Fallbacks != nil {
		var list []string
		seen := map[string]bool{}
		for _, raw := range *req.Fallbacks {
			p := strings.ToLower(strings.TrimSpace(raw))
			if p == "" {
				continue
			}
			if p == ProviderAda || ProviderByID(p) == nil {
				writeAPIError(w, http.StatusBadRequest, "invalid_request", "不支持的降级引擎: "+p)
				return
			}
			if !seen[p] {
				seen[p] = true
				list = append(list, p)
			}
		}
		next.Fallbacks = list
	}
	for rawID, patch := range req.Providers {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if id == ProviderAda || ProviderByID(id) == nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request", "不支持的引擎: "+id)
			return
		}
		c := providers[id]
		c.Provider = id
		applyPatch(&c, patch)
		c = NormalizeConfig(c)
		if ValidateConfig(c) != nil {
			// 凭据已清空：移除该引擎条目，避免管理页误显示「已配置」。
			delete(providers, id)
			continue
		}
		providers[id] = c
	}

	if s.configFile != "" {
		if err := s.persistConfig(next); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "persist_failed", "保存配置文件失败: "+err.Error())
			return
		}
	}
	s.cfg.Store(&next)
	s.logf("[tts] 配置已更新: 默认=%s 已配置=%v", next.DefaultProvider, s.configuredEngines())
	writeJSON(w, http.StatusOK, s.configView(&next))
}

func applyPatch(c *Config, p ProviderConfigPatch) {
	if p.APIKey != nil {
		c.APIKey = strings.TrimSpace(*p.APIKey)
	}
	if p.SecretID != nil {
		c.SecretID = strings.TrimSpace(*p.SecretID)
	}
	if p.SecretKey != nil {
		c.SecretKey = strings.TrimSpace(*p.SecretKey)
	}
	if p.BaseURL != nil {
		c.BaseURL = strings.TrimSpace(*p.BaseURL)
	}
	if p.Model != nil {
		c.Model = strings.TrimSpace(*p.Model)
	}
	if p.Voice != nil {
		c.Voice = strings.TrimSpace(*p.Voice)
	}
	if p.Region != nil {
		c.Region = strings.TrimSpace(*p.Region)
	}
}

// persistConfig 只替换配置文件中的 tts 段，保留 listen/token 等其他字段，并原子替换文件。
func (s *APIServer) persistConfig(cfg APIConfig) error {
	path := s.configFile
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("读取配置属性失败: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取配置失败: %w", err)
	}
	doc := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("解析配置失败: %w", err)
	}
	ttsRaw, err := json.MarshalIndent(cfg, "  ", "  ")
	if err != nil {
		return err
	}
	doc["tts"] = ttsRaw
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), ".ada-relay-config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换配置文件失败: %w", err)
	}
	return nil
}
