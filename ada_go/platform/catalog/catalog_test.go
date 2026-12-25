package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// TestCatalogManifestsMatchRegistry 守住「仓库里的插件清单 = 编译进宿主的注册表」。
//
// 仓库的 plugins/<分类>/<目录>/plugin.json 是内置插件的唯一清单来源(发布打包也从注册表
// 重新导出);手改清单、加插件忘记重生成、或把 config 写回清单,都必须在这里失败。
func TestCatalogManifestsMatchRegistry(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatalf("解析插件根目录失败: %v", err)
	}
	ids, err := BuiltinIDs()
	if err != nil {
		t.Fatalf("读取内置注册表失败: %v", err)
	}
	if len(ids) == 0 {
		t.Fatal("内置注册表为空")
	}
	dirs := map[string]string{}
	for _, id := range ids {
		dir, ok := PluginSourceDir(root, id)
		if !ok {
			t.Fatalf("内置插件 %q 没有源码目录(在 plugins/<分类>/<目录> 下找不到);新增插件必须同时放进 plugins/", id)
		}
		if other, dup := dirs[dir]; dup {
			t.Fatalf("插件 %q 与 %q 指向同一个源码目录 %s", id, other, dir)
		}
		dirs[dir] = id

		raw, rerr := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if rerr != nil {
			t.Fatalf("插件 %q 缺少 plugin.json(%s);用 go run ./scripts/tools/builtins-dump -source plugins 生成", id, dir)
		}
		m, perr := plugin.Parse(raw, dir)
		if perr != nil {
			t.Fatalf("插件 %q 的 plugin.json 无效: %v", id, perr)
		}
		if m.Config != nil {
			t.Fatalf("插件 %q 的清单写了 config;参数属于 preset,清单只陈述 id/依赖/提供", id)
		}
		want, merr := BuiltinManifestAt(id, root)
		if merr != nil {
			t.Fatalf("生成插件 %q 的清单失败: %v", id, merr)
		}
		wantRaw, jerr := json.MarshalIndent(want, "", "  ")
		if jerr != nil {
			t.Fatalf("序列化插件 %q 的清单失败: %v", id, jerr)
		}
		wantRaw = append(wantRaw, '\n')
		if string(raw) != string(wantRaw) {
			t.Fatalf("插件 %q 的清单与注册表不一致(%s)\n仓库:\n%s\n注册表:\n%s\n重生成: go run ./scripts/tools/builtins-dump -source plugins",
				id, dir, raw, wantRaw)
		}
	}
}

// TestSeamDirsHoldContractsOnly 守住「plugins/seam 只放契约」。
//
// seam 目录下的包是接口/类型/错误码;插件实现放在 provider/policy/core/tool。
// 这条断言防的是「清单写错目录」——曾经 plan 的清单就被写进了 plugins/seam/plan,
// 而真正的实现是 plugins/core/plan。
func TestSeamDirsHoldContractsOnly(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatalf("解析插件根目录失败: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "seam"))
	if err != nil {
		t.Fatalf("读取 seam 目录失败: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(root, "seam", e.Name(), "plugin.json")
		if _, err := os.Stat(path); err != nil {
			continue // 契约包本来就不该有清单
		}
		m, err := plugin.Parse(mustRead(t, path), path)
		if err != nil {
			t.Fatalf("seam 目录下的清单无效(%s): %v", path, err)
		}
		if !strings.HasPrefix(m.ID, "seam-") {
			t.Fatalf("plugins/seam/%s 的清单 id=%q 不是 seam 插件;插件实现应放在 provider/policy/core/tool", e.Name(), m.ID)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	return data
}

// TestFindBaseAnchors 覆盖装配基目录的两种锚点:发布包的 .ada-base 与源码根的 go.mod。
func TestFindBaseAnchors(t *testing.T) {
	pkg := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkg, BaseMarker), []byte("root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	presets := filepath.Join(pkg, "presets")
	if err := os.MkdirAll(presets, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBase(presets); got != pkg {
		t.Fatalf("FindBase(%q)=%q, want %q", presets, got, pkg)
	}

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(src, "examples", "agent")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBase(nested); got != src {
		t.Fatalf("FindBase(%q)=%q, want %q", nested, got, src)
	}

	if got := FindBase(t.TempDir()); got != "" {
		t.Fatalf("没有锚点的目录应返回空串,得到 %q", got)
	}
}

func TestSameIndir(t *testing.T) {
	dir := t.TempDir()
	if !SameIndir(dir, filepath.Join(dir, ".")) {
		t.Fatal("同一目录应判定为同一路径")
	}
	if SameIndir(dir, filepath.Join(dir, "missing")) {
		t.Fatal("不同路径不应判定为同一目录")
	}
}

// TestBuiltinTSPluginsDeclareHost 是 host 白名单默认收紧的门禁:
// 内置 TS 插件必须在 plugin.json 显式声明 host(可以是 []),
// 且声明必须覆盖源码实际用到的宿主命名空间——静态扫描 ada:<ns> 导入、
// dispatch("<ns>") 直调、host.rpc 对象与 node 网络模块/fetch。
// 新增 TS 插件漏声明或少声明,都会在这里失败,而不是运行期静默拿到
// 全部命名空间(旧默认)或静默缺能力。
func TestBuiltinTSPluginsDeclareHost(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatalf("解析插件根目录失败: %v", err)
	}
	var manifests []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "ui") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "plugin.json" {
			manifests = append(manifests, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描插件清单失败: %v", err)
	}
	tsCount := 0
	for _, path := range manifests {
		m, err := plugin.Load(filepath.Dir(path))
		if err != nil {
			t.Fatalf("加载清单 %s 失败: %v", path, err)
		}
		if m.Kind != "ts" {
			continue
		}
		tsCount++
		if m.Host == nil {
			t.Errorf("内置 TS 插件 %s 未声明 host 白名单(%s):未声明默认零命名空间,请按实际使用补 host(不用宿主能力写 [])", m.ID, path)
			continue
		}
		declared := map[string]bool{}
		for _, ns := range m.Host {
			declared[ns] = true
		}
		for ns := range scanHostUsage(t, filepath.Dir(path)) {
			if ns == "store" || ns == "tool" {
				continue // ada:store/ada:tool 是核心机制,任何白名单下保留
			}
			if !declared["*"] && !declared[ns] {
				t.Errorf("内置 TS 插件 %s 源码用到宿主命名空间 %q,但 host 声明 %v 未覆盖", m.ID, ns, m.Host)
			}
		}
	}
	if tsCount == 0 {
		t.Fatal("没有扫到内置 TS 插件,门禁失效")
	}
}

// scanHostUsage 静态扫描插件后端源码(跳过 ui/skills/node_modules)
// 实际用到的宿主命名空间。只做门禁用的粗扫描:宁可多报不可漏报,
// 注释里提到 ada:xxx 也算——声明多一个命名空间的代价远小于漏声明。
func scanHostUsage(t *testing.T, dir string) map[string]bool {
	t.Helper()
	used := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "ui", "skills", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(d.Name()) {
		case ".ts", ".tsx", ".js", ".jsx", ".mjs":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		for _, match := range adaModulePattern.FindAllStringSubmatch(src, -1) {
			used[match[1]] = true
		}
		for _, match := range dispatchPattern.FindAllStringSubmatch(src, -1) {
			used[match[1]] = true
		}
		if strings.Contains(src, "host.rpc") || strings.Contains(src, "__adaHost.rpc") {
			used["host"] = true
		}
		for _, mod := range []string{"node:http", "node:https", "node:net", "node:dns", "node:tls"} {
			if strings.Contains(src, mod) {
				used["net"] = true
			}
		}
		if strings.Contains(src, "fetch(") {
			used["net"] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 %s 源码失败: %v", dir, err)
	}
	return used
}

var (
	adaModulePattern = regexp.MustCompile(`ada:([a-z][a-z0-9-]*)`)
	dispatchPattern  = regexp.MustCompile(`dispatch\(\s*"([a-z][a-z0-9-]*)"`)
)

// TestBuiltinTSPluginsDeclareHostMethods 是 host.invoke 方法级授权的门禁:
// 内置 TS 插件实际调用的反向方法必须被清单 hostMethods 覆盖,声明了
// 却没用到的条目也报错(最小权限,防声明腐烂)。未声明 = 零反向方法,
// 内置插件不设兼容名单——漏声明在这里失败,而不是运行期 EDENIED。
// 扫描形态:invoke("bot.send") 精确、invoke("memory." + x) 前缀拼接、
// dispatch("host","invoke",{method:"skill.touch"}) 直调。
func TestBuiltinTSPluginsDeclareHostMethods(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatalf("解析插件根目录失败: %v", err)
	}
	var manifests []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "ui") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "plugin.json" {
			manifests = append(manifests, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描插件清单失败: %v", err)
	}
	callers := 0
	for _, path := range manifests {
		m, err := plugin.Load(filepath.Dir(path))
		if err != nil {
			t.Fatalf("加载清单 %s 失败: %v", path, err)
		}
		if m.Kind != "ts" {
			continue
		}
		exact, prefixes := scanHostMethodUsage(t, filepath.Dir(path))
		if len(exact) == 0 && len(prefixes) == 0 {
			if len(m.HostMethods) > 0 {
				t.Errorf("内置 TS 插件 %s 声明了 hostMethods %v 但源码没有 invoke 调用,请删冗余声明", m.ID, m.HostMethods)
			}
			continue
		}
		callers++
		for method := range exact {
			if !plugin.HostMethodAllowed(m.HostMethods, method) {
				t.Errorf("内置 TS 插件 %s 调用反向方法 %q,但 hostMethods %v 未覆盖", m.ID, method, m.HostMethods)
			}
		}
		for prefix := range prefixes {
			// 前缀拼接的实际方法未知,用探针方法核对声明能覆盖该前缀。
			if !plugin.HostMethodAllowed(m.HostMethods, prefix+"__probe") {
				t.Errorf("内置 TS 插件 %s 以前缀 %q 拼接调用反向方法,但 hostMethods %v 未覆盖", m.ID, prefix, m.HostMethods)
			}
		}
		for _, declared := range m.HostMethods {
			if !hostMethodDeclarationUsed(declared, exact, prefixes) {
				t.Errorf("内置 TS 插件 %s 的 hostMethods 条目 %q 没有对应调用,请删冗余声明", m.ID, declared)
			}
		}
	}
	if callers == 0 {
		t.Fatal("没有扫到调用反向方法的内置 TS 插件,门禁失效")
	}
}

// hostMethodDeclarationUsed 判断一条声明是否被实际调用用到:
// 精确条目要有同名调用或落在某个拼接前缀下;通配条目要覆盖
// 某个精确调用,或与拼接前缀同域。
func hostMethodDeclarationUsed(declared string, exact, prefixes map[string]bool) bool {
	for method := range exact {
		if plugin.HostMethodAllowed([]string{declared}, method) {
			return true
		}
	}
	for prefix := range prefixes {
		if plugin.HostMethodAllowed([]string{declared}, prefix+"__probe") ||
			strings.HasPrefix(declared, prefix) {
			return true
		}
	}
	return false
}

// scanHostMethodUsage 静态扫描插件后端源码实际调用的反向方法。
// 只认 ada:host 的 invoke:文件须 import "ada:host",或直调
// dispatch("host", "invoke", ...)——ada:tools 的同名 invoke 不算。
func scanHostMethodUsage(t *testing.T, dir string) (exact, prefixes map[string]bool) {
	t.Helper()
	exact, prefixes = map[string]bool{}, map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "ui", "skills", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(d.Name()) {
		case ".ts", ".tsx", ".js", ".jsx", ".mjs":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		if strings.Contains(src, `"ada:host"`) {
			for _, match := range invokePrefixPattern.FindAllStringSubmatch(src, -1) {
				prefixes[match[1]] = true
			}
			for _, match := range invokeExactPattern.FindAllStringSubmatch(src, -1) {
				exact[match[1]] = true
			}
		}
		if dispatchInvokePattern.MatchString(src) {
			for _, match := range dispatchMethodPattern.FindAllStringSubmatch(src, -1) {
				exact[match[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 %s 源码失败: %v", dir, err)
	}
	return exact, prefixes
}

var (
	invokeExactPattern    = regexp.MustCompile(`\binvoke\(\s*"([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*)"\s*[,)]`)
	invokePrefixPattern   = regexp.MustCompile(`\binvoke\(\s*"([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*\.)"\s*\+`)
	dispatchInvokePattern = regexp.MustCompile(`dispatch\(\s*"host"\s*,\s*"invoke"`)
	dispatchMethodPattern = regexp.MustCompile(`\bmethod:\s*"([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*)"`)
)
