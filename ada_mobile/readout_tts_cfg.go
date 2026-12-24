package main

import (
	"strings"

	"ada_mobile/internal/tts"
)

// 本文件管理「朗读服务」各引擎的配置持久化与表单信号同步：
// 每个引擎在 ttsProfiles 里各存一份配置，切换引擎时先把当前表单写回旧引擎，
// 再载入新引擎上次填过的 Key/音色/模型，切换来回不丢已填凭据。

func (a *app) loadTTSProfiles(saved map[string]tts.Config, activeProvider string) {
	a.ttsProfilesMu.Lock()
	if a.ttsProfiles == nil {
		a.ttsProfiles = map[string]tts.Config{}
	}
	for k, v := range saved {
		if strings.TrimSpace(k) != "" {
			a.ttsProfiles[k] = tts.NormalizeConfig(v)
		}
	}
	a.ttsProfilesMu.Unlock()

	// 移动端只保留聚合服务：旧配置里若存有 Edge/DeepSeek 等直连引擎，
	// 将其已填令牌迁移为聚合服务令牌，并强制切换到唯一可用引擎。
	if p := a.ttsProfiles[tts.DefaultTTSProvider]; p.APIKey == "" {
		for _, old := range a.ttsProfiles {
			if strings.TrimSpace(old.APIKey) != "" {
				p.APIKey = old.APIKey
				a.ttsProfiles[tts.DefaultTTSProvider] = p
				break
			}
		}
	}
	a.ttsProvider.Set(tts.DefaultTTSProvider)
	a.applyTTSConfigToSignals(a.profileFor(a.ttsProvider.Peek()))
}

func (a *app) profileFor(id string) tts.Config {
	a.ttsProfilesMu.Lock()
	defer a.ttsProfilesMu.Unlock()
	return a.ttsProfiles[id]
}

func (a *app) applyTTSConfigToSignals(c tts.Config) {
	c = tts.NormalizeConfig(c)
	a.ttsKey.Set(c.APIKey)
	a.ttsBaseURL.Set(c.BaseURL)
	a.ttsVoice.Set(c.Voice)
	a.ttsModelName.Set(c.Model)
	a.ttsSecretID.Set(c.SecretID)
	a.ttsSecretKey.Set(c.SecretKey)
	a.ttsRegion.Set(c.Region)
}

func (a *app) currentTTSFormConfig() tts.Config {
	key := strings.TrimSpace(a.ttsKey.Peek())
	if key == "" {
		// 聚合服务与中继共用令牌：未单独填写时直接沿用中继连接令牌。
		key = strings.TrimSpace(a.token.Peek())
	}
	return tts.Config{
		Provider:  a.ttsProvider.Peek(),
		APIKey:    key,
		BaseURL:   a.ttsBaseURL.Peek(),
		Voice:     a.ttsVoice.Peek(),
		Model:     a.ttsModelName.Peek(),
		SecretID:  a.ttsSecretID.Peek(),
		SecretKey: a.ttsSecretKey.Peek(),
		Region:    a.ttsRegion.Peek(),
	}
}

// currentTTSConfig 取当前生效的朗读配置（含表单单里未点保存的即时输入）。
func (a *app) currentTTSConfig() tts.Config {
	return tts.NormalizeConfig(a.currentTTSFormConfig())
}

func (a *app) captureCurrentTTSProfile() {
	c := a.currentTTSFormConfig()
	if c.Provider == "" {
		return
	}
	a.ttsProfilesMu.Lock()
	defer a.ttsProfilesMu.Unlock()
	if a.ttsProfiles == nil {
		a.ttsProfiles = map[string]tts.Config{}
	}
	a.ttsProfiles[c.Provider] = c
}

func (a *app) snapshotTTSProfiles() map[string]tts.Config {
	c := a.currentTTSFormConfig()
	a.ttsProfilesMu.Lock()
	defer a.ttsProfilesMu.Unlock()
	if a.ttsProfiles == nil {
		a.ttsProfiles = map[string]tts.Config{}
	}
	if c.Provider != "" {
		a.ttsProfiles[c.Provider] = c
	}
	out := make(map[string]tts.Config, len(a.ttsProfiles))
	for k, v := range a.ttsProfiles {
		out[k] = v
	}
	return out
}

// setTTSProvider 切换当前朗读引擎并立即保存（不同引擎各自的 Key/音色互不覆盖）。
func (a *app) setTTSProvider(id string) {
	if tts.ProviderByID(id) == nil {
		return
	}
	if a.ttsProvider.Peek() != id {
		a.captureCurrentTTSProfile()
		a.ttsProvider.Set(id)
		a.applyTTSConfigToSignals(a.ttsProfiles[id])
	}
	// 若该引擎已有推荐音色且当前音色为空或属于其它引擎格式，载入推荐默认音色。
	c := a.currentTTSConfig()
	a.ttsVoice.Set(c.Voice)
	a.saveConfig()
}

func (a *app) selectTTSVoice(voice string) {
	a.ttsVoice.Set(voice)
	a.saveConfig()
}

func (a *app) saveTTSSettings() {
	a.captureCurrentTTSProfile()
	a.saveConfig()
	a.toast("朗读设置已保存")
}

func (a *app) saveTTSSettingsSilent() {
	a.captureCurrentTTSProfile()
	a.saveConfig()
}
