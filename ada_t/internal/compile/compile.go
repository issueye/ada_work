// Package compile 是运行时编译层的入口:把 TSX 组件包编译为可执行产物。
//
// 管线(对齐 ui-framework.md §5.1,native 化):
//
//	.tsx 组件文件集(受限 TSX 外观模板 + TS setup)
//	  → 1. tsxc:顶层提取 template/style/i18n，JSX 静态降级为模板 token
//	  → 2. templatec:token → RenderPlan(JSON AST，共享指令/标签/表达式校验)
//	  → 3. ada_jsrt/compile:esbuild 把剩余 TSX setup 降级为 ESM JS
//	  → 4. stylec:样式字符串 → class→控件属性令牌
//	  → 5. i18n 解析
//	  → 6. 相对导入解析(./util.ts、./Child.tsx 的 script)
//	  → 7. 产物:Plan/模块 JS/manifest(sha256 摘要)
//
// 编译不执行组件代码;同输入同字节,可 golden。
package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	jscompile "github.com/issueye/ada_jsrt/compile"
	ap "github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t/internal/stylec"
	"github.com/issueye/ada_t/internal/templatec"
	"github.com/issueye/ada_t/internal/tsxc"
)

// PlanVersion 与 widget 包的契约版本一致(RenderPlan AST 版本)。
const PlanVersion = 1

// ArtifactFormat 是 ada_t legacy 预编译清单的格式版本。批2 起签名
// 对象是 ada_plugin 的 format 3(ada_tsx bundle);这里的 format 2
// 只服务过渡期本地构建/装载,旧签名已失效,不再进组合摘要验签
// (见 ada_plugin artifact.go)。新插件请走 ada_tsx 宿主。
const ArtifactFormat = 2

// Component 是一个 TSX 组件的编译产物。
type Component struct {
	Name      string                       // 组件名(default export name 或文件名)
	Plan      []byte                       // RenderPlan JSON
	Module    string                       // 入口脚本模块名(如 "Counter.tsx.js")
	Script    []byte                       // 入口脚本(降级后的 JS);可为空
	Style     map[string]map[string]any    // class → 属性令牌
	I18n      map[string]map[string]string // locale → key → 文案
	HasScript bool
}

// Package 是一个组件目录的完整编译产物。
type Package struct {
	Dir        string
	Entry      string // 入口组件名
	Components []*Component
	// Modules 是全部脚本模块(含组件脚本与相对导入的 .ts/.js 文件),
	// 名字是目录内相对路径(组件脚本为 "<File>.js")。
	Modules map[string][]byte
	// Warnings 是非致命诊断(缺 a-key 等)。
	Warnings []string
	// Artifact 是预编译产物的 ui.manifest.json(源码编译时为 nil);
	// 预编译装载用它证明产物与清单一致,也用于签名校验。
	Artifact *Manifest
}

// Options 是编译参数;Entry 为空时:唯一 .tsx 组件即入口,否则报错。
type Options struct {
	Entry string
}

// —— 公共入口 ——

// CompileDir 编译一个目录:目录内所有 .tsx 是组件,其余 .ts/.js 是可导入模块。
func CompileDir(dir string, opts Options) (*Package, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("compile: 读取目录失败: %w", err)
	}
	files := map[string]string{}
	var comps []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".tsx" || ext == ".ts" || ext == ".js" || ext == ".mjs" {
			b, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
			if rerr != nil {
				return nil, fmt.Errorf("compile: 读取 %s 失败: %w", e.Name(), rerr)
			}
			files[e.Name()] = string(b)
			if ext == ".tsx" {
				comps = append(comps, e.Name())
			}
		}
	}
	if len(comps) == 0 {
		return nil, fmt.Errorf("compile: %s 里没有 .tsx 组件文件", dir)
	}
	sort.Strings(comps)
	if len(comps) > 1 && opts.Entry == "" {
		return nil, fmt.Errorf("compile: %s 里有多个 .tsx 组件 %v:请用 Options.Entry(CLI 的 -entry)指定入口", dir, comps)
	}
	return CompileFiles(comps[0], files, opts)
}

// CompileFiles 从内存文件集编译;entryFile 是入口 .tsx 的相对路径。
func CompileFiles(entryFile string, files map[string]string, opts Options) (*Package, error) {
	if _, ok := files[entryFile]; !ok {
		return nil, fmt.Errorf("compile: 入口文件 %q 不存在", entryFile)
	}
	if !strings.HasSuffix(entryFile, ".tsx") {
		return nil, fmt.Errorf("compile: 入口 %q 不是 .tsx 组件文件", entryFile)
	}
	p := &Package{Dir: ".", Modules: map[string][]byte{}}

	// 1. 编译每个组件文件
	var names []string
	compByFile := map[string]*Component{}
	byName := map[string]string{}
	for file, text := range files {
		if strings.ToLower(filepath.Ext(file)) != ".tsx" {
			continue
		}
		comp, warns, err := compileTSXComponent(file, text, p)
		if err != nil {
			return nil, err
		}
		if prev, ok := byName[comp.Name]; ok {
			return nil, fmt.Errorf("compile: 组件名 %q 重复(%s 与 %s):组件名必须唯一", comp.Name, prev, file)
		}
		byName[comp.Name] = file
		p.Components = append(p.Components, comp)
		// 告警已是源文件绝对行号。
		p.Warnings = append(p.Warnings, qualifyWarns(file, warns)...)
		compByFile[file] = comp
		names = append(names, comp.Name)
	}
	// 组件顺序影响 manifest/digest:固定按名字排序,保证同输入同字节。
	sort.Slice(p.Components, func(i, j int) bool { return p.Components[i].Name < p.Components[j].Name })
	sort.Strings(names)
	// 入口组件:显式指定 > entryFile 对应的组件
	if opts.Entry != "" {
		found := false
		for _, c := range p.Components {
			if c.Name == opts.Entry {
				p.Entry = opts.Entry
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("compile: 入口组件 %q 不存在(有 %v)", opts.Entry, names)
		}
	} else if entryComp := compByFile[entryFile]; entryComp != nil {
		p.Entry = entryComp.Name
	} else {
		return nil, fmt.Errorf("compile: 无法确定入口组件(有 %v):设置 Options.Entry", names)
	}

	// 2. 编译其余脚本文件(可被相对导入)
	for file, text := range files {
		if strings.HasSuffix(file, ".tsx") || !scriptFile(file) {
			continue
		}
		res, err := jscompile.Transform(file, []byte(text), jscompile.Options{})
		if err != nil {
			return nil, err
		}
		p.Modules[file] = res.Code
	}
	return p, nil
}

func scriptFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ts", ".tsx", ".js", ".mjs":
		return true
	}
	return false
}

func qualifyWarns(file string, warns []templatec.Diagnostic) []string {
	out := make([]string, 0, len(warns))
	for _, w := range warns {
		out = append(out, fmt.Sprintf("%s:%d: [%s] %s", file, w.Line, w.Code, w.Message))
	}
	return out
}

// scriptDiagnostic 把 esbuild 的逐条诊断从「<script> 块体坐标」换算到源文件坐标,
// 避免 CLI 报虚拟模块名与块内行号。
func scriptDiagnostic(file string, bodyLine int, err error) error {
	var se *jscompile.Error
	if !errors.As(err, &se) {
		return fmt.Errorf("compile: %s: %w", file, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "compile: %s: ESBUILD: TS/JS 降级错误", file)
	for _, m := range se.Messages {
		if m.Location != nil {
			fmt.Fprintf(&b, "\n  %s:%d:%d: %s", file, bodyLine+m.Location.Line-1, m.Location.Column, m.Text)
		} else {
			b.WriteString("\n  " + m.Text)
		}
	}
	return errors.New(b.String())
}

// styleDiagnostic 把样式错误从「<style> 块体坐标」换算到源文件坐标。
func styleDiagnostic(file string, bodyLine int, err error) error {
	var se *stylec.Error
	if !errors.As(err, &se) {
		return fmt.Errorf("compile: %s: %w", file, err)
	}
	line := se.Line
	if line > 0 {
		line += bodyLine - 1
	}
	return fmt.Errorf("compile: %s:%d: EUISTYLE: %s", file, line, se.Message)
}

// compileTSXComponent 编译单个受限 TSX 组件（路线 A）。
func compileTSXComponent(file, src string, p *Package) (*Component, []templatec.Diagnostic, error) {
	ex, err := tsxc.Extract(src)
	if err != nil {
		if e, ok := err.(*templatec.Error); ok {
			return nil, nil, fmt.Errorf("compile: %s: %s", file, e.Error())
		}
		return nil, nil, fmt.Errorf("compile: %s: %w", file, err)
	}
	name := ex.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	if !validName(name) {
		return nil, nil, fmt.Errorf("compile: %s: 组件名 %q 非法(需要标识符)", file, name)
	}
	plan, warns, err := templatec.CompileInput(ex.Template, templatec.Options{Component: name})
	if err != nil {
		if e, ok := err.(*templatec.Error); ok {
			return nil, nil, fmt.Errorf("compile: %s: %s", file, e.Error())
		}
		return nil, nil, fmt.Errorf("compile: %s: %w", file, err)
	}
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return nil, nil, fmt.Errorf("compile: %s: Plan 序列化失败: %w", file, err)
	}
	comp := &Component{Name: name, Plan: planJSON}
	modName := file + ".js"

	// 外观元数据已从脚本里剔除；剩下的普通 TS 由 esbuild 降级。
	// 原始行列通过等长空白替换保留，诊断不用再做块偏移。
	if ex.HasCode() {
		res, err := jscompile.Transform(modName, ex.Script, jscompile.Options{Loader: api.LoaderTSX, PlainWarnings: true})
		if err != nil {
			return nil, nil, scriptDiagnostic(file, 1, err)
		}
		comp.Module, comp.Script, comp.HasScript = modName, res.Code, true
		p.Modules[modName] = res.Code
		for _, w := range res.Warnings {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s: %s", modName, w))
		}
	}

	if ex.HasStyle && ex.Style != "" {
		tokens, err := stylec.Compile(ex.Style)
		if err != nil {
			return nil, nil, styleDiagnostic(file, ex.StyleLine, err)
		}
		comp.Style = tokens
	}
	if ex.HasI18n {
		var i18n map[string]map[string]string
		if err := json.Unmarshal([]byte(ex.I18n), &i18n); err != nil {
			return nil, nil, fmt.Errorf("compile: %s: export const i18n 必须是合法 JSON 对象(locale → key → 文案): %w", file, err)
		}
		comp.I18n = i18n
	}
	// 纯外观组件也生成占位模块，供相对导入与 components 注册使用。
	if !comp.HasScript {
		nameJSON, _ := json.Marshal(name)
		code := fmt.Sprintf("export default { name: %s }\n", nameJSON)
		comp.Module, comp.Script = modName, []byte(code)
		p.Modules[modName] = []byte(code)
	}
	return comp, warns, nil
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 && (r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			continue
		}
		if r == '_' || r == '$' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			continue
		}
		return false
	}
	return true
}

// —— 相对导入解析(moejs.Link 的 resolve 回调) ——

// Resolve 把 referrer 模块里的 import spec 解析成 Modules 的键。
// 只允许相对导入与 'ada:surface'(后者由调用方处理);裸包名与 Node 内置拒绝。
// 返回 ok=false 表示解析失败。
func (p *Package) Resolve(referrer, spec string) (string, bool) {
	if spec == "ada:surface" {
		return "", true // 外部:由 rt 注入模块处理
	}
	if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") && !strings.HasPrefix(spec, "/") {
		return "", false // 裸包名拒绝(EUIIMPORT 语义,信息在错误里给)
	}
	base := referrer
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[:i]
	} else {
		base = ""
	}
	target := spec
	switch {
	case strings.HasPrefix(target, "/"):
		target = strings.TrimPrefix(target, "/")
	case strings.HasPrefix(target, "./"):
		target = joinPath(base, target[2:])
	case strings.HasPrefix(target, "../"):
		// 简单归一化(禁越界)
		up := 0
		t := target
		for strings.HasPrefix(t, "../") {
			up++
			t = t[3:]
		}
		segs := splitPath(base)
		if len(segs) < up {
			return "", false // 越界
		}
		target = joinPath(strings.Join(segs[:len(segs)-up], "/"), t)
	}
	target = strings.TrimPrefix(target, "/")
	// 候选:原样、加扩展名、组件文件的脚本模块
	cands := []string{target}
	if scriptFile(target) {
		// 显式 ./Child.tsx 落到组件模块 Child.tsx.js
		if strings.HasSuffix(target, ".tsx") {
			cands = append(cands, target+".js")
		}
	} else {
		for _, ext := range []string{".ts", ".tsx", ".js", ".mjs"} {
			cands = append(cands, target+ext)
		}
	}
	// ./Tree 或 ./Tree.tsx → Tree.tsx.js 的脚本
	componentModule := []string{target + ".tsx.js"}
	if strings.HasSuffix(target, ".tsx") {
		componentModule = append(componentModule, target+".js")
	}
	var prefer []string
	for _, candidate := range componentModule {
		if _, ok := p.Modules[candidate]; ok {
			prefer = append(prefer, candidate)
		}
	}
	cands = append(prefer, cands...)
	for _, c := range cands {
		if _, ok := p.Modules[c]; ok {
			return c, true
		}
	}
	return "", false
}

func splitPath(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	return a + "/" + b
}

// Digest 返回组件包内容的规范摘要(sha256:hex),用于插件完整性校验:
// 覆盖 entry、每个组件的 Plan/Style/I18n/脚本模块,以及其余可导入模块。
// 同输入同字节,与落盘产物无关(不依赖文件名大小写或临时目录)。
func (p *Package) Digest() string {
	type comp struct {
		Name   string
		Module string
		Plan   []byte
		Style  map[string]map[string]any
		I18n   map[string]map[string]string
	}
	h := sha256.New()
	fmt.Fprintf(h, "entry:%s\n", p.Entry)
	comps := make([]comp, 0, len(p.Components))
	for _, c := range p.Components {
		comps = append(comps, comp{Name: c.Name, Module: c.Module, Plan: c.Plan, Style: c.Style, I18n: c.I18n})
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i].Name < comps[j].Name })
	for _, c := range comps {
		sum := sha256.Sum256(c.Plan)
		fmt.Fprintf(h, "c:%s|%s|%x|%s|%s\n", c.Name, c.Module, sum,
			canonJSON(c.Style), canonJSON(c.I18n))
	}
	// 组件脚本已在组件行覆盖;这里只算其余相对导入模块。
	compMods := map[string]bool{}
	for _, c := range comps {
		compMods[c.Module] = true
	}
	names := make([]string, 0, len(p.Modules))
	for n := range p.Modules {
		if !compMods[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		sum := sha256.Sum256(p.Modules[n])
		fmt.Fprintf(h, "m:%s|%x\n", n, sum)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func canonJSON(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// DirSignature 返回组件目录的变更指纹(路径 + mtime + 大小),供
// app.WatchDir / adat watch 这类轮询热重载使用。扩展名集合与 CompileDir
// 的可编译输入保持一致(.tsx/.ts/.js/.mjs)。
func DirSignature(dir string) string {
	type fv struct {
		Name string    `json:"n"`
		Mod  time.Time `json:"m"`
		Size int64     `json:"s"`
	}
	var files []fv
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".ts", ".tsx", ".js", ".mjs":
			files = append(files, fv{path, info.ModTime(), info.Size()})
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	b, _ := json.Marshal(files)
	return string(b)
}

// —— 产物落盘与校验(§5.6 简化版) ——

// FileEntry 是 legacy manifest 的文件表项。
type FileEntry struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// CompEntry 是 legacy manifest 的组件表项(plan/module/style/i18n)。
type CompEntry struct {
	Name       string `json:"name"`
	Plan       string `json:"plan"`
	Module     string `json:"module"`
	ModuleFile string `json:"moduleFile"`
	Style      string `json:"style,omitempty"`
	I18n       string `json:"i18n,omitempty"`
}

// ModuleEntry 是相对导入模块的产物表项。
type ModuleEntry struct {
	Path string `json:"path"`
	File string `json:"file"`
}

// Manifest 是 ada_t legacy 组件包清单(ui.manifest.json format 2)。
// 批2 起它不再是签名对象(ada_plugin format 3 才是);保留只为
// 过渡期源码插件的本地预编译装载。
type Manifest struct {
	Format      int           `json:"format"`
	PlanVersion int           `json:"planVersion"`
	Entry       string        `json:"entry"`
	Components  []CompEntry   `json:"components"`
	Modules     []ModuleEntry `json:"modules,omitempty"`
	Files       []FileEntry   `json:"files"`
	Digest      string        `json:"digest,omitempty"`
}

// ComputeDigest 是 legacy 摘要(canonical JSON 的 sha256,无域前缀):
// 只与本包 Build/Verify 自洽,不进签名组合摘要。
func (m *Manifest) ComputeDigest() (string, error) {
	type canonical struct {
		Format      int           `json:"format"`
		PlanVersion int           `json:"planVersion"`
		Entry       string        `json:"entry"`
		Components  []CompEntry   `json:"components"`
		Modules     []ModuleEntry `json:"modules,omitempty"`
		Files       []FileEntry   `json:"files"`
	}
	raw, err := json.Marshal(canonical{m.Format, m.PlanVersion, m.Entry, m.Components, m.Modules, m.Files})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Build 把产物写到 outDir:每个组件 plan/module/style/i18n、相对导入模块、
// ui.manifest.json。摘要覆盖清单全部字段(不含 digest 自身)。
func (p *Package) Build(outDir string) (*Manifest, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("compile: 创建输出目录失败: %w", err)
	}
	files := map[string][]byte{}
	comps := make([]CompEntry, 0, len(p.Components))
	for _, c := range p.Components {
		comp := CompEntry{Name: c.Name, Module: c.Module}
		comp.Plan = c.Name + ".plan.json"
		files[comp.Plan] = c.Plan
		comp.ModuleFile = c.Name + ".module.js"
		files[comp.ModuleFile] = c.Script
		if c.Style != nil {
			comp.Style = c.Name + ".style.json"
			b, err := json.Marshal(c.Style)
			if err != nil {
				return nil, fmt.Errorf("compile: 序列化 %s 样式失败: %w", c.Name, err)
			}
			files[comp.Style] = b
		}
		if c.I18n != nil {
			comp.I18n = c.Name + ".i18n.json"
			b, err := json.Marshal(c.I18n)
			if err != nil {
				return nil, fmt.Errorf("compile: 序列化 %s 文案失败: %w", c.Name, err)
			}
			files[comp.I18n] = b
		}
		comps = append(comps, comp)
	}
	// 其余模块(相对导入的脚本):保留原始路径,落盘名扁平化避免同名。
	mods := make([]ModuleEntry, 0, len(p.Modules))
	compMods := map[string]bool{}
	for _, c := range p.Components {
		compMods[c.Module] = true
	}
	for name, code := range p.Modules {
		if compMods[name] {
			continue // 组件脚本已写入 <Name>.module.js
		}
		file := "dep_" + strings.ReplaceAll(strings.ReplaceAll(name, "/", "_"), ".", "_") + ".js"
		files[file] = code
		mods = append(mods, ModuleEntry{Path: name, File: file})
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Path < mods[j].Path })
	// 组件顺序固定按名字排序,保证 manifest/digest 可复现。
	sort.Slice(comps, func(i, j int) bool { return comps[i].Name < comps[j].Name })

	m := &Manifest{Format: ArtifactFormat, PlanVersion: PlanVersion, Entry: p.Entry,
		Components: comps, Modules: mods}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		b := files[n]
		sum := sha256.Sum256(b)
		m.Files = append(m.Files, FileEntry{Name: n, SHA256: hex.EncodeToString(sum[:]), Bytes: len(b)})
	}
	digest, err := m.ComputeDigest()
	if err != nil {
		return nil, err
	}
	m.Digest = digest
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(outDir, n), files[n], 0o644); err != nil {
			return nil, fmt.Errorf("compile: 写 %s 失败: %w", n, err)
		}
	}
	mj, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(outDir, ap.ArtifactName), mj, 0o644); err != nil {
		return nil, fmt.Errorf("compile: 写 %s 失败: %w", ap.ArtifactName, err)
	}
	return m, nil
}

// Verify 校验 outDir 里的 legacy 产物与 manifest 一致(文件表
// 哈希/字节 + 清单摘要)。format 3 产物不走这里:它由 ada_plugin
// Verify 校验、ada_tsx 宿主装载。
func Verify(outDir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(outDir, ap.ArtifactName))
	if err != nil {
		return nil, fmt.Errorf("compile: 读取 %s 失败: %w", ap.ArtifactName, err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("compile: 清单不是合法 JSON: %w", err)
	}
	if m.Format != ArtifactFormat {
		return nil, fmt.Errorf("compile: legacy 产物格式 %d 不支持(本路径只认 %d;format 3 请走 ada_tsx 宿主)", m.Format, ArtifactFormat)
	}
	if m.PlanVersion != PlanVersion {
		return nil, fmt.Errorf("compile: planVersion %d 不支持(当前 %d)", m.PlanVersion, PlanVersion)
	}
	want, err := m.ComputeDigest()
	if err != nil {
		return nil, err
	}
	if m.Digest == "" || m.Digest != want {
		return nil, fmt.Errorf("compile: %s: 清单 digest 不符", ap.CodeArtifact)
	}
	for _, f := range m.Files {
		if f.Name == "" || strings.ContainsAny(f.Name, `/\:`) || f.Name == "." || f.Name == ".." {
			return nil, fmt.Errorf("compile: 含非法文件名 %q", f.Name)
		}
		raw, err := os.ReadFile(filepath.Join(outDir, f.Name))
		if err != nil {
			return nil, fmt.Errorf("compile: 产物 %s 缺失: %w", f.Name, err)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != f.SHA256 || len(raw) != f.Bytes {
			return nil, fmt.Errorf("compile: %s: 产物 %s 摘要/字节数不符", ap.CodeArtifact, f.Name)
		}
	}
	return &m, nil
}

// ParseBuilt 从 ui.manifest.json + 产物文件复原组件包:
// 不读 TSX 源码、不编译,只做摘要/文件校验。
func ParseBuilt(uiDir string) (*Package, error) {
	m, err := Verify(uiDir)
	if err != nil {
		return nil, err
	}
	p := &Package{Dir: uiDir, Entry: m.Entry, Modules: map[string][]byte{}, Artifact: m}
	for _, c := range m.Components {
		plan, err := os.ReadFile(filepath.Join(uiDir, c.Plan))
		if err != nil {
			return nil, fmt.Errorf("compile: 读取 %s 失败: %w", c.Plan, err)
		}
		script, err := os.ReadFile(filepath.Join(uiDir, c.ModuleFile))
		if err != nil {
			return nil, fmt.Errorf("compile: 读取 %s 失败: %w", c.ModuleFile, err)
		}
		comp := &Component{Name: c.Name, Plan: plan, Module: c.Module, Script: script, HasScript: len(script) > 0}
		if c.Style != "" {
			b, err := os.ReadFile(filepath.Join(uiDir, c.Style))
			if err != nil {
				return nil, fmt.Errorf("compile: 读取 %s 失败: %w", c.Style, err)
			}
			var style map[string]map[string]any
			if err := json.Unmarshal(b, &style); err != nil {
				return nil, fmt.Errorf("compile: %s 不是合法样式 JSON: %w", c.Style, err)
			}
			comp.Style = style
		}
		if c.I18n != "" {
			b, err := os.ReadFile(filepath.Join(uiDir, c.I18n))
			if err != nil {
				return nil, fmt.Errorf("compile: 读取 %s 失败: %w", c.I18n, err)
			}
			var i18n map[string]map[string]string
			if err := json.Unmarshal(b, &i18n); err != nil {
				return nil, fmt.Errorf("compile: %s 不是合法文案 JSON: %w", c.I18n, err)
			}
			comp.I18n = i18n
		}
		p.Modules[c.Module] = script
		p.Components = append(p.Components, comp)
	}
	for _, mod := range m.Modules {
		b, err := os.ReadFile(filepath.Join(uiDir, mod.File))
		if err != nil {
			return nil, fmt.Errorf("compile: 读取模块 %s 失败: %w", mod.File, err)
		}
		p.Modules[mod.Path] = b
	}
	return p, nil
}
