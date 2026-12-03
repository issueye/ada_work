package catalog

import (
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// Switch 描述一次「按宿主选择改清单」的机械动作:启用一个 provider、停用另一个、
// 合并配置并改写 agent 的模型。它不读环境变量、不认识具体 provider:
// 清单 id、配置与默认值全部由调用方(host)传入,catalog 只做清单推导。
type Switch struct {
	// EnableID 是要启用的 provider 清单 id,必须存在于 manifests。
	EnableID string
	// DisableID 是要停用的另一个 provider 清单 id;不存在时忽略。
	DisableID string
	// AgentID 是要改写 model 的 agent 清单 id;为空时不改写。
	AgentID string
	// Config 合并进启用清单的配置。
	Config map[string]any
	// Model 写进 AgentID 清单的 model;为空时保持 preset 原值。
	Model string
}

// ApplySwitch 按宿主的 Switch 改清单;EnableID 不在 preset 时报错,不静默回落
// (否则宿主会以为自己选的 provider 生效了,实际仍在用 preset 默认)。
func ApplySwitch(manifests []*plugin.Manifest, sw Switch) error {
	enable := findManifest(manifests, sw.EnableID)
	if enable == nil {
		return fmt.Errorf("preset 不包含 %s,无法按宿主选择启用", sw.EnableID)
	}
	enable.Disabled = false
	if disable := findManifest(manifests, sw.DisableID); disable != nil {
		disable.Disabled = true
	}
	for key, value := range sw.Config {
		setManifestConfig(enable, key, value)
	}
	if sw.AgentID != "" && sw.Model != "" {
		setManifestConfig(findManifest(manifests, sw.AgentID), "model", sw.Model)
	}
	return nil
}

// Enabled 报告 preset 里是否有这个清单 id 且未被禁用。它只读清单数据,
// 让宿主在「没显式选 provider」时判断某实现是否已经在生效,而不改写它的启用状态。
func Enabled(manifests []*plugin.Manifest, id string) bool {
	m := findManifest(manifests, id)
	return m != nil && !m.Disabled
}

// PickModel 按 provider 清单的 models/defaultModel 选模型:want 在列表里就用它,
// 否则回落到清单默认模型,再退到 fallback。它只读清单数据,不判断 provider 类型。
func PickModel(manifests []*plugin.Manifest, id, want, fallback string) string {
	m := findManifest(manifests, id)
	if m == nil {
		return fallback
	}
	want = strings.TrimSpace(want)
	if want != "" {
		if models, ok := m.Config["models"].([]any); ok {
			for _, item := range models {
				if mm, ok := item.(map[string]any); ok {
					if mid, ok := mm["id"].(string); ok && strings.TrimSpace(mid) == want {
						return want
					}
				}
			}
		}
	}
	if v, ok := m.Config["defaultModel"].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if models, ok := m.Config["models"].([]any); ok && len(models) > 0 {
		if first, ok := models[0].(map[string]any); ok {
			if mid, ok := first["id"].(string); ok && strings.TrimSpace(mid) != "" {
				return strings.TrimSpace(mid)
			}
		}
	}
	return fallback
}

// PickNonBlank 返回第一个去掉空白后非空的值;全为空时返回空串。
// 它只做字符串选择,宿主把「缺省值」作为参数传进来。
func PickNonBlank(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// findManifest 按 id 查找清单;preset 收口后清单可能不存在。
func findManifest(manifests []*plugin.Manifest, id string) *plugin.Manifest {
	for _, m := range manifests {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// setManifestConfig 写入清单配置(nil Config 与 nil 清单都要安全)。
func setManifestConfig(m *plugin.Manifest, key string, value any) {
	if m == nil {
		return
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	m.Config[key] = value
}
