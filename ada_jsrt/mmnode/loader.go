// 本文件是「磁盘 → Artifact」的装载步:入口定位、依赖图、源码收集、合成入口。
//
// 为什么依赖图用 esbuild 的 metafile 而不是正则扫 import:注释、模板串、动态
// import() 都会让正则误判;metafile 是解析器的权威结果。裸说明符在图期被捕获
// 交给构建期打包(deps.go);ada:* 默认报 "Could not resolve" 并给
// 迁移提示,只有 HostModules 显式开放的命名空间(如 env)才 external
// 交给宿主注入的 shim。
package mmnode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

// globalsFile / entryFile 是生成文件在 Artifact 里的名字。
//
// 它们固定挂在根目录;collectSources 会拒绝与它们重名的用户文件,而不是静默覆盖。
const (
	globalsFile = "__mmnode_globals.ts"
	entryFile   = "__mmnode_entry.ts"
)

// sourceExts 是会被当作源码收集的扩展名。
var sourceExts = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true,
}

// entryFiles 定位入口后得到的三个名字。
type entryFiles struct {
	// abs 是宿主绝对路径,给 esbuild 用。
	abs string
	// rel 是相对 Root 的 Artifact 键(`/` 分隔),给合成入口 import 用。
	rel string
	// vpath 是脚本看到的虚拟路径,进 process.argv[1] 与报错信息。
	vpath string
}

// locateEntry 解析入口:绝对路径必须在 Root 内,相对路径按 Root 解析。
func locateEntry(root, entry, mount string) (entryFiles, error) {
	if strings.TrimSpace(entry) == "" {
		return entryFiles{}, fmt.Errorf("mmnode: 缺少入口文件")
	}
	p := entry
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return entryFiles{}, fmt.Errorf("mmnode: 入口 %q 无法解析: %w", entry, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return entryFiles{}, fmt.Errorf("mmnode: 入口不可用: %w", err)
	}
	if info.IsDir() {
		return entryFiles{}, fmt.Errorf("mmnode: 入口是目录,需要具体文件: %s", abs)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return entryFiles{}, fmt.Errorf("mmnode: 入口不在 Root 内: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return entryFiles{}, fmt.Errorf("mmnode: 入口 %s 不在 Root %s 内(--root 之外的文件不装载)", abs, root)
	}
	if !sourceExts[strings.ToLower(filepath.Ext(rel))] {
		return entryFiles{}, fmt.Errorf("mmnode: 入口必须是 TS/JS 源码: %s", abs)
	}
	clean := filepath.ToSlash(rel)
	return entryFiles{abs: abs, rel: clean, vpath: virtualEntryPath(clean, mount)}, nil
}

// virtualEntryPath 把相对入口映射成脚本看到的虚拟路径。
//
// 一律挂在挂载点下:即使命令行给的是绝对路径,脚本看到的也是虚拟路径
// (与 node:fs 的路径空间一致,报错里不会泄露宿主目录结构)。
func virtualEntryPath(rel, mount string) string {
	if mount == "" {
		mount = "/workspace"
	}
	return strings.TrimSuffix(mount, "/") + "/" + rel
}

// collected 是一次装载的全部输入:用户源码 + 裸说明符(待构建期打包)。
type collected struct {
	sources map[string]string
	bare    []string
}

// collectSources 用 esbuild 解析依赖图,再逐文件读源码。
//
// 只收**依赖图里出现过的**文件:目录里无关文件的语法错误不该让脚本跑不起来,
// 而入口真正 import 到的文件出错必须在编译期报出来。
func collectSources(root string, files entryFiles, opts Options) (collected, error) {
	graph, bare, err := resolveGraph(root, files.abs, opts)
	if err != nil {
		return collected{}, err
	}
	sources := make(map[string]string, len(graph)+2)
	for _, rel := range graph {
		// 相对路径直达 node_modules 是绕过声明门控的后门:依赖只能按包名
		// import、在 package.json 声明后构建期打包;vendored 源码请放在
		// node_modules 之外按普通源码管理。
		if rel == "node_modules" || strings.HasPrefix(rel, "node_modules/") || strings.Contains(rel, "/node_modules/") {
			return collected{}, fmt.Errorf("mmnode: %s 在 node_modules 里,不能用相对路径直接 import;请按包名 import 并在 package.json 的 dependencies 里声明(构建期打包)", rel)
		}
		// 生成文件名被用户占用时直接失败:静默覆盖会让人以为 import 到了自己的文件。
		if rel == globalsFile || rel == entryFile {
			return collected{}, fmt.Errorf("mmnode: 源码里有保留文件名 %s(生成文件专用),请改名", rel)
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			return collected{}, fmt.Errorf("mmnode: 读取 %s 失败: %w", rel, err)
		}
		sources[rel] = string(data)
	}
	if _, ok := sources[files.rel]; !ok {
		return collected{}, fmt.Errorf("mmnode: 依赖图里没有入口 %s", files.rel)
	}
	return collected{sources: sources, bare: bare}, nil
}

// resolveGraph 返回入口可达的源文件(相对 Root、`/` 分隔、按名排序)。
//
// 做法:用 esbuild 打一次 in-memory bundle 拿 metafile。它解析的路径规则与我们
// 需要的完全一致(相对导入、省略扩展名、/index),而 External 里的 node:* 与
// mmnode:* 会原样留在 imports 里供规范体检使用。
func resolveGraph(root, entryAbs string, opts Options) ([]string, []string, error) {
	// esbuild 的 OnResolve 回调可能并发调用,bareSet 必须加锁。
	var bareMu sync.Mutex
	bareSet := map[string]bool{}
	capture := api.Plugin{
		Name: "mmnode-capture-bare",
		Setup: func(build api.PluginBuild) {
			// 裸说明符(第三方依赖)不在图期解析:记下来交给构建期打包,
			// 并标 external 让 esbuild 不去 node_modules 里翻文件。
			// ada:* 默认不捕获——它必须继续报 Could not resolve 并给迁移
			// 提示;只有 HostModules 显式开放的命名空间才 external,
			// 运行时由 pluginhost 会话注入 shim 并做 dispatch 门禁。
			// 裸内置名(path/fs/promises 等)是宿主模块,同样 external 但不记录。
			build.OnResolve(api.OnResolveOptions{Filter: `^[^./]`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				spec := args.Path
				if strings.HasPrefix(spec, "ada:") {
					if hostModuleAllowed(opts, strings.TrimPrefix(spec, "ada:")) {
						return api.OnResolveResult{Path: spec, External: true}, nil
					}
					return api.OnResolveResult{}, nil
				}
				if strings.HasPrefix(spec, "node:") || strings.HasPrefix(spec, "mmnode:") {
					return api.OnResolveResult{}, nil
				}
				if isBareBuiltin(spec) {
					return api.OnResolveResult{Path: spec, External: true}, nil
				}
				if strings.Contains(spec, "://") || strings.HasPrefix(spec, "file:") || strings.HasPrefix(spec, "data:") {
					return api.OnResolveResult{}, fmt.Errorf("说明符 %q 被拒绝:mmnode 不从 URL/文件协议加载模块;第三方依赖请在 package.json 声明后构建期打包", spec)
				}
				if strings.HasSuffix(strings.ToLower(spec), ".node") {
					return api.OnResolveResult{}, fmt.Errorf("原生模块 %q 被拒绝:.node 绕过权限与隔离,mmnode 只打包纯 JS/TS 依赖", spec)
				}
				bareMu.Lock()
				bareSet[spec] = true
				bareMu.Unlock()
				return api.OnResolveResult{Path: spec, External: true}, nil
			})
			build.OnResolve(api.OnResolveOptions{Filter: `\.node$`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{}, fmt.Errorf("原生模块 %q 被拒绝:.node 绕过权限与隔离,mmnode 只打包纯 JS/TS 依赖", args.Path)
			})
		},
	}
	res := api.Build(api.BuildOptions{
		Plugins:       []api.Plugin{capture},
		EntryPoints:   []string{entryAbs},
		AbsWorkingDir: root,
		Bundle:        true,
		Write:         false,
		Metafile:      true,
		Format:        api.FormatESModule,
		Target:        api.ES2022,
		Platform:      api.PlatformNeutral,
		TsconfigRaw:   opts.TsconfigRaw,
		LogLevel:      api.LogLevelSilent,
		// node:* / mmnode:* 交给宿主,不参与打包;ada:* 不在表里
		// (显式开放的由上面的插件逐个 external),未开放的报
		// "Could not resolve",正是我们要的规范体检。
		External: []string{"node:*", "mmnode:*"},
	})
	if len(res.Errors) > 0 {
		return nil, nil, graphError(res.Errors, opts)
	}
	var meta struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(res.Metafile), &meta); err != nil {
		return nil, nil, fmt.Errorf("mmnode: 解析依赖图失败: %w", err)
	}
	out := make([]string, 0, len(meta.Inputs))
	for name := range meta.Inputs {
		if !sourceExts[strings.ToLower(filepath.Ext(name))] {
			// metafile 里可能混进 tsconfig.json 之类的输入;它们不是模块。
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("mmnode: 入口没有任何可执行源码")
	}
	bare := make([]string, 0, len(bareSet))
	for spec := range bareSet {
		bare = append(bare, spec)
	}
	sort.Strings(bare)
	return out, bare, nil
}

// graphError 把 esbuild 的诊断翻成一句能照着修的话。
//
// 两种错误要区别对待:ada:* 是**规范问题**(意味着用了 agent 能力),
// 语法错误是**代码问题**。两者的修法完全不同。
//
// 文案不带 "mmnode: " 前缀:调用方(CLI)会统一加,这里重复会让错误读起来像
// 「mmnode: mmnode: 编译失败」。
func graphError(msgs []api.Message, opts Options) error {
	var hints, details []string
	for _, m := range msgs {
		loc := ""
		if m.Location != nil {
			loc = fmt.Sprintf("%s:%d:%d: ", m.Location.File, m.Location.Line, m.Location.Column)
		}
		details = append(details, loc+m.Text)
		if spec := unresolvedSpecifier(m); spec != "" {
			hints = append(hints, specifierHint(spec, opts))
		}
	}
	base := fmt.Sprintf("编译失败:\n  %s", strings.Join(details, "\n  "))
	if len(hints) > 0 {
		return fmt.Errorf("%s\n%s", base, strings.Join(hints, "\n"))
	}
	return fmt.Errorf("%s", base)
}

// unresolvedSpecifier 从 `Could not resolve "X"` 里取出说明符。
func unresolvedSpecifier(m api.Message) string {
	const prefix = `Could not resolve "`
	text := m.Text
	if !strings.HasPrefix(text, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(text, prefix)
	if i := strings.Index(rest, `"`); i > 0 {
		return rest[:i]
	}
	return ""
}

// specifierHint 给规范违规一句明确替代,而不是让作者猜。
//
// `ada:*` 的迁移表(设计 §4.2):mmnode 默认一个 agent 能力都不提供,
// 但每个都有等价的 node:* 写法 —— 直接给出对照,作者才知道要改哪一句。
// 例外是纯机制模块 env:它可以显式 opt-in,提示要给出正确开关,
// 而不是让人去改写法。
func specifierHint(spec string, opts Options) string {
	if strings.HasPrefix(spec, "ada:") {
		ns := strings.TrimPrefix(spec, "ada:")
		if ns == "env" && !hostModuleAllowed(opts, ns) {
			return "  mmnode 默认不提供 ada:env:显式 --allow-host env 后可用(嵌入时 Options.HostModules=[\"env\"]);不开放时 secret 读 process.env(--env 白名单收窄)"
		}
		return fmt.Sprintf("  mmnode 不提供 %s(那是 agent 能力):%s", spec, adaMigration(ns))
	}
	if strings.HasPrefix(spec, "node:") {
		return fmt.Sprintf("  mmnode 没有实现 %s(见 node-runtime-compat.md 的模块矩阵)", spec)
	}
	return fmt.Sprintf("  %q 无法解析:第三方依赖须在 package.json 的 dependencies 里声明并安装到 node_modules,构建期打包进产物;未声明的裸说明符一律拒绝", spec)
}

// adaMigration 是 `ada:*` → `node:*` 的对照表(设计 §4.2 的迁移表)。
func adaMigration(name string) string {
	switch name {
	case "fs":
		return "文件读写用 node:fs / node:fs/promises(同一套 Permissions.FS)"
	case "shell":
		return "命令用 node:child_process 的 execFile(需要 --allow-run)"
	case "store":
		return "私有 KV 用 ctx.store(apply 模式),或自己用 node:fs 落盘"
	case "secrets":
		return "secret 读 process.env(--env 白名单收窄)"
	case "plan":
		return "计划属于 agent 会话;脚本自己用 node:fs 维护即可"
	case "llm":
		return "模型调用属于 agent;脚本要调 provider 请自己起进程或直接用宿主能力"
	default:
		return "改用 node:* 或脚本自己的实现(ada:* 默认一个都不注册;纯机制模块 env 可 --allow-host env 显式开放)"
	}
}

// globalsSource 是合成入口的第一个 import:把 console 定义在用户代码之前。
//
// 为什么不用 Options.Globals 注入函数:SetGlobal 走 FromGo,函数值会变成空对象
// (jsrt 的注释里已记录过这个坑)。所以只能在 JS 侧定义。
func globalsSource() string {
	return `// 由 mmnode 生成:console 必须先于用户模块求值存在。
const sink = globalThis.__adaLog || function () {};
const emit = (stream: string) => (...args: unknown[]) => sink(stream, args);
(globalThis as any).console = {
  log: emit("out"),
  info: emit("out"),
  debug: emit("out"),
  warn: emit("err"),
  error: emit("err"),
  trace: emit("err"),
};
`
}

// entrySource 生成合成入口。
//
// 它只做两件事:先装 globals,再把用户的导出原样透传。宿主靠 Exports() 判断
// 用户模块有没有 main/apply;这里不新增导出名 —— __mmnode 前缀会被 jsrt 的
// Exports() 过滤掉,正好不会污染用户表面。
//
// pluginOnly 时额外剥掉程序专用的表面:产物要装进插件时,它的导出面必须与
// 源码声明的一致,否则 `ada check` 的「导出面对表」会看到不该有的东西。
func entrySource(userEntry string, pluginOnly bool) string {
	if pluginOnly {
		return fmt.Sprintf(`// 由 mmnode 生成(插件产物):只装 console,导出面与源码一致。
import "./%s";
export * from "./%s";
`, globalsFile, userEntry)
	}
	return fmt.Sprintf(`// 由 mmnode 生成:先装 console,再透传用户入口。
import "./%s";
import * as user from "./%s";
export * from "./%s";
void user;
`, globalsFile, userEntry, userEntry)
}
