package app

// Agent 路径/preset 的自愈:配置里存的是旧发布包路径时,按「可执行文件旁边」的
// 常见布局回退,避免删包/换包后机器人直接报「路径不存在」。
//
// 只回退到真实存在的文件;找不到仍返回原值,让上层给出可读错误。

import (
	"os"
	"path/filepath"
	"strings"
)

func resolveRuntimePath(pref, exeDir string) string {
	if fileExists(pref) {
		return pref
	}
	names := []string{"ada.exe", "ada"}
	candidates := []string{strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME"))}
	for _, name := range names {
		candidates = append(candidates,
			filepath.Join(exeDir, name),
			filepath.Join(exeDir, "..", "bin", name),
			filepath.Join(exeDir, "..", "..", "ada_go", "bin", name),
			filepath.Join(exeDir, "..", "ada_go", "bin", name),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			abs, err := filepath.Abs(c)
			if err != nil {
				return c
			}
			return abs
		}
	}
	return pref
}

func resolveAgentPreset(pref, exeDir string) string {
	if fileExists(pref) {
		return pref
	}
	candidates := []string{
		strings.TrimSpace(os.Getenv("ADA_GO_AGENT_PRESET")),
		filepath.Join(exeDir, "..", "presets", "acp-release.preset.json"),
		filepath.Join(exeDir, "..", "presets", "agent-release.preset.json"),
		filepath.Join(exeDir, "..", "presets", "agent-real-release.preset.json"),
		filepath.Join(exeDir, "..", "..", "presets", "acp-release.preset.json"),
		filepath.Join(exeDir, "..", "..", "ada_go", "examples", "agent", "agent.preset.json"),
	}
	for _, c := range candidates {
		if fileExists(c) {
			abs, err := filepath.Abs(c)
			if err != nil {
				return c
			}
			return abs
		}
	}
	return pref
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
