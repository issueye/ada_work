package main

// 工具暴露清单一致性门禁:单一事实源 scripts/tool-expose.json 与三个
// 消费者(示例 preset、发布打包脚本、实际注册工具)任何一处漂移即失败。
// 历史教训:task-helper 删除后 task_* 幽灵名在三份手写清单里多活了很久,
// 本门禁的注册扫描就是为拦住这一类漂移。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// adaGoRoot 由本文件位置推导 ada_go 根,不依赖测试的 cwd。
func adaGoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	// scripts/tools/tool-expose-gen/main_test.go → 上溯三级到 ada_go 根。
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// TestExposeSourceAndPresets 守住:事实源合法且含入口工具,示例 preset 的
// toolsExpose 与事实源逐项一致(生成形态),tool-helper 不再带自己的副本。
func TestExposeSourceAndPresets(t *testing.T) {
	root := adaGoRoot(t)
	expose, err := loadExpose(root)
	if err != nil {
		t.Fatal(err)
	}
	// search_code 是代码索引入口,tool_find/tool_exec 是隐藏工具的唯一入口:
	// 三者漏登记等于把对应能力藏进索引甚至锁死,必须显式在暴露面。
	for _, must := range []string{"search_code", "tool_find", "tool_exec"} {
		found := false
		for _, name := range expose {
			if name == must {
				found = true
			}
		}
		if !found {
			t.Fatalf("暴露清单缺少 %q", must)
		}
	}

	for _, rel := range presetPaths {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		var preset struct {
			Patch map[string]map[string]any `json:"patch"`
		}
		if err := json.Unmarshal(data, &preset); err != nil {
			t.Fatalf("%s 解析失败: %v", rel, err)
		}
		raw, ok := preset.Patch["tool-exposure"]["toolsExpose"].([]any)
		if !ok {
			t.Fatalf("%s 缺少 patch.tool-exposure.toolsExpose", rel)
		}
		if len(raw) != len(expose) {
			t.Fatalf("%s 的 toolsExpose 有 %d 项,事实源有 %d 项,请跑 go run ./scripts/tools/tool-expose-gen",
				rel, len(raw), len(expose))
		}
		for i, name := range expose {
			if raw[i] != name {
				t.Fatalf("%s 的 toolsExpose[%d]=%v,事实源是 %q,请跑 go run ./scripts/tools/tool-expose-gen",
					rel, i, raw[i], name)
			}
		}
		// 下沉批D:暴露配置归 tool-exposure,agent-loop patch 不应残留旧键。
		for _, key := range []string{"toolsCompact", "toolsExpose"} {
			if _, ok := preset.Patch["agent-loop"][key]; ok {
				t.Fatalf("%s 的 agent-loop patch 不应再有 %q(已迁 tool-exposure)", rel, key)
			}
		}
		// tool-helper 的隐藏集运行时从请求派生,preset 里再写 expose/exposeAll
		// 就是第二份手写副本,必须整删。
		for _, key := range []string{"expose", "exposeAll"} {
			if _, ok := preset.Patch["tool-helper"][key]; ok {
				t.Fatalf("%s 的 tool-helper patch 不应再有 %q(隐藏集运行时派生,见 docs/tool-exposure.md)", rel, key)
			}
		}
		// 生成形态幂等:手改过格式也会在这里暴露。
		synced, err := syncPreset(data, expose)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if string(synced) != string(data) {
			t.Fatalf("%s 的 toolsExpose 不是生成形态,请跑 go run ./scripts/tools/tool-expose-gen", rel)
		}
	}
}

// TestExposePackageScriptReadsSource 守住发布打包从事实源读清单,
// 不再内嵌手写数组,也不再给 tool-helper 写 expose/exposeAll。
func TestExposePackageScriptReadsSource(t *testing.T) {
	root := adaGoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "scripts", "package.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "tool-expose.json") {
		t.Fatal("scripts/package.ps1 应从 scripts/tool-expose.json 读取暴露清单")
	}
	if strings.Contains(text, "exposeAll") {
		t.Fatal("scripts/package.ps1 不应再写 tool-helper 的 exposeAll(隐藏集运行时派生)")
	}
	// 手写清单的标志性相邻项:系统提示词与子代理 allow 里都不会出现这一对。
	if strings.Contains(text, `"read_file", "write_file"`) {
		t.Fatal("scripts/package.ps1 仍内嵌手写暴露清单,应改为读 scripts/tool-expose.json")
	}
}

// TestExposeNamesAreRegistered 守住清单与实际注册工具一致:每个暴露名
// 必须能在某个插件源码里找到注册形态(name:/Name: 字面量,或 *_TOOL/*Tool
// 常量)。工具改名或插件删除而清单没跟上时,这里失败而不是静默忽略。
// agent-loop 是消费者不是提供者,排除在扫描外,免得它的引用自证。
func TestExposeNamesAreRegistered(t *testing.T) {
	root := adaGoRoot(t)
	expose, err := loadExpose(root)
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	pluginsDir := filepath.Join(root, "plugins")
	err = filepath.WalkDir(pluginsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(pluginsDir, "core", "agent-loop") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".go") {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sources = append(sources, string(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) == 0 {
		t.Fatal("没有扫到任何插件源码,注册扫描空转")
	}
	for _, name := range expose {
		pattern := regexp.MustCompile(`(?:name|Name):\s*"` + name + `"|(?:_TOOL|[A-Za-z]*Tool)\s*=\s*"` + name + `"`)
		found := false
		for _, src := range sources {
			if pattern.MatchString(src) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("暴露清单里的 %q 在插件源码里找不到注册点(工具改名/插件已删?请同步 scripts/tool-expose.json 并重跑生成器)", name)
		}
	}
}
