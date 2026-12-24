package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// Artifact 是编译产物:入口 + 每个文件的 JS(+ 可选 sourcemap)。
//
// 它是纯数据:可以落盘、可以做摘要、可以跨进程传输,
// 但**不包含字节码**——moejs 的字节码不可序列化(硬约束 C2)。
type Artifact struct {
	ID        string            `json:"id"`
	Entry     string            `json:"entry"`
	Files     map[string]string `json:"files"`
	SourceMap map[string]string `json:"sourcemap,omitempty"`
	// Deps 是构建期打包的第三方依赖锁定清单(见 Dependency)。为空时与旧产物
	// 逐字节同形、digest 公式不变,存量 artifact 不失效。
	Deps   []Dependency `json:"deps,omitempty"`
	Digest string       `json:"digest"`
}

// Dependency 是一条构建期打包的第三方依赖锁定记录。
//
// 为什么锁定清单进 Artifact 而不是 plugin.json:清单与 bundle 内容同属一份
// 产物、被同一 digest 覆盖,校验时不需要第二份文件对表;plugin.json 的
// 结构是跨模块契约(ada_plugin),不为执行层细节扩字段。
// 运行时只按 Specifier 精确匹配查表,未声明的裸说明符仍一律拒绝——
// 打包发生在构建期,运行时没有 node_modules、也没有裸导入解析。
type Dependency struct {
	// Name 是包名(含 @scope)。
	Name string `json:"name"`
	// Version 是构建时 node_modules 里实际安装的版本(锁定值)。
	Version string `json:"version"`
	// Specifier 是源码里写的裸说明符,含子路径(如 pkg/sub)。
	Specifier string `json:"specifier"`
	// File 是 bundle 在 Files 里的键(如 __mmnode_deps__/pkg-<hash>.js)。
	File string `json:"file"`
	// Digest 是 bundle 内容的 sha256(前缀 sha256:),与声明版本一起锁定:
	// 同版本内容被换掉也会在 Verify 阶段被发现。
	Digest string `json:"digest"`
}

// Build 把源文件逐个转换为 Artifact。src 的 key 即模块路径(用 `/` 分隔)。
//
// 为什么按文件而不是打包:模块解析要留给宿主(隔离槽、虚拟模块、能力检查都在那),
// 打包会把解析权交给编译器,后面就再也拿不回来了。
func Build(id, entry string, src map[string]string, opts Options) (*Artifact, error) {
	return build(id, entry, src, nil, nil, opts)
}

// BuildWithDeps 在 Build 之外并入构建期已打包的依赖 bundle。
//
// precompiled 是「已是最终 JS、不再逐文件 Transform」的文件(依赖 bundle):
// 二次 Transform 会断 sourcemap 链且无收益。deps 是与 precompiled 对应的
// 锁定清单;每条 File 必须在 precompiled 里,Verify 会逐条核对 digest。
func BuildWithDeps(id, entry string, src, precompiled map[string]string, deps []Dependency, opts Options) (*Artifact, error) {
	return build(id, entry, src, precompiled, deps, opts)
}

func build(id, entry string, src, precompiled map[string]string, deps []Dependency, opts Options) (*Artifact, error) {
	if len(src) == 0 {
		return nil, fmt.Errorf("compile: 源文件集合为空")
	}
	entry = cleanPath(entry)
	if _, ok := src[entry]; !ok {
		return nil, fmt.Errorf("compile: 入口 %q 不在源文件集合里", entry)
	}
	files := make(map[string]string, len(src))
	maps := make(map[string]string, len(src))
	for _, name := range sortedKeys(src) {
		res, err := Transform(name, []byte(src[name]), opts)
		if err != nil {
			return nil, err
		}
		files[name] = string(res.Code)
		if len(res.Map) > 0 {
			maps[name] = string(res.Map)
		}
	}
	for _, name := range sortedKeys(precompiled) {
		if _, dup := files[name]; dup {
			return nil, fmt.Errorf("compile: 预编译文件 %q 与源文件重名", name)
		}
		files[name] = precompiled[name]
	}
	// 清单按说明符排序后落产物:同一组依赖无论调用方给的顺序如何,
	// 序列化结果与 digest 都一致(产物可复现)。
	sortedDeps := append([]Dependency(nil), deps...)
	sort.Slice(sortedDeps, func(i, j int) bool { return sortedDeps[i].Specifier < sortedDeps[j].Specifier })
	a := &Artifact{ID: id, Entry: entry, Files: files, Deps: sortedDeps}
	if len(maps) > 0 {
		a.SourceMap = maps
	}
	if err := a.verifyDeps(); err != nil {
		return nil, err
	}
	a.Digest = digestOf(files, sortedDeps)
	return a, nil
}

// JSON 序列化 Artifact,用于落盘或跨进程传输。
func (a *Artifact) JSON() ([]byte, error) { return json.MarshalIndent(a, "", "  ") }

// ParseArtifact 反序列化并做完整性校验(入口存在、摘要匹配)。
func ParseArtifact(b []byte) (*Artifact, error) {
	var a Artifact
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("compile: Artifact 解析失败: %w", err)
	}
	if err := a.Verify(); err != nil {
		return nil, err
	}
	return &a, nil
}

// Verify 校验 Artifact 的结构与摘要。
//
// 从磁盘/网络拿到的产物必须先过这一步:摘要不匹配说明文件被改动或损坏,
// 继续加载等于执行来路不明的代码。
func (a *Artifact) Verify() error {
	if a.Entry == "" || len(a.Files) == 0 {
		return fmt.Errorf("compile: Artifact 缺少 entry 或 files")
	}
	if _, ok := a.Files[a.Entry]; !ok {
		return fmt.Errorf("compile: Artifact 的 entry %q 不在 files 里", a.Entry)
	}
	if a.Digest == "" {
		return fmt.Errorf("compile: Artifact 缺少 digest")
	}
	if a.Digest != digestOf(a.Files, a.Deps) {
		return fmt.Errorf("compile: Artifact 摘要不匹配(文件被改动或损坏)")
	}
	return a.verifyDeps()
}

// verifyDeps 核对依赖锁定清单:说明符不重复、bundle 文件在场且内容 digest
// 与锁定值一致、Files 里不得混入 .node 原生模块(纵深防御:构建期已拒绝,
// 篡改产物也不能把原生代码塞进来)。
func (a *Artifact) verifyDeps() error {
	for name := range a.Files {
		if strings.HasSuffix(strings.ToLower(name), ".node") {
			return fmt.Errorf("compile: Artifact 含原生模块 %q(.node 一律拒绝)", name)
		}
	}
	seen := make(map[string]bool, len(a.Deps))
	for _, d := range a.Deps {
		if d.Name == "" || d.Version == "" || d.Specifier == "" || d.File == "" || d.Digest == "" {
			return fmt.Errorf("compile: Artifact 依赖清单条目不完整(%+v)", d)
		}
		if seen[d.Specifier] {
			return fmt.Errorf("compile: Artifact 依赖说明符 %q 重复", d.Specifier)
		}
		seen[d.Specifier] = true
		content, ok := a.Files[d.File]
		if !ok {
			return fmt.Errorf("compile: Artifact 依赖 %q 的 bundle %q 不在 files 里", d.Specifier, d.File)
		}
		if d.Digest != ContentDigest(content) {
			return fmt.Errorf("compile: Artifact 依赖 %q 内容摘要与锁定值不符(构建后被改动)", d.Specifier)
		}
	}
	return nil
}

// ContentDigest 是单个文件内容的 sha256(前缀 sha256:),依赖锁定与校验共用。
func ContentDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Resolve 解析一个模块说明符。
//
// 相对导入:`./x`、`../x`,允许省略扩展名与 `/index`。
// 裸说明符(如 `lodash`)只接受构建期锁定清单里精确声明过的——bundle 已在
// Files 里,运行时查表即可;未声明的一律拒绝,没有 node_modules 可回退。
func (a *Artifact) Resolve(referrer, spec string) (string, bool) {
	if spec == "" {
		return "", false
	}
	if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
		for _, d := range a.Deps {
			if d.Specifier == spec {
				if _, ok := a.Files[d.File]; ok {
					return d.File, true
				}
				return "", false
			}
		}
		return "", false
	}
	base := path.Dir(referrer)
	if base == "." {
		base = ""
	}
	candidate := cleanPath(path.Join(base, spec))
	for _, name := range candidateVariants(candidate) {
		if _, ok := a.Files[name]; ok {
			return name, true
		}
	}
	return "", false
}

func candidateVariants(p string) []string {
	out := []string{p}
	// TS 生态常用 `./util.js` 指向 `util.ts`(编译前源码与产物扩展名不同),
	// 所以带 JS 扩展名的说明符要先去掉扩展名再试 TS 变体。
	switch strings.ToLower(path.Ext(p)) {
	case ".js", ".mjs", ".jsx":
		base := strings.TrimSuffix(p, path.Ext(p))
		for _, ext := range []string{".ts", ".tsx", ".js", ".mjs", ".jsx"} {
			out = append(out, base+ext)
		}
	}
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs"} {
		out = append(out, p+ext)
	}
	for _, ext := range []string{".ts", ".tsx", ".js"} {
		out = append(out, path.Join(p, "index"+ext))
	}
	return out
}

func cleanPath(p string) string {
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	return strings.TrimPrefix(p, "./")
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// digestOf 对「路径 + 内容」按路径排序后做 sha256:
// 同一份产物无论 map 迭代顺序如何,摘要都相同。
// 有依赖清单时再把清单逐字段喂进去:改清单(换版本/换说明符)同样改 digest。
// 无清单时公式与历史版本逐字节一致,存量产物不失效。
func digestOf(files map[string]string, deps []Dependency) string {
	h := sha256.New()
	for _, name := range sortedKeys(files) {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(files[name]))
		h.Write([]byte{0})
	}
	if len(deps) > 0 {
		sorted := append([]Dependency(nil), deps...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Specifier < sorted[j].Specifier })
		for _, d := range sorted {
			for _, field := range []string{d.Name, d.Version, d.Specifier, d.File, d.Digest} {
				h.Write([]byte(field))
				h.Write([]byte{0})
			}
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
