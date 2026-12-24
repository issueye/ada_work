// 本文件是构建期依赖打包:把 package.json 声明的纯 JS/TS 第三方依赖
// 用 esbuild bundle 进 Artifact,并生成锁定清单(compile.Dependency)。
//
// 为什么构建期打包、运行时零裸导入:插件底座要打开 npm 生态,但运行时
// 解析 node_modules 等于把文件系统与版本漂移带进执行层;打包后产物自包含、
// digest 锁定实际内容,运行时只查清单。原生 .node 一律拒绝——它绕过
// 权限白名单与进程隔离,不是「依赖」而是任意原生代码。
package mmnode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/issueye/ada_jsrt/compile"
)

// depsDir 是依赖 bundle 在 Artifact Files 里的目录前缀。
const depsDir = "__mmnode_deps__/"

// bareBuiltins 是不带 node: 前缀也能用的宿主内置模块(与 jsrt 的
// nodemods + moejs node 包的别名表一致)。用户源码与依赖 bundle 里出现
// 它们都不是第三方依赖:构建期 external,运行时 linker 按别名解析。
// 表里没有的裸名(如 worker_threads)按第三方依赖走声明门控,最终在
// bundle 或链接阶段失败——C0 模块不因为写成裸名就变可用。
var bareBuiltins = map[string]bool{
	"assert": true, "buffer": true, "child_process": true, "crypto": true,
	"dns": true, "dns/promises": true, "events": true, "fs": true,
	"fs/promises": true, "http": true, "https": true, "net": true,
	"os": true, "path": true, "perf_hooks": true, "process": true,
	"querystring": true, "readline": true, "readline/promises": true,
	"stream": true, "stream/promises": true, "stream/web": true,
	"string_decoder": true, "timers": true, "timers/promises": true,
	"tls": true, "tty": true, "url": true, "util": true, "zlib": true,
}

// isBareBuiltin 判断说明符是不是宿主内置模块的裸名形态。
func isBareBuiltin(spec string) bool { return bareBuiltins[spec] }

// bundleDeps 把裸说明符逐个 bundle,返回预编译文件与锁定清单。
//
// 声明门控:说明符所属包必须在 Root/package.json 的 dependencies 里声明,
// 未声明直接拒绝——「装了就能用」会让产物依赖本机偶然状态,不可复现。
// 传递依赖不要求声明(它们被 bundle 进直接依赖),但 bundle 内容 digest
// 锁定了实际产物,传递层被换掉同样会被发现。
func bundleDeps(root string, specs []string, opts Options) (map[string]string, []compile.Dependency, error) {
	if len(specs) == 0 {
		return nil, nil, nil
	}
	declared, err := readDeclaredDeps(root, specs)
	if err != nil {
		return nil, nil, err
	}
	precompiled := make(map[string]string, len(specs))
	deps := make([]compile.Dependency, 0, len(specs))
	for _, spec := range specs {
		pkg := packageNameOf(spec)
		want, ok := declared[pkg]
		if !ok {
			return nil, nil, fmt.Errorf("mmnode: 依赖 %q 未在 package.json 的 dependencies 里声明;构建期打包只接受声明过的依赖(声明并安装到 node_modules 后重跑)", spec)
		}
		version, err := installedVersion(root, pkg)
		if err != nil {
			return nil, nil, err
		}
		if !versionSatisfies(want, version) {
			return nil, nil, fmt.Errorf("mmnode: 依赖 %q 声明版本 %q 与 node_modules 实际安装 %q 不符;请先对齐安装再构建(锁定清单记录实际版本)", pkg, want, version)
		}
		code, err := bundleOne(root, spec, opts)
		if err != nil {
			return nil, nil, err
		}
		file := depsDir + depFileName(spec)
		precompiled[file] = code
		deps = append(deps, compile.Dependency{
			Name: pkg, Version: version, Specifier: spec,
			File: file, Digest: compile.ContentDigest(code),
		})
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].Specifier < deps[j].Specifier })
	return precompiled, deps, nil
}

// readDeclaredDeps 读 Root/package.json 的 dependencies(声明面)。
//
// 错误文案不带宿主绝对路径(与虚拟路径约定一致):作者需要知道的是
// 「哪个依赖没声明、去哪声明」,不是本机目录长什么样。
func readDeclaredDeps(root string, specs []string) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("mmnode: 用了第三方依赖 %q 但读不到 Root/package.json;依赖必须先在 dependencies 里声明并安装到 node_modules", strings.Join(specs, ", "))
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return nil, fmt.Errorf("mmnode: package.json 解析失败: %w", err)
	}
	if pkg.Dependencies == nil {
		pkg.Dependencies = map[string]string{}
	}
	return pkg.Dependencies, nil
}

// installedVersion 读 node_modules/<pkg>/package.json 的实际版本。
func installedVersion(root, pkg string) (string, error) {
	path := filepath.Join(root, "node_modules", filepath.FromSlash(pkg), "package.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("mmnode: 依赖 %q 已声明但未安装(node_modules/%s 里没有 package.json);先安装再构建", pkg, pkg)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Version == "" {
		return "", fmt.Errorf("mmnode: 依赖 %q 的 package.json 缺 version,无法锁定", pkg)
	}
	return meta.Version, nil
}

// packageNameOf 从说明符取包名:@scope/name/sub → @scope/name,name/sub → name。
func packageNameOf(spec string) string {
	parts := strings.Split(spec, "/")
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// depFileName 把说明符映射成 bundle 文件名(扁平、确定性)。
//
// 带说明符摘要后缀:只把非字母数字换成 _ 会让 a/b 与 a_b 撞名,
// 撞名后两条清单指向同一文件、digest 必然对不上其中一条。
func depFileName(spec string) string {
	var b strings.Builder
	for _, r := range spec {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String() + "-" + compile.ContentDigest(spec)[len("sha256:"):len("sha256:")+8] + ".js"
}

// versionSatisfies 做最小版本判定:精确、^、~、>=、<=、>、<、=、
// 部分版本(1、1.2)与 x 区间(1.x、1.2.x),空格分隔的复合条件取交集。
//
// 为什么不引 semver 库:锁定靠内容 digest,版本判定只防「装错大版本」;
// 完整 semver 区间不是底座的职责。判定不了的写法(||、file:、workspace:
// 之类)一律不满足——宁可让作者改写精确版本,也不静默放行装错的包。
func versionSatisfies(want, got string) bool {
	want = strings.TrimSpace(want)
	got = strings.TrimPrefix(strings.TrimSpace(got), "v")
	if want == "" || want == "*" || want == "latest" || strings.EqualFold(want, "x") {
		return true
	}
	g := parseVersion(got)
	if g == nil {
		return strings.TrimPrefix(want, "v") == got
	}
	for _, term := range strings.Fields(want) {
		if !versionTermSatisfies(term, g) {
			return false
		}
	}
	return true
}

// versionTermSatisfies 判定单个条件项;g 是实际版本的三段数值。
func versionTermSatisfies(term string, g []int) bool {
	op := ""
	for _, prefix := range []string{">=", "<=", ">", "<", "=", "^", "~"} {
		if strings.HasPrefix(term, prefix) {
			op = prefix
			term = strings.TrimSpace(strings.TrimPrefix(term, prefix))
			break
		}
	}
	term = strings.TrimPrefix(term, "v")
	w, specified := parsePartialVersion(term)
	if w == nil {
		return false
	}
	cmp := compareVersion(g, w)
	switch op {
	case ">=":
		return cmp >= 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case "<":
		return cmp < 0
	case "^":
		// ^ 的上界是「最左侧非零段不变」:^1.2.3 <2、^0.2.3 <0.3、^0.0.3 =0.0.3。
		if cmp < 0 {
			return false
		}
		switch {
		case w[0] > 0 || specified == 1:
			return g[0] == w[0]
		case w[1] > 0 || specified == 2:
			return g[0] == 0 && g[1] == w[1]
		default:
			return cmp == 0
		}
	case "~":
		if cmp < 0 {
			return false
		}
		if specified == 1 {
			return g[0] == w[0]
		}
		return g[0] == w[0] && g[1] == w[1]
	default:
		// 精确/部分/x:只比写了的段(1.2 ≡ >=1.2.0 <1.3.0)。
		for i := 0; i < specified; i++ {
			if g[i] != w[i] {
				return false
			}
		}
		return true
	}
}

// parsePartialVersion 解析 1 / 1.2 / 1.2.3 / 1.x,缺段补 0 并报告写了几段。
// 预发布/构建后缀不参与比较(锁定靠 digest,不靠这里)。
func parsePartialVersion(v string) (parts []int, specified int) {
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	segs := strings.Split(v, ".")
	if len(segs) == 0 || len(segs) > 3 {
		return nil, 0
	}
	out := make([]int, 3)
	for i, p := range segs {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, 0
		}
		out[i] = n
		specified = i + 1
	}
	if specified == 0 {
		return nil, 0
	}
	return out, specified
}

func parseVersion(v string) []int {
	parts, specified := parsePartialVersion(v)
	if specified != 3 {
		return nil
	}
	return parts
}

func compareVersion(a, b []int) int {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// bundleOne 把一个说明符 bundle 成单文件 ESM。
//
// external 只留宿主模块(node:* 与裸内置名):其余全部打进去,产物才自包含。
// ada:*/mmnode:* 不 external——它们是宿主注入面,不是库依赖;依赖里引用
// 它们说明包选错了,在解析期明确拒绝,而不是把问题留到插件链接期。
// Conditions 带 node:运行时是 Node 形状,exports 的 node 条件才是对的那份。
func bundleOne(root, spec string, opts Options) (string, error) {
	external := []string{"node:*"}
	for name := range bareBuiltins {
		external = append(external, name)
	}
	sort.Strings(external)
	res := api.Build(api.BuildOptions{
		EntryPoints:   []string{spec},
		AbsWorkingDir: root,
		Bundle:        true,
		Write:         false,
		Format:        api.FormatESModule,
		Target:        api.ES2022,
		Platform:      api.PlatformNeutral,
		MainFields:    []string{"module", "main"},
		Conditions:    []string{"node"},
		TsconfigRaw:   opts.TsconfigRaw,
		LogLevel:      api.LogLevelSilent,
		External:      external,
		Define:        map[string]string{"process.env.NODE_ENV": `"production"`},
		Plugins:       []api.Plugin{hostRejectPlugin()},
	})
	if len(res.Errors) > 0 {
		return "", fmt.Errorf("mmnode: 依赖 %q 打包失败:\n  %s", spec, joinMessages(res.Errors))
	}
	if len(res.OutputFiles) != 1 {
		return "", fmt.Errorf("mmnode: 依赖 %q 打包产物不唯一(%d 个文件)", spec, len(res.OutputFiles))
	}
	return string(res.OutputFiles[0].Contents), nil
}

// hostRejectPlugin 在解析期拒绝依赖 bundle 里的原生模块与宿主注入模块
// (直接或传递引用都算),并给出修法,而不是让 esbuild 报一句看不懂的
// loader 错误。
func hostRejectPlugin() api.Plugin {
	return api.Plugin{
		Name: "mmnode-reject-host",
		Setup: func(build api.PluginBuild) {
			build.OnResolve(api.OnResolveOptions{Filter: `\.node$`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{}, fmt.Errorf("原生模块 %q 被拒绝:.node 绕过权限与隔离,mmnode 只打包纯 JS/TS 依赖;请换纯 JS 实现或把该能力做成宿主插件", args.Path)
			})
			build.OnResolve(api.OnResolveOptions{Filter: `^(ada|mmnode):`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{}, fmt.Errorf("依赖里引用了宿主模块 %q:ada:*/mmnode:* 是宿主注入面,不能进依赖 bundle;请在插件源码里直接 import", args.Path)
			})
		},
	}
}

func joinMessages(msgs []api.Message) string {
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		loc := ""
		if m.Location != nil {
			loc = fmt.Sprintf("%s:%d:%d: ", m.Location.File, m.Location.Line, m.Location.Column)
		}
		parts = append(parts, loc+m.Text)
	}
	return strings.Join(parts, "\n  ")
}
