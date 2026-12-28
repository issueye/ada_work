package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func settingsEnvExe(t *testing.T, dir, command string) string {
	t.Helper()
	name := command
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fixture"), 0o755); err != nil {
		t.Fatalf("创建环境路径夹具失败: %v", err)
	}
	return path
}

// TestSettingsEnvDetectAndSave 守住「环境」页主流程：检测把结果填入草稿，
// 保存后写进 Prefs 与 config.json，并且不会把检测结果当成别的页面的校验。
func TestSettingsEnvDetectAndSave(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.onboardActive = false
	u.settingsTab = settingsTabEnv
	node := settingsEnvExe(t, dir, "node")
	python := settingsEnvExe(t, dir, "python")
	u.detectEnvPaths = func() []app.EnvPath {
		return []app.EnvPath{
			{Command: "node", Path: node},
			{Command: "python", Path: python},
		}
	}
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"环境", "检测环境", "添加环境项"} {
		if _, ok := tt.Find(want); !ok && !tt.HasText(want) {
			t.Fatalf("环境设置缺少 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("检测环境"); err != nil {
		t.Fatalf("点检测环境失败: %v", err)
	}
	tt.Frame()
	if len(u.envPathRows) != 2 || u.envPathRows[0].Command != "node" ||
		u.envPathRows[1].Command != "python" {
		t.Fatalf("检测结果应填入草稿: %+v", u.envPathRows)
	}
	if !strings.Contains(u.envPathNotice, "检测到 2 项") {
		t.Fatalf("应显示检测数量提示: %q", u.envPathNotice)
	}
	shotSettings(t, tt, "settings-env.png")
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.settingsPageOpen {
		t.Fatalf("保存成功后设置页应关闭: %q", u.envPathErr)
	}
	if len(a.Prefs.EnvPaths) != 2 || a.Prefs.EnvPaths[0].Path != node ||
		a.Prefs.EnvPaths[1].Path != python {
		t.Fatalf("检测结果没有保存进偏好: %+v", a.Prefs.EnvPaths)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("读取配置文件失败: %v", err)
	}
	var saved app.Prefs
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("配置文件不是合法 JSON: %v", err)
	}
	if len(saved.EnvPaths) != 2 || saved.EnvPaths[0].Path != node {
		t.Fatalf("环境项没有落盘: %+v", saved.EnvPaths)
	}
}

// TestSettingsEnvDetectionKeepsExistingPath 守住检测不覆盖已有路径：
// 用户填过的路径优先；同命令已存在时不追加，新命令才补进来。
func TestSettingsEnvDetectionKeepsExistingPath(t *testing.T) {
	u, a, dir := settingsApp(t)
	node := settingsEnvExe(t, dir, "node")
	oldNodeDir := filepath.Join(dir, "old-node")
	if err := os.MkdirAll(oldNodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldNode := settingsEnvExe(t, oldNodeDir, "node")
	python := settingsEnvExe(t, dir, "python")
	a.Prefs.EnvPaths = []app.EnvPath{{Command: "node", Path: oldNode}}
	u.openSettings()
	u.settingsTab = settingsTabEnv
	u.detectEnvPaths = func() []app.EnvPath {
		return []app.EnvPath{
			{Command: "node", Path: node},
			{Command: "python", Path: python},
		}
	}
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	if err := tt.Click("检测环境"); err != nil {
		t.Fatalf("点检测环境失败: %v", err)
	}
	tt.Frame()
	if len(u.envPathRows) != 2 {
		t.Fatalf("应只增加 python，不能重复添加 node: %+v", u.envPathRows)
	}
	if u.envPathRows[0].Path != oldNode {
		t.Fatalf("已有 node 路径被检测覆盖成 %q，原值 %q", u.envPathRows[0].Path, oldNode)
	}
	if u.envPathRows[1].Command != "python" || u.envPathRows[1].Path != python {
		t.Fatalf("缺少新检测到的 python: %+v", u.envPathRows)
	}
	if !strings.Contains(u.envPathNotice, "填入 0 个空白路径") {
		t.Fatalf("检测提示应说明没有覆盖已有路径: %q", u.envPathNotice)
	}
}

// TestSettingsEnvManualEditAndPicker 守住手动设置：添加空行、文件选择器写回、
// 能保存自定义命令，删除图标和空行忽略也走同一份校验。
func TestSettingsEnvManualEditAndPicker(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabEnv
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	if err := tt.Click("添加环境项"); err != nil {
		t.Fatalf("点添加环境项失败: %v", err)
	}
	tt.Frame()
	if len(u.envPathRows) != 1 {
		t.Fatalf("添加环境项应新增一行: %+v", u.envPathRows)
	}
	customDir := filepath.Join(dir, "custom")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	custom := settingsEnvExe(t, customDir, "mytool")
	u.pickFile = func(kind string) (string, error) {
		if !strings.HasPrefix(kind, "envpath-") {
			t.Fatalf("环境项应使用 envpath 选择器，实际 kind=%q", kind)
		}
		return custom, nil
	}
	tt.Frame()
	if err := tt.Click("选择文件"); err != nil {
		t.Fatalf("点选择文件失败: %v", err)
	}
	tt.Frame()
	if u.envPathRows[0].Path != custom {
		t.Fatalf("文件选择器没有写回路径: %+v", u.envPathRows[0])
	}
	u.envPathRows[0].Command = "mytool"
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.settingsPageOpen {
		t.Fatalf("手动环境项应能保存: %q", u.envPathErr)
	}
	if len(a.Prefs.EnvPaths) != 1 || a.Prefs.EnvPaths[0] != (app.EnvPath{Command: "mytool", Path: custom}) {
		t.Fatalf("手动环境项没有保存: %+v", a.Prefs.EnvPaths)
	}
}

// TestSettingsEnvRejectsInvalidPath 守住保存校验：从别的页保存也会切回「环境」
// 并保持弹窗打开，不把无效路径写进 config。
func TestSettingsEnvRejectsInvalidPath(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabProfile
	u.envPathRows = []app.EnvPath{{Command: "node", Path: "relative/node"}}
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !u.settingsPageOpen {
		t.Fatal("非法环境路径不应关闭设置页")
	}
	if u.settingsTab != settingsTabEnv {
		t.Fatalf("应在「环境」页显示错误，实际 tab=%d", u.settingsTab)
	}
	if !strings.Contains(u.envPathErr, "必须是绝对路径") && !tt.HasText("必须是绝对路径") {
		t.Fatalf("应提示必须是绝对路径: err=%q texts=%v", u.envPathErr, tt.Texts())
	}
	if len(a.Prefs.EnvPaths) != 0 {
		t.Fatalf("无效环境项不应写入偏好: %+v", a.Prefs.EnvPaths)
	}
}

// TestSettingsEnvDetectNoResult 守住空检测不会清空已有项，并给出可操作的提示。
func TestSettingsEnvDetectNoResult(t *testing.T) {
	u, _, _ := settingsApp(t)
	u.settingsTab = settingsTabEnv
	u.envPathRows = []app.EnvPath{{Command: "node", Path: `C:\Tools\node.exe`}}
	u.detectEnvPaths = func() []app.EnvPath { return nil }
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	if err := tt.Click("检测环境"); err != nil {
		t.Fatalf("点检测环境失败: %v", err)
	}
	tt.Frame()
	if len(u.envPathRows) != 1 || u.envPathRows[0].Path != `C:\Tools\node.exe` {
		t.Fatalf("未检测到命令不应改动已有行: %+v", u.envPathRows)
	}
	if !strings.Contains(u.envPathNotice, "没有在当前 PATH") {
		t.Fatalf("应提示没有检测到命令: %q", u.envPathNotice)
	}
}
