// 本文件是 mmnode 的「规范体检」(`mmnode check`,设计 §4.2 的 D10/G6):
// 在**跑之前**把插件规范里能静态判定的条款报出来,而不是等运行时报 EvalError 或链接失败。
//
// 它不执行脚本、不调用模型、也不写文件:只解析依赖图、读源码、扫规则、编译。
// 规则刻意保持「少而确定」:宁可漏报(运行期还有兜底),也不要误报把作者赶走。
package mmnode

import (
	"fmt"
	"sort"
	"strings"

	"github.com/issueye/ada_jsrt/compile"
)

// Problem 是一条规范体检结论。
type Problem struct {
	// File 是依赖图里的相对路径(`/` 分隔),与 `mmnode check` 输出一致。
	File string
	// Line 是 1 起的行号。
	Line int
	// Kind 是问题类别:cjs / dynamic。它稳定,便于脚本化处理。
	Kind string
	// Message 是一句能照着改的话。
	Message string
}

// CheckResult 是一次 check 的结果;Artifact 与 Files 供 `--for-plugin` 与诊断用。
type CheckResult struct {
	// Entry 是入口的虚拟路径。
	Entry string
	// Files 是依赖图里的用户文件(排序),不含生成文件。
	Files []string
	// Problems 是规范体检结论;按 (File, Line) 排序。
	Problems []Problem
	// Artifact 是编译产物;编译失败时为 nil。
	Artifact *compile.Artifact
}

// rule 是一条静态规则:命中第一处子串即记一条问题。
type rule struct {
	kind    string
	needle  string
	message string
}

// specRules 是「插件规范里能静态判定」的那几条。
//
// 为什么不查裸说明符与 `ada:*`:裸说明符由构建期打包的声明门控把关
// (未声明/版本不符/.node 在 bundleDeps 报错),`ada:*` 在依赖图解析阶段
// 失败并带迁移提示(见 loader.go 的 specifierHint)——都是**已经覆盖**的
// 部分,重复报只会让输出更吵。
var specRules = []rule{
	{
		kind: "cjs", needle: "require(",
		message: "mmnode 只支持 ESM:不允许 require();请改成 import(第三方依赖在 package.json 声明后构建期打包)",
	},
	{
		kind: "cjs", needle: "module.exports",
		message: "mmnode 只支持 ESM:不允许 module.exports;请改成 export",
	},
	{
		kind: "dynamic", needle: "eval(",
		message: "禁止运行时动态代码 eval();执行层会直接抛 EvalError(DisableDynamicCode)",
	},
	{
		kind: "dynamic", needle: "new Function(",
		message: "禁止运行时动态代码 new Function();执行层会直接抛 EvalError(DisableDynamicCode)",
	},
}

// Check 只编译 + 体检,不执行脚本(对应 CLI 的 `mmnode check`)。
//
// 顺序:解析依赖图并读源码 → 扫规范规则 → 编译。规范问题与编译错误是两类事,
// 前者返回在 CheckResult 里,后者以 error 返回,CLI 一次把两类都打出来。
func Check(opts Options) (CheckResult, error) {
	root, err := absRoot(opts.Root)
	if err != nil {
		return CheckResult{}, err
	}
	files, err := locateEntry(root, opts.Entry, mountOf(opts))
	if err != nil {
		return CheckResult{}, err
	}
	got, err := collectSources(root, files, opts)
	if err != nil {
		return CheckResult{}, err
	}
	sources := got.sources
	precompiled, deps, err := bundleDeps(root, got.bare, opts)
	if err != nil {
		return CheckResult{}, err
	}

	res := CheckResult{Entry: files.vpath}
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	res.Files = names
	res.Problems = scanSources(sources)

	// compileWith 会往 map 里塞生成文件;用副本,避免把 __mmnode_* 混进 Files。
	copied := make(map[string]string, len(sources)+2)
	for k, v := range sources {
		copied[k] = v
	}
	art, err := compileWith(opts, files.rel, copied, precompiled, deps)
	if err != nil {
		return res, err
	}
	res.Artifact = art
	return res, nil
}

// scanSources 扫全部用户源码,按 (File, Line) 排序返回结论。
func scanSources(sources map[string]string) []Problem {
	var problems []Problem
	for name, src := range sources {
		lines := strings.Split(src, "\n")
		for i, line := range lines {
			code := stripLineComment(line)
			if strings.TrimSpace(code) == "" {
				continue
			}
			for _, r := range specRules {
				if strings.Contains(code, r.needle) {
					problems = append(problems, Problem{
						File: name, Line: i + 1, Kind: r.kind, Message: r.message,
					})
					break
				}
			}
		}
	}
	sort.Slice(problems, func(i, j int) bool {
		if problems[i].File != problems[j].File {
			return problems[i].File < problems[j].File
		}
		return problems[i].Line < problems[j].Line
	})
	return problems
}

// stripLineComment 去掉行内 `//` 注释,避免把注释里的示例代码当成违规。
//
// 局限:多行块注释(*/ 与 /*)与字符串里的 `//` 会误判;静态体检接受这个精度
// (运行期兜底仍在,误判的代价只是多看一眼输出)。
func stripLineComment(line string) string {
	if i := strings.Index(line, "//"); i >= 0 {
		return line[:i]
	}
	return line
}

// String 把一条问题渲染成 CLI 输出的一行。
func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: [%s] %s", p.File, p.Line, p.Kind, p.Message)
}
