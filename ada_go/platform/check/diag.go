package check

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_plugin"
	tsx "github.com/issueye/ada_tsx"
)

// Diagnose 静态核对目标插件的权限声明与源码实际使用是否对齐。
//
// 清单校验只能判「声明本身合法」,判不了「用了却没声明」:host 漏声明
// 的 ada:* 模块运行期被裁掉、hostMethods 漏声明的反向方法被 EDENIED、
// ui.capabilities 漏声明的宿主服务被桌面宿主拒绝——这些都要作者在
// 真机上撞一次才知道。check 在这里先撞:扫描源码的 import/invoke/
// api.call 形态,与声明逐项对齐,报错直接给出补哪一段。
//
// 扫描口径:只认 import 形态的 ada:<ns>、ada:host 的 invoke("方法")
// 与 UI 的 host.dispatch("host.方法") 字面量,注释里提一句不算使用——
// 面向作者的诊断宁可漏报动态拼接,也不能误报到 check 不可信。
// UI 侧另查 ada_tsx 作者面:旧 ada_t 模板语法(ada:surface/
// export const template/a-if/a-bind/ctx.api)明示失效并给迁移口径,
// 裸 import 只许 mygo/ui、mygo/go、mygo/app 与相对路径,组件文件
// 必须存在且 default export。
func Diagnose(m *plugin.Manifest) (problems, warnings []string) {
	if m == nil || m.Dir == "" {
		return nil, nil
	}
	backend := scanSources(m.Dir, uiDirName(m))
	ui := scanUISources(m)

	if m.Kind == "ts" {
		declared := map[string]bool{}
		for _, ns := range m.Host {
			declared[ns] = true
		}
		for _, ns := range sortedKeys(backend.adaModules) {
			if ns == "store" || ns == "tool" {
				continue // 核心机制模块,任何白名单下保留
			}
			if !caps.ValidHostNamespace(ns) {
				problems = append(problems, fmt.Sprintf(
					"源码 import \"ada:%s\",但它不是合法的宿主命名空间(合法值:%s;ada:store/ada:tool 为核心模块):改用合法命名空间,或删掉该 import",
					ns, strings.Join(caps.HostNamespaces(), "/")))
				continue
			}
			if !declared["*"] && !declared[ns] {
				problems = append(problems, fmt.Sprintf(
					"源码 import \"ada:%s\",但清单 host 未声明 %q:在 plugin.json 补 \"host\": [%q, ...](未声明默认零命名空间,运行期该模块会被裁掉)",
					ns, ns, ns))
			}
		}
		if backend.usesNet && !declared["*"] && !declared["net"] {
			problems = append(problems, "源码用到 fetch/node 网络模块,但清单 host 未声明 \"net\":在 plugin.json 补 \"host\": [\"net\", ...](未声明时网络出口被裁掉)")
		}
		if m.Host == nil && len(problems) == 0 {
			warnings = append(warnings, "清单未声明 host(默认零命名空间);不用宿主能力建议显式写 \"host\": [],意图更清楚")
		}

		for _, method := range sortedKeys(backend.hostMethods) {
			if plugin.HostMethodAllowed(m.HostMethods, method) {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"源码经 ada:host.invoke 调用反向方法 %q,但清单 hostMethods 未覆盖:在 plugin.json 补 \"hostMethods\": [%q](或同域通配 %q),且 host 需含 \"host\";未声明的方法运行期被 EDENIED 拒绝",
				method, method, methodDomain(method)+".*"))
		}
		for _, prefix := range sortedKeys(backend.hostPrefixes) {
			if plugin.HostMethodAllowed(m.HostMethods, prefix+"__probe") {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"源码以拼接前缀 %q 调用反向方法,但清单 hostMethods 未覆盖:在 plugin.json 补 \"hostMethods\": [%q],且 host 需含 \"host\"",
				prefix, strings.TrimSuffix(prefix, ".")+".*"))
		}
		if !backend.dynamicInvoke {
			for _, declaredMethod := range m.HostMethods {
				used := false
				for method := range backend.hostMethods {
					if plugin.HostMethodAllowed([]string{declaredMethod}, method) {
						used = true
					}
				}
				for prefix := range backend.hostPrefixes {
					if strings.HasPrefix(declaredMethod, strings.TrimSuffix(prefix, ".")) {
						used = true
					}
				}
				if !used {
					warnings = append(warnings, fmt.Sprintf(
						"清单 hostMethods 声明了 %q,但源码没有对应的 invoke 调用:删冗余声明,或确认调用不是动态拼接", declaredMethod))
				}
			}
		}
	}

	// caps:声明合法性已由清单校验把关,这里查与 trust/host 的对齐。
	trust := caps.Trust(m.Trust)
	if trust == "" || m.Kind == "ts" {
		// 磁盘 TS 插件的 trust 不能自述,装载时一律 third-party。
		if m.Kind == "ts" {
			trust = caps.TrustThirdParty
		} else if trust == "" {
			trust = caps.TrustThirdParty
		}
	}
	for _, spec := range m.Caps {
		c, err := caps.Parse(spec)
		if err != nil {
			continue
		}
		if !caps.AllowedByTrust(c, trust) {
			if m.Kind == "ui" && c.Namespace() == "ui" {
				// 纯 UI 插件的 caps ui 是桌面安装同意的声明,信任靠
				// 签名安装提升;源码目录按 third-party 计必然不够,
				// 这不是作者要删的声明,只提醒发布路径。
				warnings = append(warnings, fmt.Sprintf(
					"清单 caps 声明了 %q(需要 %q 信任):源码目录按 %q 计,发布时经签名安装提升信任即可,不要删这条声明",
					spec, caps.Requirement(c), trust))
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"清单 caps 声明了 %q,但它需要 %q 信任等级,当前按 %q 计:删掉该能力,或经签名安装提升信任(trust 不能在 plugin.json 里自述提升)",
				spec, caps.Requirement(c), trust))
		}
		if m.Kind == "ts" {
			hosts, _ := caps.HostNamespacesForCap(c)
			for _, ns := range hosts {
				found := false
				for _, h := range m.Host {
					if h == ns || h == "*" {
						found = true
					}
				}
				if !found {
					problems = append(problems, fmt.Sprintf(
						"清单 caps 声明了 %q,但 host 未声明对应的 %q:TS 入口会被白名单裁掉,在 plugin.json 补 \"host\": [%q, ...],或删掉该 caps",
						spec, ns, ns))
				}
			}
		}
	}

	// ui 槽位门禁:槽位名/title/尺寸/window.pet 在 check 期判,
	// 不等装载期整包失败或声明了永不显示。
	if m.UI != nil {
		slotProblems, slotWarnings := diagnoseSlots(m)
		problems = append(problems, slotProblems...)
		warnings = append(warnings, slotWarnings...)
	}

	// ui 作者面:旧语法/裸 import/组件缺失在 check 期就报错,
	// 不等打包或装载。问题统一以 "UI " 开头(ada pack 按此过滤)。
	problems = append(problems, ui.problems...)
	warnings = append(warnings, ui.warnings...)

	// ui.capabilities:组件经 host.dispatch("host.方法") 调的宿主
	// 服务必须在 ui 段声明,否则桌面宿主拒绝。
	if m.UI != nil {
		for _, method := range sortedKeys(ui.hostCalls) {
			capability := "host." + method
			if m.Allows(capability) {
				continue
			}
			problems = append(problems, fmt.Sprintf(
				"UI 组件调用宿主服务 %q,但清单 ui.capabilities 未声明:在 plugin.json 的 ui 段补 \"capabilities\": [%q](或同域通配 %q);未声明的调用会被桌面宿主拒绝",
				capability, capability, "host."+methodDomain(method)+".*"))
		}
	}

	// 技能文件:声明了就要存在,否则模型侧技能静默缺失。
	for _, s := range m.Skills {
		abs, err := s.ResolvePath(m.Dir)
		if err != nil {
			continue // 占位符类错误已在清单校验期点名
		}
		if _, err := os.Stat(abs); err != nil {
			problems = append(problems, fmt.Sprintf(
				"清单 skills 声明了技能 %q,但文件不存在:%s(把 SKILL.md 放到该路径,或删掉这条声明)", s.Name, abs))
		}
	}
	return problems, warnings
}

// methodDomain 取方法名的第一段(bot.task.stop → bot)。
func methodDomain(method string) string {
	if i := strings.Index(method, "."); i >= 0 {
		return method[:i]
	}
	return method
}

// sourceScan 是一次源码扫描的汇总。
type sourceScan struct {
	adaModules    map[string]bool
	hostMethods   map[string]bool
	hostPrefixes  map[string]bool
	hostCalls     map[string]bool
	usesNet       bool
	dynamicInvoke bool
	problems      []string // UI 作者面问题(以 "UI " 开头)
	warnings      []string // UI 守卫提示(字号下限等,不拦截)
}

var (
	adaImportPattern  = regexp.MustCompile(`(?:from\s+|import\s*\(\s*|require\s*\(\s*)["']ada:([a-z][a-z0-9-]*)["']`)
	invokePattern     = regexp.MustCompile(`\binvoke\(\s*["']([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)+)["']\s*[,)]`)
	invokeConcatPat   = regexp.MustCompile(`\binvoke\(\s*["']([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*\.)["']\s*\+`)
	invokeAnyPattern  = regexp.MustCompile(`\binvoke\(`)
	dispatchHostPat   = regexp.MustCompile(`dispatch\(\s*["']host["']\s*,\s*["']invoke["']\s*,\s*\{[^}]*method\s*:\s*["']([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)+)["']`)
	uiHostCallPattern = regexp.MustCompile(`\.call\(\s*["']host["']\s*,\s*["']([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)+)["']`)
	// 真 TSX 作者面:host.dispatch("host.bots.list", ...) 字面量。
	uiDispatchPattern = regexp.MustCompile(`\bdispatch\(\s*["']host\.([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*)["']`)
	// 裸 import 说明符(相对路径与 mygo/* 之外一律拒绝)。
	uiImportPattern = regexp.MustCompile(`(?:from\s+|import\s*\(\s*|import\s+)["']([^"']+)["']`)
	// tailwind 类名字面量:class="..."/className="..."/class={"..."}/
	// cx("...")/style="..."。动态拼接不查(宁漏不误)。
	uiClassPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bclass(?:Name)?\s*=\s*"([^"$]*)"`),
		regexp.MustCompile(`\bclass(?:Name)?\s*=\s*\{\s*"([^"$]*)"\s*\}`),
		regexp.MustCompile(`\bcx\(\s*"([^"$]*)"`),
		regexp.MustCompile(`\bstyle\s*=\s*"([^"$]*)"`),
	}
	// 旧 ada_t 模板语法标记:出现即明示失效。
	uiLegacyPatterns = []struct {
		marker string
		hint   string
	}{
		{"ada:surface", "改从 \"mygo/ui\" 导入元素与 reactive/createSignal"},
		{"export const template", "组件改 default export 函数组件,直接 return JSX"},
		{"a-bind:", "改 JSX 属性表达式 prop={expr}"},
		{"a-if=", "改 <Show when={cond}>"},
		{"a-for=", "改 <For each={list} key={...}>"},
		{"a-model", "改 value + onChange 两向绑定"},
		{"a-on:", "改 onClick/onSubmit/onChange 等 JSX 事件 prop"},
		{"ctx.api", "改 await host.dispatch(\"host.方法\", ...) (从 \"mygo/go\" 导入 host)"},
		{"ctx.toast", "改从 \"mygo/ui\" 导入 toast"},
		{"ctx.theme", "改 useSignal(\"theme\") 读主题令牌 JSON"},
		{"ctx.on(", "改 onEvent(\"plugin.<id>.<事件>\", handler)"},
	}
)

// scanSources 扫描后端源码(跳过 ui/skills/node_modules)。
func scanSources(dir, skipUI string) sourceScan {
	scan := newScan()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "skills", "node_modules":
				return filepath.SkipDir
			}
			if skipUI != "" && skipUI != "." && path == filepath.Join(dir, skipUI) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSourceFile(d.Name()) {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		scan.absorbBackend(string(data))
		return nil
	})
	return scan
}

// scanUISources 扫描 ui 段目录下的组件源码:host.dispatch 能力
// 对齐 + 作者面形状(旧语法/裸 import/组件文件与 default export)。
func scanUISources(m *plugin.Manifest) sourceScan {
	scan := newScan()
	if m.UI == nil {
		return scan
	}
	dir := filepath.Join(m.Dir, m.UI.UIDir())
	declared := map[string]bool{}
	if m.UI.Entry != "" {
		declared[m.UI.Entry] = true
	}
	for _, c := range m.UI.Components {
		declared[c] = true
	}
	for _, slot := range m.UI.Slots {
		if slot.Component != "" {
			declared[slot.Component] = true
		}
	}
	componentFiles := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSourceFile(d.Name()) {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		src := string(data)
		rel, rerr := filepath.Rel(m.Dir, path)
		if rerr != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		for _, match := range uiDispatchPattern.FindAllStringSubmatch(src, -1) {
			scan.hostCalls[match[1]] = true
		}
		// 旧 api.call('host','方法') 仍计入能力对齐,但同时报旧语法。
		for _, match := range uiHostCallPattern.FindAllStringSubmatch(src, -1) {
			scan.hostCalls[match[1]] = true
		}
		// 视觉/无障碍守卫:圆角/阴影拦截、onClick 无 role 拦截、
		// 字号下限提示(见 ui_guard.go,含豁免机制)。
		guardProblems, guardWarnings := guardUISource(rel, src)
		scan.problems = append(scan.problems, guardProblems...)
		scan.warnings = append(scan.warnings, guardWarnings...)
		for _, legacy := range uiLegacyPatterns {
			if strings.Contains(src, legacy.marker) {
				scan.problems = append(scan.problems, fmt.Sprintf(
					"UI 源码 %s 用了旧 ada_t 模板语法 %q,已失效:%s(见技能 plugin-authoring 的 tsx 参考)",
					rel, legacy.marker, legacy.hint))
			}
		}
		for _, pat := range uiClassPatterns {
			for _, match := range pat.FindAllStringSubmatch(src, -1) {
				if strings.TrimSpace(match[1]) == "" {
					continue
				}
				if err := tsx.ValidateClassString(match[1]); err != nil {
					scan.problems = append(scan.problems, fmt.Sprintf(
						"UI 源码 %s 的类名 %q 不合法:%v(语义色用 bg-panel/text-muted/border-divider 等,见技能 plugin-authoring 的 tsx 参考)",
						rel, match[1], err))
				}
			}
		}
		for _, match := range uiImportPattern.FindAllStringSubmatch(src, -1) {
			spec := match[1]
			if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
				continue
			}
			switch spec {
			case "mygo/ui", "mygo/go", "mygo/app":
			default:
				scan.problems = append(scan.problems, fmt.Sprintf(
					"UI 源码 %s import %q 不在作者面内:只许 \"mygo/ui\"(元素/原语)、\"mygo/go\"(host/onEvent/useSignal)、\"mygo/app\"(能力面)与相对路径",
					rel, spec))
			}
		}
		base := d.Name()
		ext := filepath.Ext(base)
		if ext == ".tsx" || ext == ".jsx" {
			name := strings.TrimSuffix(base, ext)
			if _, dup := componentFiles[name]; !dup && declared[name] {
				componentFiles[name] = rel
				if !strings.Contains(src, "export default") {
					scan.problems = append(scan.problems, fmt.Sprintf(
						"UI 组件 %s(%s)缺少 default export:组件必须是 default export 的函数组件",
						name, rel))
				}
			}
		}
		return nil
	})
	// 清单声明的组件必须有源码文件(entry/components/槽位引用)。
	for _, name := range sortedKeys(declared) {
		if _, ok := componentFiles[name]; !ok {
			scan.problems = append(scan.problems, fmt.Sprintf(
				"UI 组件 %q 的源码不存在:期望 %s 下有 %s.tsx(default export 函数组件),或先 ada pack 产出 format 3 产物",
				name, filepath.ToSlash(m.UI.UIDir()), name))
		}
	}
	sort.Strings(scan.problems)
	sort.Strings(scan.warnings)
	return scan
}

func newScan() sourceScan {
	return sourceScan{
		adaModules:   map[string]bool{},
		hostMethods:  map[string]bool{},
		hostPrefixes: map[string]bool{},
		hostCalls:    map[string]bool{},
	}
}

// absorbBackend 把一份后端源码的声明相关使用并入扫描结果。
// invoke 只在文件 import 了 ada:host 时才算反向方法调用:
// ada:tools 的 invoke 是调工具,同名不同义,不能混。
func (s *sourceScan) absorbBackend(src string) {
	importsHost := false
	for _, match := range adaImportPattern.FindAllStringSubmatch(src, -1) {
		s.adaModules[match[1]] = true
		if match[1] == "host" {
			importsHost = true
		}
	}
	for _, mod := range []string{"node:http", "node:https", "node:net", "node:dns", "node:tls"} {
		if strings.Contains(src, mod) {
			s.usesNet = true
		}
	}
	if strings.Contains(src, "fetch(") {
		s.usesNet = true
	}
	if importsHost {
		for _, match := range invokePattern.FindAllStringSubmatch(src, -1) {
			s.hostMethods[match[1]] = true
		}
		for _, match := range invokeConcatPat.FindAllStringSubmatch(src, -1) {
			s.hostPrefixes[match[1]] = true
		}
		if invokeAnyPattern.MatchString(src) && len(s.hostMethods) == 0 && len(s.hostPrefixes) == 0 {
			s.dynamicInvoke = true
		}
	}
	for _, match := range dispatchHostPat.FindAllStringSubmatch(src, -1) {
		s.hostMethods[match[1]] = true
	}
}

func isSourceFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs":
		return true
	}
	return false
}

// uiDirName 返回 ui 段目录名;无 ui 段返回空串。
func uiDirName(m *plugin.Manifest) string {
	if m.UI == nil {
		return ""
	}
	return m.UI.UIDir()
}

// Compile 校验目标插件的编译面:后端 TS 编译 + ui 产物/源码。
//
// 先走 install.VerifyDir 的严格口径(摘要、ui 产物、附加文件);
// 唯一放宽的是「源码形态的 ui」:仓库与作者目录里的 ui/ 放的是
// .tsx 源码,ui.manifest.json 是打包时才生成的产物,VerifyDir 对它
// 必然报缺产物——那是打包形态的门禁,不是作者改代码时的错误。
// 源码形态时改校验:后端照常编译、ui 入口组件源码存在,并明示
// 产物校验在打包/安装(ada verify)时做。已打包形态仍严格校验。
func Compile(m *plugin.Manifest) (notes []string, err error) {
	if m.Dir == "" {
		return []string{"清单无来源目录,跳过编译校验"}, nil
	}
	if _, verr := install.VerifyDir(m.Dir, install.Options{}); verr == nil {
		return nil, nil
	} else if !isSourceUI(m) {
		return nil, verr
	}
	// 源码形态 ui:后端编译 + 入口组件存在性。
	if m.Kind == "ts" && m.Entry != "" {
		sources, serr := loader.CollectSources(m.Dir)
		if serr != nil {
			return nil, serr
		}
		if _, berr := compile.Build(m.ID, m.Entry, sources, compile.Options{}); berr != nil {
			return nil, fmt.Errorf("编译 %s 失败: %w", m.ID, berr)
		}
	}
	if m.UI != nil {
		uiDir := filepath.Join(m.Dir, m.UI.UIDir())
		found := ""
		for _, cand := range []string{m.UI.Entry, "index"} {
			for _, ext := range []string{".tsx", ".ts", ".jsx", ".js"} {
				if _, serr := os.Stat(filepath.Join(uiDir, cand+ext)); serr == nil {
					found = cand + ext
					break
				}
			}
			if found != "" {
				break
			}
		}
		if found == "" {
			return nil, fmt.Errorf("ui 入口组件 %q 的源码不存在:期望 %s 下有 %s.tsx(或 .ts/.jsx/.js),或已打包的 ui.manifest.json",
				m.UI.Entry, uiDir, m.UI.Entry)
		}
		notes = append(notes, fmt.Sprintf(
			"ui 为源码形态(%s),已校验 ui 段与入口组件;ui.manifest.json 产物校验在打包/安装时做(ada verify 仍严格)", found))
	}
	return notes, nil
}

// isSourceUI 报告插件带 ui 段但还没有打包产物 ui.manifest.json。
func isSourceUI(m *plugin.Manifest) bool {
	if m.UI == nil {
		return false
	}
	_, err := os.Stat(filepath.Join(m.Dir, m.UI.UIDir(), ada_plugin.ArtifactName))
	return os.IsNotExist(err)
}

// Explain 把加载期错误翻译成可操作措辞:未知字段时列出合法字段。
//
// plugin.json/preset 的未知字段由 DisallowUnknownFields 拒绝,原始
// 错误只有字段名,作者不知道合法集合;这里按清单结构反射出字段表
// (与 struct 同源,不手抄第二份),拼错字段时一眼能对上。
func Explain(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if !strings.Contains(msg, "unknown field") {
		return msg
	}
	// legacy 字段(deps/capabilities/slots/sha256/signature)只由桌面侧
	// 兼容旧清单,agent 清单出现即拒绝,不列进合法集合误导作者。
	legacy := map[string]bool{"deps": true, "capabilities": true, "slots": true, "sha256": true, "signature": true}
	var top []string
	for _, f := range jsonFields(reflect.TypeOf(ada_plugin.PluginManifest{})) {
		if !legacy[f] {
			top = append(top, f)
		}
	}
	return msg + "\n合法字段:plugin.json 顶层 " + strings.Join(top, "/") +
		";inject " + strings.Join(jsonFields(reflect.TypeOf(ada_plugin.Inject{})), "/") +
		";ui " + strings.Join(jsonFields(reflect.TypeOf(ada_plugin.Spec{})), "/") +
		";ui.slots[] " + strings.Join(jsonFields(reflect.TypeOf(ada_plugin.Slot{})), "/") +
		";preset 顶层 name/plugins/enable/disable/patch"
}

// jsonFields 反射出 struct 的 JSON 字段名(跳过不序列化字段)。
func jsonFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// diagnoseSlots 查 ui.slots 的落点契约(批4 入口语义):
//   - 槽位名不在宿主全集(ada_plugin.KnownSlots)是问题:装载期
//     会整包失败,check 先点名并给出全集;
//   - window.pet 是宠物专用槽:宿主只画 pet-buddy 的组件,第三方
//     声明永不显示还可能顶出空宠物窗,直接拦截;
//   - page.main/window.main/drawer.right/command/bot.menu/
//     settings.tab 缺 title 给警告:页头/窗标题/菜单行只能回落
//     插件名或 id,用户分不清落点;
//   - 清单 width/height 超槽位预算给警告:overlay 浮列宽 360、
//     drawer 抽屉宽上限 600、message.renderer 单插件高预算
//     160(宿主裁剪)、dialog 宽建议 ≤760 且须自带 max-w 约束。
func diagnoseSlots(m *plugin.Manifest) (problems, warnings []string) {
	for i, slot := range m.UI.Slots {
		if !ada_plugin.IsKnownSlot(slot.Slot) {
			problems = append(problems, fmt.Sprintf(
				"UI slots[%d] 槽位名 %q 不在宿主注册全集内,装载期会整包失败:改用合法槽位(%s)",
				i, slot.Slot, strings.Join(ada_plugin.KnownSlots, "/")))
			continue
		}
		if slot.Slot == "window.pet" && m.ID != "pet-buddy" {
			problems = append(problems, fmt.Sprintf(
				"UI slots[%d] 声明 window.pet:这是桌面宠物专用槽,宿主只画内置 pet-buddy 的组件,第三方声明永不显示;常驻小卡用 chat.overlay.top_right,独立工具窗用 window.main", i))
		}
		switch slot.Slot {
		case "page.main", "window.main", "drawer.right", "command", "bot.menu", "settings.tab":
			if strings.TrimSpace(slot.Title) == "" {
				warnings = append(warnings, fmt.Sprintf(
					"UI slots[%d] 槽位 %s 未声明 title:宿主页头/窗标题/菜单行只能回落插件名或 id,请补一句用户能认的标题(如 \"title\": \"定时任务\")",
					i, slot.Slot))
			}
		}
		switch slot.Slot {
		case "chat.overlay.top_right":
			if slot.Width > 360 {
				warnings = append(warnings, fmt.Sprintf(
					"UI slots[%d] chat.overlay.top_right width %d 超浮列宽 360:窄窗会被裁,改 width≤360 或 w-full 自适应", i, slot.Width))
			}
		case "drawer.right":
			if slot.Width > 600 {
				warnings = append(warnings, fmt.Sprintf(
					"UI slots[%d] drawer.right width %d 超抽屉宽上限 600:宿主抽屉壳 min 440/max 600,超出部分被裁", i, slot.Width))
			}
		case "message.renderer":
			if slot.Height > 160 {
				warnings = append(warnings, fmt.Sprintf(
					"UI slots[%d] message.renderer height %d 超单插件高预算 160:宿主按 160 裁剪,每条消息下方只放一行级批注,大内容走 dialog.layer/page.main", i, slot.Height))
			}
		case "dialog.layer":
			if slot.Width > 760 {
				warnings = append(warnings, fmt.Sprintf(
					"UI slots[%d] dialog.layer width %d 偏大:窄窗须自带 max-w-[94%%] 约束,否则弹窗溢出窗口", i, slot.Width))
			}
		}
	}
	return problems, warnings
}
