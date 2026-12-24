// Package guard 是架构棘轮的 Go 版门禁:与 scripts/guard.ps1 同一套
// 规则,但能在 go test 里跑(guard.ps1 是 PowerShell,本机与部分 CI
// 环境跑不了)。规则只许收紧:基线下调时同步改这里与 guard.ps1,
// 上调必须先有 ADR(见 AGENTS.md §12)。
//
// 背景:bridge 反转注册四批把 ada:* 宿主模块迁回贡献者后,bridge 只剩
// 插件托管机制;棘轮防止业务耦合以「就加一个 import」的方式长回来。
package guard_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// repoRoot 定位 ada_work 仓库根(本文件在 ada_go/platform/guard)。
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(wd, "..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "ada_jsrt", "go.mod")); err != nil {
		t.Fatalf("定位仓库根失败(%s): %v", root, err)
	}
	return root
}

// goFiles 列出目录下非测试 .go 文件(递归)。
func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

var importPattern = regexp.MustCompile(`"github\.com/issueye/ada_go_v2/(plugins/[^"]+)"`)

// TestBridgeSeamImportRatchet:bridge 的 seam import 只许降不许升。
// 基线(反转注册第三批后):control/llm/session/tools 四个——
// 分别是 TS 控制面包装、llm/request 投影、会话投影与 sessionStore
// 作用域、ctx.tool 注册,属插件托管机制而非 ada:* 模块。
// 新增 seam import 或换一个 seam 进来都算违规:新宿主能力应做成
// 贡献者注册进 host.modules,不回 bridge。
func TestBridgeSeamImportRatchet(t *testing.T) {
	root := repoRoot(t)
	allowed := map[string]bool{
		"plugins/seam/control": true,
		"plugins/seam/llm":     true,
		"plugins/seam/session": true,
		"plugins/seam/tools":   true,
	}
	found := map[string][]string{}
	for _, file := range goFiles(t, filepath.Join(root, "ada_go", "platform", "bridge")) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range importPattern.FindAllStringSubmatch(string(data), -1) {
			found[m[1]] = append(found[m[1]], filepath.Base(file))
		}
	}
	for imp, files := range found {
		if !allowed[imp] {
			t.Errorf("bridge 新增 plugins import %q(%s):宿主能力应做成贡献者注册进 host.modules,不回 bridge;确需例外先写 ADR 并下调棘轮基线说明",
				imp, strings.Join(files, ","))
		}
	}
	if len(found) > len(allowed) {
		t.Errorf("bridge plugins import 数 %d 超过棘轮基线 %d", len(found), len(allowed))
	}
}

// TestPlatformPluginImportsOnlyCompositionRoots:platform 下 import
// plugins/* 的只许 bridge(托管机制,受上一条棘轮约束)、host/**
// (组合根:builtins 清单与宿主适配)与 hostmod(贡献者清单,与
// builtins 同理是清单不是耦合)。其余 platform 包 import 插件
// 说明业务逻辑漏进了基础设施。
func TestPlatformPluginImportsOnlyCompositionRoots(t *testing.T) {
	root := repoRoot(t)
	platform := filepath.Join(root, "ada_go", "platform")
	for _, file := range goFiles(t, platform) {
		rel, err := filepath.Rel(platform, file)
		if err != nil {
			t.Fatal(err)
		}
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if top == "bridge" || top == "host" || top == "hostmod" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if m := importPattern.FindStringSubmatch(string(data)); m != nil {
			t.Errorf("platform/%s import 了 %q:platform 下只有 bridge/host/hostmod 能 import plugins/*", rel, m[1])
		}
	}
}

// TestAdaJsrtNoBusinessWords:ada_jsrt 是插件运行时机制,与 kernel
// 同标准不认识业务。Turn/ToolCall/Model/Agent 在 pluginhost/jsrt/
// mmnode 一律零命中;Session 是 pluginhost 的机制词(消费会话视图),
// jsrt/mmnode 只许以 pluginhost.Session 限定名出现(接机制不算认识
// 业务);Message 在 jsrt/mmnode 是机制字段(fsx 错误形状、ipc/esbuild
// 的 Message 类型),pluginhost 不许出现。
func TestAdaJsrtNoBusinessWords(t *testing.T) {
	root := repoRoot(t)
	rules := []struct {
		dir   string
		words string
		why   string
	}{
		{"pluginhost", `Turn|ToolCall|Model|Agent|Message`, "pluginhost 只承载注册/dispatch/门禁机制"},
		{"jsrt", `Turn|ToolCall|Model|Agent|Session`, "jsrt 只承载执行机制;Session 是 pluginhost 的机制词"},
		{"mmnode", `Turn|ToolCall|Model|Agent|Session`, "mmnode 只承载程序语义;Session 是 pluginhost 的机制词"},
	}
	for _, rule := range rules {
		pattern := regexp.MustCompile(`\b(` + rule.words + `)\b`)
		for _, file := range goFiles(t, filepath.Join(root, "ada_jsrt", rule.dir)) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				// pluginhost.Session 是机制类型的限定名引用,白名单。
				line = strings.ReplaceAll(line, "pluginhost.Session", "pluginhost.View")
				if pattern.MatchString(line) {
					t.Errorf("ada_jsrt/%s/%s:%d 出现业务词(%s): %s",
						rule.dir, filepath.Base(file), i+1, rule.why, strings.TrimSpace(line))
				}
			}
		}
	}
}

// TestPluginsNoKernelBodyImport:plugins/**(含测试)禁 import 内核本体
// platform/kernel,只许 contract 与 schema 子包。内核接口冻结第二批
// 签名切换后插件只对 contract 编程;测试装配走 kernaltest harness
// (组合根代行)。零容忍:出现一处即违规,无基线豁免。
// 同步规则见 scripts/guard.ps1 §8.4。
func TestPluginsNoKernelBodyImport(t *testing.T) {
	root := repoRoot(t)
	const kernelBody = `"github.com/issueye/ada_go_v2/platform/kernel"`
	plugins := filepath.Join(root, "ada_go", "plugins")
	err := filepath.WalkDir(plugins, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), kernelBody) {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("%s import 了内核本体:插件只许 import kernel/contract 与 kernel/schema,测试装配走 kernel/kernaltest", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestKernaltestOnlyInTests:kernaltest 是测试装配 harness,转发内核
// 本体类型;生产代码 import 它等于绕过上一条棘轮,一律禁止。
func TestKernaltestOnlyInTests(t *testing.T) {
	root := repoRoot(t)
	const harness = `"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"`
	adaGo := filepath.Join(root, "ada_go")
	for _, file := range goFiles(t, adaGo) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), harness) {
			rel, _ := filepath.Rel(root, file)
			t.Errorf("%s 生产代码 import 了 kernaltest:它只服务 _test.go", rel)
		}
	}
}
