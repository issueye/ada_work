package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamsandbox "github.com/issueye/ada_go_v2/plugins/seam/sandbox"
)

// permissionManifests 与发布 preset 同构:fs/shell 能力已启用,沙箱栈默认被 disable,
// 权限档位要把它打开;命令工具默认在,只读档要停掉会写东西的那几个。
func permissionManifests() []*plugin.Manifest {
	return []*plugin.Manifest{
		{ID: "seam-fs"}, {ID: "fs-local"},
		{ID: "seam-shell"}, {ID: "shell-local"},
		{ID: "seam-sandbox", Disabled: true},
		{ID: "sandbox-none", Disabled: true, Config: map[string]any{"mode": "workspace-write"}},
		{ID: "fs-sandbox", Disabled: true, Config: map[string]any{}},
		{ID: "shell-guard", Config: map[string]any{"backend": "sandbox-none"}},
		{ID: "shell-helper"}, {ID: "background-helper"}, {ID: "command-helper"}, {ID: "git-helper"},
	}
}

func getenvOf(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

// TestPermissionOverrideModes 守住三档到沙箱模式的映射:档位必须同时打开
// seam-sandbox / sandbox-none / fs-sandbox,并写到 sandbox-none 的 mode。
func TestPermissionOverrideModes(t *testing.T) {
	for _, tt := range []struct {
		perm string
		mode seamsandbox.Mode
	}{
		{"read-only", seamsandbox.ModeReadOnly},
		{"workspace-write", seamsandbox.ModeWorkspaceWrite},
		{"danger-full-access", seamsandbox.ModeDanger},
	} {
		ms := permissionManifests()
		if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: tt.perm})); err != nil {
			t.Fatalf("%s 覆盖失败: %v", tt.perm, err)
		}
		for _, id := range []string{"seam-sandbox", "sandbox-none"} {
			if m := manifestByID(ms, id); m == nil || m.Disabled {
				t.Fatalf("%s 档位应启用 %s", tt.perm, id)
			}
		}
		if got := manifestByID(ms, "sandbox-none").Config["mode"]; got != string(tt.mode) {
			t.Fatalf("%s 档位 mode=%v, want %s", tt.perm, got, tt.mode)
		}

		// fs-sandbox 只在只读档强制打开:另外两档靠 fs-local 的根目录约束,
		// 打开策略装饰器会连带关掉 node:fs。
		wantPolicy := tt.mode == seamsandbox.ModeReadOnly
		if got := manifestByID(ms, "fs-sandbox").Disabled; got != !wantPolicy {
			t.Fatalf("%s 档位 fs-sandbox disabled=%v, want %v", tt.perm, got, !wantPolicy)
		}
		if wantPolicy {
			if got := manifestByID(ms, "fs-sandbox").Config["backend"]; got != "sandbox-none" {
				t.Fatalf("%s 档位 fs-sandbox backend=%v", tt.perm, got)
			}
		}

		// 只有完全权限打开 /host 宿主路径;另外两档保持关闭(文件与命令目录同一开关)。
		for _, id := range []string{"fs-local", "shell-local"} {
			if got := manifestByID(ms, id).Config["allowHost"]; got != (tt.mode == seamsandbox.ModeDanger) {
				t.Fatalf("%s 档位 %s allowHost=%v", tt.perm, id, got)
			}
		}

		// 只读档停掉会执行命令的工具;git_status 这类只读工具保留。
		for _, id := range []string{"shell-helper", "background-helper", "command-helper"} {
			if got := manifestByID(ms, id).Disabled; got != wantPolicy {
				t.Fatalf("%s 档位 %s disabled=%v, want %v", tt.perm, id, got, wantPolicy)
			}
		}
		if manifestByID(ms, "git-helper").Disabled {
			t.Fatalf("%s 档位不应停掉只读的 git-helper", tt.perm)
		}
	}
}

// TestPermissionOverrideNoCapabilities 没有 fs/shell 能力的 preset 不做改动,也不报错。
func TestPermissionOverrideNoCapabilities(t *testing.T) {
	ms := []*plugin.Manifest{
		{ID: "seam-tools"}, {ID: "tool-helper"},
		{ID: "sandbox-none", Disabled: true, Config: map[string]any{"mode": "workspace-write"}},
	}
	if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: "read-only"})); err != nil {
		t.Fatalf("没有文件/命令能力时不应报错: %v", err)
	}
	if !manifestByID(ms, "sandbox-none").Disabled {
		t.Fatal("没有文件/命令能力时不应改动 preset")
	}
}

// TestPermissionOverrideWithoutShellGuard 只有 shell 没有 shell-guard 的 preset
// 不必被要求装沙箱栈:那种 preset 的命令本来就不受模式约束。
func TestPermissionOverrideWithoutShellGuard(t *testing.T) {
	ms := []*plugin.Manifest{
		{ID: "seam-shell"}, {ID: "shell-local"}, {ID: "shell-helper"},
		{ID: "sandbox-none", Disabled: true, Config: map[string]any{}},
	}
	if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: "workspace-write"})); err != nil {
		t.Fatalf("没有 shell-guard 时不应要求沙箱栈: %v", err)
	}
	if !manifestByID(ms, "sandbox-none").Disabled {
		t.Fatal("没有 shell-guard 时不应启用沙箱后端")
	}
	if got := manifestByID(ms, "sandbox-none").Config["mode"]; got != "workspace-write" {
		t.Fatalf("模式仍应写进候选后端: %v", got)
	}

	// 只读档仍要停掉命令工具。
	if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: "read-only"})); err != nil {
		t.Fatalf("只读档覆盖失败: %v", err)
	}
	if !manifestByID(ms, "shell-helper").Disabled {
		t.Fatal("只读档应停掉 shell-helper")
	}
}

// TestPermissionOverrideEmptyAndInvalid 空值跟随 preset;未知档位与缺插件报错,
// 不能静默回落到某个模式。
func TestPermissionOverrideEmptyAndInvalid(t *testing.T) {
	ms := permissionManifests()
	if err := permissionOverride(ms, getenvOf(nil)); err != nil {
		t.Fatalf("空权限应跟随 preset: %v", err)
	}
	if !manifestByID(ms, "sandbox-none").Disabled {
		t.Fatal("空权限不应改动 preset 的 disable 列表")
	}

	if err := permissionOverride(permissionManifests(), getenvOf(map[string]string{PermissionEnv: "root"})); err == nil ||
		!strings.Contains(err.Error(), "未知的机器人权限") {
		t.Fatalf("未知档位应报错,得到 %v", err)
	}

	partial := []*plugin.Manifest{
		{ID: "seam-fs"}, {ID: "fs-local"},
		{ID: "seam-sandbox", Disabled: true},
		{ID: "sandbox-none", Disabled: true},
	}
	err := permissionOverride(partial, getenvOf(map[string]string{PermissionEnv: "read-only"}))
	if err == nil || !strings.Contains(err.Error(), "fs-sandbox") {
		t.Fatalf("有 fs 能力却缺 fs-sandbox 应报错,得到 %v", err)
	}
}

// sandboxStackManifests 是真实的沙箱栈清单(fs + 沙箱 + 策略),沙箱后端按 preset 的
// 惯例先标成 disabled,由权限档位打开。fs-local 的根指到临时目录,确保能实例化。
func sandboxStackManifests(t *testing.T) []*plugin.Manifest {
	t.Helper()
	all, err := plugin.LoadDir("../../../plugins")
	if err != nil {
		t.Fatalf("加载内置插件失败: %v", err)
	}
	keep := map[string]bool{
		"seam-fs": true, "fs-local": true, "seam-sandbox": true,
		"sandbox-none": true, "fs-sandbox": true,
	}
	ms := make([]*plugin.Manifest, 0, len(keep))
	for _, m := range all {
		if keep[m.ID] {
			ms = append(ms, m)
		}
	}
	for _, m := range ms {
		switch m.ID {
		case "seam-sandbox", "sandbox-none", "fs-sandbox":
			m.Disabled = true
		}
	}
	root := t.TempDir()
	setManifestConfig(manifestByID(ms, "fs-local"), "workspace", root)
	setManifestConfig(manifestByID(ms, "fs-local"), "tmp", root+"/.ada_tmp")
	return ms
}

// TestPermissionOverrideSandboxStackPlans 用真实清单验证:打开沙箱栈后依赖图
// 仍可装配,而不是只在合成清单上成立。
func TestPermissionOverrideSandboxStackPlans(t *testing.T) {
	ms := sandboxStackManifests(t)
	if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: "read-only"})); err != nil {
		t.Fatalf("只读档覆盖失败: %v", err)
	}
	report := assemble.Plan(ms)
	if !report.OK() {
		for _, problem := range report.Problems {
			t.Logf("问题: %s", problem)
		}
		t.Fatalf("打开沙箱栈后应可装配")
	}
	// 插件目录清单来自真实 manifest.Dir,应写进 fs-local 的禁写列表(读不拦)。
	if protect, _ := manifestByID(ms, "fs-local").Config["protectHost"].([]string); len(protect) == 0 {
		t.Fatal("插件目录应写进 fs-local 的禁写列表")
	}
}

// TestPermissionOverrideWriteByMode 装配后实际调用一次工作区写入:
// 只读档被 fs-sandbox 拒绝,另外两档放行,证明档位不是只改了配置文本。
func TestPermissionOverrideWriteByMode(t *testing.T) {
	for _, tt := range []struct {
		perm   string
		denied bool
	}{
		{"read-only", true},
		{"workspace-write", false},
		{"danger-full-access", false},
	} {
		ms := sandboxStackManifests(t)
		if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: tt.perm})); err != nil {
			t.Fatalf("%s 覆盖失败: %v", tt.perm, err)
		}
		report := assemble.Plan(ms)
		if !report.OK() {
			t.Fatalf("%s 清单不可装配", tt.perm)
		}
		var out bytes.Buffer
		app, _, _, err := mountLazy(ms, report, &out)
		if err != nil {
			t.Fatalf("%s 装配失败: %v", tt.perm, err)
		}

		raw, err := app.Root().Service("fs")
		if err != nil {
			t.Fatalf("%s: 没有 fs 服务: %v", tt.perm, err)
		}
		chain, ok := raw.(*seamfs.Chain)
		if !ok {
			t.Fatalf("%s: fs 服务类型不对: %T", tt.perm, raw)
		}
		impl, err := chain.Get()
		if err != nil {
			t.Fatalf("%s: 没有 fs provider: %v", tt.perm, err)
		}
		_, err = impl.Write(context.Background(), seamfs.WriteRequest{
			Path: "/workspace/out.txt", Content: []byte("x"),
		})
		if denied := err != nil; denied != tt.denied {
			_ = app.Stop(context.Background())
			t.Fatalf("%s 写入 denied=%v, want %v(%v)", tt.perm, denied, tt.denied, err)
		}
		if stopErr := app.Stop(context.Background()); stopErr != nil {
			t.Fatalf("%s 停止失败: %v", tt.perm, stopErr)
		}
	}
}

// TestPermissionOverrideKeepsBackend 已有 backend 的 preset 不被改写。
func TestPermissionOverrideKeepsBackend(t *testing.T) {
	ms := permissionManifests()
	manifestByID(ms, "fs-sandbox").Config["backend"] = "other-backend"
	if err := permissionOverride(ms, getenvOf(map[string]string{PermissionEnv: "read-only"})); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if got := manifestByID(ms, "fs-sandbox").Config["backend"]; got != "other-backend" {
		t.Fatalf("已有 backend 不应被改写: %v", got)
	}
}
