package app

// Agent 路径/preset 的自愈:配置里存的是旧发布包路径时,按「可执行文件旁边」的
// 常见布局回退,避免删包/换包后机器人直接报「路径不存在」。
//
// 只回退到真实存在的文件;找不到仍返回原值,让上层给出可读错误。

import (
	"os"
	"path/filepath"
	"strconv"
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
		filepath.Join(exeDir, "..", "presets", "rpc-release.preset.json"),
		filepath.Join(exeDir, "..", "presets", "agent-release.preset.json"),
		filepath.Join(exeDir, "..", "presets", "agent-real-release.preset.json"),
		filepath.Join(exeDir, "..", "..", "presets", "rpc-release.preset.json"),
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

// upgradeBundledRuntimePath 修复升级后仍用旧发布包运行时的老配置。
//
// 发布包的 bin/ 旁边自带同版本的 ada.exe 与 presets/。旧版 New 曾把自动发现的
// 运行时绝对路径写回 Prefs；之后换发布包时旧路径仍存在，于是继续启动旧 agent
// （新工具自然不认识）。这里只在「配置路径是另一个 ada-X 发布包且版本更新
// 的随包运行时在旁」时切换，不覆盖任意自定义路径。随包 runtime/preset 布局不一致
// 或版本不新时保持原值。
func upgradeBundledRuntimePath(p *Prefs, exeDir string) bool {
	if p == nil || p.RuntimePath == "" {
		return false
	}
	var bundledRuntime string
	for _, name := range []string{"ada.exe", "ada"} {
		c := filepath.Join(exeDir, name)
		if fileExists(c) {
			bundledRuntime = c
			break
		}
	}
	if bundledRuntime == "" {
		return false
	}
	oldRoot, oldVer, oldOK := adaReleasePath(p.RuntimePath)
	_, newVer, newOK := adaReleasePath(bundledRuntime)
	if !oldOK || !newOK || !isValidSemver(newVer) || !isValidSemver(oldVer) ||
		compareSemver(newVer, oldVer) <= 0 {
		return false
	}
	p.RuntimePath = bundledRuntime
	// 旧 preset 是旧包自带的就一起换；用户另配的 preset 留在原处。
	if presetRoot, _, ok := adaReleasePath(p.AgentPreset); ok && strings.EqualFold(presetRoot, oldRoot) {
		if next := bundledReleasePreset(exeDir); next != "" {
			p.AgentPreset = next
		}
	}
	return true
}

// bundledReleasePreset 找随当前发布包分发的 agent preset（不经环境变量）。
func bundledReleasePreset(exeDir string) string {
	for _, rel := range [][]string{
		{"..", "presets", "rpc-release.preset.json"},
		{"..", "presets", "agent-release.preset.json"},
		{"..", "presets", "agent-real-release.preset.json"},
	} {
		c := filepath.Join(append([]string{exeDir}, rel...)...)
		if fileExists(c) {
			return c
		}
	}
	return ""
}

// adaReleasePath 从路径中的 ada-<semver>-<os>-<arch> 目录识别发布包根与版本。
// 自定义目录不匹配时返回 ok=false，调用方不会触碰那条配置。
func adaReleasePath(path string) (root, version string, ok bool) {
	p := filepath.Clean(strings.TrimSpace(path))
	if p == "." || p == "" {
		return "", "", false
	}
	for i := 0; i < 6; i++ {
		base := filepath.Base(p)
		if strings.HasPrefix(base, "ada-") {
			if v, valid := adaReleaseVersion(base); valid {
				return p, v, true
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return "", "", false
}

// adaReleaseVersion 从 ada-<version>[-<goos>-<goarch>] 目录名取完整版本。
// dev 快照必须保留 -dev.N 后缀:同一基线下每次重打版本不同,丢掉后缀会被误判成同版。
func adaReleaseVersion(base string) (string, bool) {
	rest := strings.TrimPrefix(base, "ada-")
	if rest == base || rest == "" {
		return "", false
	}
	if isValidSemver(rest) {
		return rest, true
	}
	core, tail, found := strings.Cut(rest, "-")
	if !found || !isValidStableSemver(core) {
		return "", false
	}
	version := core
	if strings.HasPrefix(tail, "dev.") {
		dev := strings.TrimPrefix(tail, "dev.")
		if cut := strings.IndexByte(dev, '-'); cut >= 0 {
			dev = dev[:cut]
		}
		if !isValidDevNumber(dev) {
			return "", false
		}
		version += "-dev." + dev
	}
	return version, true
}

func isValidSemver(v string) bool {
	if isValidStableSemver(v) {
		return true
	}
	core, dev, found := strings.Cut(v, "-dev.")
	return found && isValidStableSemver(core) && isValidDevNumber(dev)
}

func isValidStableSemver(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func isValidDevNumber(v string) bool {
	if v == "" || v == "0" || (len(v) > 1 && v[0] == '0') {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func compareSemver(a, b string) int {
	ac, an, apre := splitDevVersion(a)
	bc, bn, bpre := splitDevVersion(b)
	ap, bp := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := 0; i < 3; i++ {
		av, _ := strconv.Atoi(ap[i])
		bv, _ := strconv.Atoi(bp[i])
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	// 同一核心版本:正式版 > dev 快照,快照之间按 N 比较。
	if apre != bpre {
		if apre {
			return -1
		}
		return 1
	}
	if apre {
		if an < bn {
			return -1
		}
		if an > bn {
			return 1
		}
	}
	return 0
}

func splitDevVersion(v string) (core string, number int, prerelease bool) {
	base, dev, found := strings.Cut(v, "-dev.")
	if !found {
		return v, 0, false
	}
	n, _ := strconv.Atoi(dev)
	return base, n, true
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
