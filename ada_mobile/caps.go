package main

import (
	"sort"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// capTool 是「能力」页展示的一个工具。
type capTool struct {
	Name      string
	Summary   string
	Source    string
	ReadOnly  bool
	Tags      []string
	TimeoutMs int64
}

// capPlugin 是「能力」页展示的一个插件。
type capPlugin struct {
	ID          string
	Name        string
	Version     string
	Kind        string
	Description string
	Trust       string
	Tools       []string
	Caps        []string
}

// capsInfo 是 hello 握手带回的能力快照。
type capsInfo struct {
	Server  string
	Tools   []capTool
	Plugins []capPlugin
}

// buildCapTools 优先用 hello 里的明细；旧服务端只有名称列表时回退成名称项。
func buildCapTools(caps control.ServerCaps) []capTool {
	out := make([]capTool, 0, len(caps.ToolDetails)+len(caps.Tools))
	if len(caps.ToolDetails) > 0 {
		for _, d := range caps.ToolDetails {
			if d.Name == "" {
				continue
			}
			out = append(out, capTool{
				Name:      d.Name,
				Summary:   d.Summary,
				Source:    d.Source,
				ReadOnly:  d.ReadOnly,
				Tags:      append([]string(nil), d.Tags...),
				TimeoutMs: d.TimeoutMs,
			})
		}
	} else {
		for _, name := range caps.Tools {
			if name != "" {
				out = append(out, capTool{Name: name})
			}
		}
	}
	return out
}

// buildCapPlugins 优先用插件明细；没有明细时退回插件 id 列表。
func buildCapPlugins(caps control.ServerCaps) []capPlugin {
	out := make([]capPlugin, 0, len(caps.PluginDetails)+len(caps.Plugins))
	if len(caps.PluginDetails) > 0 {
		for _, d := range caps.PluginDetails {
			if d.ID == "" {
				continue
			}
			name := d.Name
			if name == "" {
				name = d.ID
			}
			out = append(out, capPlugin{
				ID:          d.ID,
				Name:        name,
				Version:     d.Version,
				Kind:        d.Kind,
				Description: d.Description,
				Trust:       d.Trust,
				Tools:       append([]string(nil), d.Tools...),
				Caps:        append([]string(nil), d.Caps...),
			})
		}
	} else {
		for _, id := range caps.Plugins {
			if id != "" {
				out = append(out, capPlugin{ID: id, Name: id})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// trustLabel 把插件信任等级映射成界面文案。
func trustLabel(trust string) string {
	switch trust {
	case "builtin":
		return "内置"
	case "verified":
		return "已验证"
	case "community":
		return "社区"
	case "":
		return ""
	default:
		return trust
	}
}
