// 本文件是 jsrt 对 `import()` 的支持(A3):把 Artifact 变成 moejs 的 Importer。
//
// 为什么归执行层:动态导入要解决的是「说明符 → 已编译模块」的映射,而 Artifact 就是
// 那个映射表;策略(允许哪些说明符、是否允许动态导入)留在宿主。mmnode 直接把产物交给它,
// ada 桥接若不接 Importer,`import()` 仍然 reject(与之前完全一致)。
package jsrt

import (
	"fmt"
	"sync"

	"github.com/MoeForge/moejs"
	"github.com/issueye/ada_jsrt/compile"
)

// NewArtifactImporter 返回一个从 Artifact 解析 `import()` 的 Importer。
//
// 语义与静态导入一致:只允许 Artifact 内的相对路径(省略扩展名与 `/index` 由
// Artifact.Resolve 处理),不存在 npm、网络或磁盘回退——动态导入不是绕过装载规则的后门。
//
// 返回 nil Artifact 时仍返回可用 Importer:每次 import 都 reject 并说明原因,
// 而不是让 import() 变成一个没有解释的 TypeError。
func NewArtifactImporter(art *compile.Artifact) *moejs.Importer {
	imp := &artifactImporter{art: art, mods: make(map[string]*moejs.Module)}
	return &moejs.Importer{Resolve: imp.resolve}
}

// artifactImporter 缓存已编译的模块。
//
// 为什么必须缓存:moejs 把「同一个模块」定义为「同一个 *Module」——运行时对同一模块
// 只求值一次,而解析器每次返回新 *Module 会让同一份代码被重复求值;另外 import()
// 的解析是并发调用的,缓存同时要能并发安全。
type artifactImporter struct {
	art *compile.Artifact

	mu   sync.Mutex
	mods map[string]*moejs.Module
}

func (a *artifactImporter) resolve(referrer moejs.Referrer, specifier string) (*moejs.Module, error) {
	if a.art == nil {
		return nil, fmt.Errorf("jsrt: 没有 Artifact,无法 import %q", specifier)
	}
	from := ""
	if referrer != nil {
		from = referrer.Name()
	}
	name, ok := a.art.Resolve(from, specifier)
	if !ok {
		return nil, fmt.Errorf("jsrt: 无法解析 %q(来自 %s);动态 import 只允许 Artifact 内的相对路径",
			specifier, referrerName(from))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if m, ok := a.mods[name]; ok {
		return m, nil
	}
	src, ok := a.art.Files[name]
	if !ok {
		return nil, fmt.Errorf("jsrt: Artifact 里没有模块 %q", name)
	}
	m, err := moejs.Compile(name, src)
	if err != nil {
		return nil, fmt.Errorf("jsrt: 编译动态导入的模块 %q 失败: %w", name, err)
	}
	a.mods[name] = m
	return m, nil
}

// referrerName 是错误文案里的「谁在 import」;nil referrer 是 eval 代码,没有名字。
func referrerName(name string) string {
	if name == "" {
		return "eval 代码"
	}
	return name
}
