package app

// Agent 路径/preset 自愈的单元测试:发布包同目录、仓库开发布局、已存在路径优先。

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRuntimePathPackage(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	writeFile(t, filepath.Join(bin, "ada.exe"))
	got := resolveRuntimePath(filepath.Join(root, "old-package", "bin", "ada.exe"), bin)
	if got != filepath.Join(bin, "ada.exe") {
		t.Fatalf("应回退到同目录 ada.exe,得到 %s", got)
	}
}

func TestResolveRuntimePathRepo(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	chatBin := filepath.Join(root, "ada_chat", "bin")
	writeFile(t, filepath.Join(root, "ada_go", "bin", "ada.exe"))
	got := resolveRuntimePath("", chatBin)
	if got != filepath.Join(root, "ada_go", "bin", "ada.exe") {
		t.Fatalf("开发布局应找到 ada_go/bin/ada.exe,得到 %s", got)
	}
}

func TestResolveAgentPreset(t *testing.T) {
	t.Setenv("ADA_GO_AGENT_PRESET", "")
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	preset := filepath.Join(root, "presets", "rpc-release.preset.json")
	writeFile(t, preset)
	got := resolveAgentPreset(filepath.Join(root, "old", "presets", "rpc-release.preset.json"), bin)
	if got != preset {
		t.Fatalf("应回退到包内 presets,得到 %s", got)
	}
}

func TestResolveKeepsExisting(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	valid := filepath.Join(root, "custom", "ada.exe")
	writeFile(t, valid)
	preset := filepath.Join(root, "custom", "my.preset.json")
	writeFile(t, preset)
	bin := filepath.Join(root, "bin")
	writeFile(t, filepath.Join(bin, "ada.exe"))
	writeFile(t, filepath.Join(root, "presets", "rpc-release.preset.json"))
	if got := resolveRuntimePath(valid, bin); got != valid {
		t.Fatalf("已存在路径应保留,得到 %s", got)
	}
	if got := resolveAgentPreset(preset, bin); got != preset {
		t.Fatalf("已存在 preset 应保留,得到 %s", got)
	}
}

// TestUpgradeBundledRuntimePath 守住升级旧配置：用户以前自动发现并写回的旧发布包
// 运行时/同包 preset，应改随当前发布包一起切换，否则新版 ada_chat 会继续启动旧
// agent（新工具被报未知）。
func TestUpgradeBundledRuntimePath(t *testing.T) {
	root := t.TempDir()
	oldRoot := filepath.Join(root, "ada-0.2.2-windows-amd64")
	newRoot := filepath.Join(root, "ada-0.2.3-windows-amd64")
	bin := filepath.Join(newRoot, "bin")
	oldRuntime := filepath.Join(oldRoot, "bin", "ada.exe")
	oldPreset := filepath.Join(oldRoot, "presets", "rpc-release.preset.json")
	newPreset := filepath.Join(newRoot, "presets", "rpc-release.preset.json")
	writeFile(t, oldRuntime)
	writeFile(t, oldPreset)
	writeFile(t, filepath.Join(bin, "ada.exe"))
	writeFile(t, newPreset)

	p := Prefs{RuntimePath: oldRuntime, AgentPreset: oldPreset}
	if !upgradeBundledRuntimePath(&p, bin) {
		t.Fatal("旧发布包路径应随当前包升级")
	}
	if p.RuntimePath != filepath.Join(bin, "ada.exe") || p.AgentPreset != newPreset {
		t.Fatalf("升级后的路径不对: runtime=%q preset=%q", p.RuntimePath, p.AgentPreset)
	}

	// 用户另配的 preset 不能被替换；运行时仍可升级。
	p = Prefs{RuntimePath: oldRuntime, AgentPreset: filepath.Join(root, "custom", "mine.preset.json")}
	writeFile(t, p.AgentPreset)
	if !upgradeBundledRuntimePath(&p, bin) || p.AgentPreset != filepath.Join(root, "custom", "mine.preset.json") {
		t.Fatalf("不应改自定义 preset: %+v", p)
	}

	// 自定义目录不是 ada-X 发布包 → 不动。
	custom := filepath.Join(root, "custom", "ada.exe")
	writeFile(t, custom)
	p = Prefs{RuntimePath: custom}
	if upgradeBundledRuntimePath(&p, bin) || p.RuntimePath != custom {
		t.Fatalf("任意自定义运行时不应被覆盖: %+v", p)
	}
	// 列版本不比配置新 → 不动。
	p = Prefs{RuntimePath: filepath.Join(root, "ada-0.2.4-windows-amd64", "bin", "ada.exe")}
	if upgradeBundledRuntimePath(&p, bin) {
		t.Fatal("比随包 runtime 新的路径不应被降级")
	}
}

// TestUpgradeBundledRuntimePathDevSnapshots 守住同一基线下的开发快照升级:
// dev.5 与 dev.6 的核心版本同为 0.3.0,不能因此把旧 agent 留在配置里。
func TestUpgradeBundledRuntimePathDevSnapshots(t *testing.T) {
	root := t.TempDir()
	oldRoot := filepath.Join(root, "ada-0.3.0-dev.5-windows-amd64")
	newRoot := filepath.Join(root, "ada-0.3.0-dev.6-windows-amd64")
	stableRoot := filepath.Join(root, "ada-0.3.0-windows-amd64")
	oldBin, newBin, stableBin := filepath.Join(oldRoot, "bin"), filepath.Join(newRoot, "bin"), filepath.Join(stableRoot, "bin")
	oldRuntime, newRuntime, stableRuntime := filepath.Join(oldBin, "ada.exe"), filepath.Join(newBin, "ada.exe"), filepath.Join(stableBin, "ada.exe")
	oldPreset := filepath.Join(oldRoot, "presets", "rpc-release.preset.json")
	newPreset := filepath.Join(newRoot, "presets", "rpc-release.preset.json")
	stablePreset := filepath.Join(stableRoot, "presets", "rpc-release.preset.json")
	for _, path := range []string{oldRuntime, newRuntime, stableRuntime, oldPreset, newPreset, stablePreset} {
		writeFile(t, path)
	}

	// dev.5 → dev.6:同基线也必须随包升级运行时与同包 preset。
	p := Prefs{RuntimePath: oldRuntime, AgentPreset: oldPreset}
	if !upgradeBundledRuntimePath(&p, newBin) {
		t.Fatal("同一基线的较新 dev 快照应升级")
	}
	if p.RuntimePath != newRuntime || p.AgentPreset != newPreset {
		t.Fatalf("dev 快照升级后的路径不对: runtime=%q preset=%q", p.RuntimePath, p.AgentPreset)
	}

	// dev.6 配置遇到 dev.5 随包:不能降级。
	newer := Prefs{RuntimePath: newRuntime, AgentPreset: newPreset}
	if upgradeBundledRuntimePath(&newer, oldBin) || newer.RuntimePath != newRuntime {
		t.Fatalf("较新的 dev 快照不应被旧包降级: %+v", newer)
	}

	// dev 快照低于同核心版本的正式版:允许升级到正式版。
	snapshot := Prefs{RuntimePath: newRuntime, AgentPreset: newPreset}
	if !upgradeBundledRuntimePath(&snapshot, stableBin) || snapshot.RuntimePath != stableRuntime || snapshot.AgentPreset != stablePreset {
		t.Fatalf("dev 快照应能升级到同核心版本正式版: %+v", snapshot)
	}

	// 正式版不能被 dev 快照替换。
	stable := Prefs{RuntimePath: stableRuntime, AgentPreset: stablePreset}
	if upgradeBundledRuntimePath(&stable, newBin) || stable.RuntimePath != stableRuntime {
		t.Fatalf("正式版不应降级为 dev 快照: %+v", stable)
	}
}
