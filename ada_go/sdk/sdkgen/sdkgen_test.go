package sdkgen_test

// SDK 生成门禁:生成物入仓且与源逐字节一致,词表/契约改了而没重跑
// 生成时这里变红。重跑方式:在 ada_go 目录 go generate ./sdk/sdkgen/

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/sdk/sdkgen"
)

// sdkTSdir 定位 sdk/ts(本包在 sdk/sdkgen,生成物在同级 ts 目录)。
func sdkTSdir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(file), "..", "ts")
}

func TestGeneratedFilesMatchSource(t *testing.T) {
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("生成物为空")
	}
	for _, f := range files {
		path := filepath.Join(sdkTSdir(t), f.Name)
		current, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("生成物 %s 缺失(重跑 go generate ./sdk/sdkgen/): %v", f.Name, err)
		}
		if !bytes.Equal(current, f.Content) {
			t.Fatalf("生成物 %s 与源漂移:改了词表/契约后须重跑 go generate ./sdk/sdkgen/ 并提交生成物", f.Name)
		}
		if !bytes.Contains(f.Content, []byte("DO NOT EDIT")) {
			t.Fatalf("生成物 %s 缺少勿手改标注", f.Name)
		}
		if bytes.Contains(f.Content, []byte("\r\n")) {
			t.Fatalf("生成物 %s 含 CRLF,生成必须确定性输出 LF", f.Name)
		}
	}
}

func TestGenerateDeterministic(t *testing.T) {
	first, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		next, err := sdkgen.Generate()
		if err != nil {
			t.Fatal(err)
		}
		if len(next) != len(first) {
			t.Fatalf("生成物数量不稳定: %d vs %d", len(first), len(next))
		}
		for j := range first {
			if next[j].Name != first[j].Name || !bytes.Equal(next[j].Content, first[j].Content) {
				t.Fatalf("第 %d 次生成 %s 与首次不一致(排序/时间戳泄漏?)", i+2, first[j].Name)
			}
		}
	}
}

func TestGeneratedTypesCoverVocabulary(t *testing.T) {
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	var types string
	for _, f := range files {
		if f.Name == "generated.d.ts" {
			types = string(f.Content)
		}
	}
	if types == "" {
		t.Fatal("缺少 generated.d.ts")
	}
	// host 命名空间全集、caps 命名空间与形态、信任等级都必须出现在类型里。
	for _, ns := range caps.HostNamespaces() {
		if !strings.Contains(types, strconv.Quote(ns)) {
			t.Errorf("generated.d.ts 缺少 host 命名空间 %q", ns)
		}
	}
	for _, ns := range caps.CapNamespaces() {
		if !strings.Contains(types, "\n  "+ns+":") {
			t.Errorf("generated.d.ts 的 CapHostNamespaces 缺少 caps 命名空间 %q", ns)
		}
	}
	for _, form := range caps.CapForms() {
		want := strconv.Quote(form)
		if strings.HasSuffix(form, ".*") {
			want = "`" + strings.TrimSuffix(form, "*") + "${string}`"
		}
		if !strings.Contains(types, want) {
			t.Errorf("generated.d.ts 缺少 cap 形态 %q(期望 %s)", form, want)
		}
	}
	for _, level := range caps.TrustLevels() {
		if !strings.Contains(types, strconv.Quote(string(level))) {
			t.Errorf("generated.d.ts 缺少信任等级 %q", level)
		}
	}
	// 服务版本声明相关类型(件二的 provideVersions / inject.versions)。
	for _, name := range []string{
		"ProvideVersions", "InjectVersions", "InjectDeclaration",
		"ServiceVersionDeclaration", "KernelInject", "ServiceSpec",
		"provideVersions?:", "versions?: InjectVersions",
		"minVersion?:", "maxVersion?:",
	} {
		if !strings.Contains(types, name) {
			t.Errorf("generated.d.ts 缺少 %q", name)
		}
	}
}

// TestKernelCodesComplete 解析 contract/errors.go 的 Code 常量全集,
// 核对生成器登记无遗漏:contract 新增错误码而生成器没跟上时变红。
func TestKernelCodesComplete(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	errorsPath := filepath.Join(filepath.Dir(file), "..", "..",
		"platform", "kernel", "contract", "errors.go")
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, errorsPath, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", errorsPath, err)
	}
	var declared []string
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || value.Type == nil {
				continue
			}
			if ident, ok := value.Type.(*ast.Ident); !ok || ident.Name != "Code" {
				continue
			}
			for _, expr := range value.Values {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				code, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("错误码字面量 %s 无法解析: %v", lit.Value, err)
				}
				declared = append(declared, code)
			}
		}
	}
	if len(declared) == 0 {
		t.Fatal("未从 contract/errors.go 解析到任何错误码,门禁失效")
	}
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	var types string
	for _, f := range files {
		if f.Name == "generated.d.ts" {
			types = string(f.Content)
		}
	}
	for _, code := range declared {
		if !strings.Contains(types, strconv.Quote(code)) {
			t.Errorf("contract 错误码 %q 未进入 generated.d.ts:在 sdkgen 的 kernelCodes 登记后重跑生成", code)
		}
	}
}

// 批 4 TS 字面量漂移门禁:内置 TS 插件拿不到 Go 常量,invoke("…")
// 反向方法名与 ADA_BOT_* 环境变量名只能写字面量;逐个扫描核对在
// seam/control 单源词表内,拼错/改名漏改在这里变红,不等运行时
// 报未知反向方法。
//
// 扫描面与解析口径(赵云评审 11 加固):plugins/ 与 examples/ 的全部
// .ts;只认从 "ada:host" 导入的 invoke(含 as 别名与命名空间导入),
// ada:tools 的同名 invoke、模板字符串里的生成代码文本不误报。
// 首参按表达式解析:单/双引号、模板字面量、字面量拼接、文件内
// const 字符串常量引用与模板插值都还原成完整方法名再核对;动态
// 后缀 invoke("memory."+op) 按前缀核对;无法静态解析的首参
// (变量、函数返回值等)直接变红,不许靠换写法绕过词表。
// ADA_BOT_* 同理:完整名核对词表,拼接碎片("_BOT_FOO" 这类)变红。

type tsInvokeHit struct {
	method string
	prefix bool // 动态后缀:method 只是方法名前缀
}

// tsStringConsts 收集文件内 const/let/var 字符串常量(字面量或拼接),
// 供 invoke 首参的常量引用与模板插值还原。解析不了的声明直接忽略,
// 引用到它时在调用点报无法静态解析。
func tsStringConsts(src string) map[string]string {
	declRe := regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:const|let|var)[ \t]+([A-Za-z_$][A-Za-z0-9_$]*)[ \t]*(?::[^=\n]+)?=[ \t]*([^\n;]+)`)
	consts := map[string]string{}
	// 常量引用常量时多轮迭代直到不再增长。
	for round := 0; round < 8; round++ {
		grew := false
		for _, m := range declRe.FindAllStringSubmatch(src, -1) {
			if _, ok := consts[m[1]]; ok {
				continue
			}
			if v, ok := evalTSStringExpr(m[2], consts); ok {
				consts[m[1]] = v
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	return consts
}

// evalTSStringExpr 求值纯字面量字符串表达式:字面量/常量引用以 + 拼接。
// 出现任何动态成分返回 ok=false。
func evalTSStringExpr(expr string, consts map[string]string) (string, bool) {
	rest := strings.TrimSpace(expr)
	var out strings.Builder
	for {
		v, n, ok := parseTSStringPrimary(rest, consts)
		if !ok {
			return "", false
		}
		out.WriteString(v)
		rest = strings.TrimSpace(rest[n:])
		if rest == "" {
			return out.String(), true
		}
		if !strings.HasPrefix(rest, "+") {
			return "", false
		}
		rest = strings.TrimSpace(rest[1:])
		if rest == "" {
			return "", false
		}
	}
}

// parseTSStringPrimary 解析一个字符串主元(字面量或常量标识符),
// 返回值与消费的字节数。模板字面量的 ${常量} 插值一并还原;
// 插值无法还原时 ok=false。
func parseTSStringPrimary(s string, consts map[string]string) (string, int, bool) {
	if s == "" {
		return "", 0, false
	}
	switch s[0] {
	case '"', '\'':
		quote := s[0]
		var out strings.Builder
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				if i+1 < len(s) {
					out.WriteByte(s[i+1])
					i++
				}
			case quote:
				return out.String(), i + 1, true
			case '\n':
				return "", 0, false
			default:
				out.WriteByte(s[i])
			}
		}
		return "", 0, false
	case '`':
		var out strings.Builder
		for i := 1; i < len(s); i++ {
			switch {
			case s[i] == '\\' && i+1 < len(s):
				out.WriteByte(s[i+1])
				i++
			case s[i] == '`':
				return out.String(), i + 1, true
			case s[i] == '$' && i+1 < len(s) && s[i+1] == '{':
				end := strings.IndexByte(s[i:], '}')
				if end < 0 {
					return "", 0, false
				}
				name := strings.TrimSpace(s[i+2 : i+end])
				v, ok := consts[name]
				if !ok {
					return "", 0, false
				}
				out.WriteString(v)
				i += end
			default:
				out.WriteByte(s[i])
			}
		}
		return "", 0, false
	default:
		m := regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*`).FindString(s)
		if m == "" {
			return "", 0, false
		}
		v, ok := consts[m]
		if !ok {
			return "", 0, false
		}
		return v, len(m), true
	}
}

// tsInvokeNames 返回文件里从 "ada:host" 导入的 invoke 本地名
// (含 as 别名),以及命名空间导入的本地名(调用形态 ns.invoke(...))。
func tsInvokeNames(src string) (names []string, namespaces []string) {
	namedRe := regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*["']ada:host["']`)
	for _, m := range namedRe.FindAllStringSubmatch(src, -1) {
		for _, part := range strings.Split(m[1], ",") {
			fields := strings.Fields(strings.TrimSpace(part))
			if len(fields) == 1 && fields[0] == "invoke" {
				names = append(names, "invoke")
			}
			if len(fields) == 3 && fields[0] == "invoke" && fields[1] == "as" {
				names = append(names, fields[2])
			}
		}
	}
	nsRe := regexp.MustCompile(`import\s*\*\s*as\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*from\s*["']ada:host["']`)
	for _, m := range nsRe.FindAllStringSubmatch(src, -1) {
		namespaces = append(namespaces, m[1])
	}
	return names, namespaces
}

// scanTSInvokeLiterals 找出文件里全部 ada:host invoke 调用的首参:
// 能还原的给 hit,还原不了的给 problem(调用方变红)。
func scanTSInvokeLiterals(src string) (hits []tsInvokeHit, problems []string) {
	names, namespaces := tsInvokeNames(src)
	if len(names) == 0 && len(namespaces) == 0 {
		return nil, nil
	}
	consts := tsStringConsts(src)
	var patterns []string
	for _, name := range names {
		patterns = append(patterns, `\b`+regexp.QuoteMeta(name)+`\s*\(`)
	}
	for _, ns := range namespaces {
		patterns = append(patterns, `\b`+regexp.QuoteMeta(ns)+`\.invoke\s*\(`)
	}
	callRe := regexp.MustCompile(strings.Join(patterns, "|"))
	for _, loc := range callRe.FindAllStringIndex(src, -1) {
		rest := strings.TrimSpace(src[loc[1]:])
		// 首参表达式:字面量/常量拼接,尾部动态成分记为前缀。
		var method strings.Builder
		prefix := false
		ok := true
		for {
			v, n, pok := parseTSStringPrimary(rest, consts)
			if !pok {
				if method.Len() == 0 {
					ok = false
				} else {
					prefix = true
				}
				break
			}
			method.WriteString(v)
			rest = strings.TrimSpace(rest[n:])
			if !strings.HasPrefix(rest, "+") {
				break
			}
			rest = strings.TrimSpace(rest[1:])
		}
		if !ok {
			snippet := rest
			if len(snippet) > 40 {
				snippet = snippet[:40]
			}
			problems = append(problems, "invoke 首参无法静态解析(方法名必须写字面量或文件内字符串常量): "+snippet)
			continue
		}
		hits = append(hits, tsInvokeHit{method: method.String(), prefix: prefix})
	}
	return hits, problems
}

// checkTSInvokeHit 核对一个 hit 是否在 seam/control 词表内,
// 返回空串表示通过,否则是变红理由。
func checkTSInvokeHit(hit tsInvokeHit) string {
	if !regexp.MustCompile(`^[a-z][a-zA-Z0-9_.]*$`).MatchString(hit.method) {
		return "invoke 方法名形态非法"
	}
	if !hit.prefix {
		if control.IsReverseMethod(hit.method) {
			return ""
		}
		return "不在 seam/control 反向方法词表内"
	}
	if !strings.HasSuffix(hit.method, ".") {
		return "invoke 动态拼接的前缀必须以 . 结尾"
	}
	for _, prefix := range control.ReverseMethodPrefixes() {
		if hit.method == prefix {
			return ""
		}
	}
	for _, known := range control.ReverseMethods() {
		if strings.HasPrefix(known, hit.method) {
			return ""
		}
	}
	return "invoke 前缀不在 seam/control 反向方法词表内"
}

// scanTSEnvLiterals 核对 ADA_BOT_* 字面量:完整名必须在词表内,
// 拼接碎片(_BOT_XXX 且前面不是 ADA)变红,防 "ADA"+"_BOT_FOO" 绕过。
func scanTSEnvLiterals(src string) (checked int, problems []string) {
	envOK := map[string]bool{}
	for _, name := range control.BotEnvNames() {
		envOK[name] = true
	}
	for _, name := range regexp.MustCompile(`ADA_BOT_[A-Z][A-Z_]*`).FindAllString(src, -1) {
		checked++
		if !envOK[name] {
			problems = append(problems, name+" 不在 seam/control 身份环境变量词表内")
		}
	}
	for _, loc := range regexp.MustCompile(`_BOT_[A-Z][A-Z_]*`).FindAllStringIndex(src, -1) {
		if loc[0] >= 3 && src[loc[0]-3:loc[0]] == "ADA" {
			continue // 完整名已在上面核对
		}
		checked++
		problems = append(problems, src[loc[0]:loc[1]]+" 是 ADA_BOT_* 的拼接碎片,环境变量名必须写完整字面量")
	}
	return checked, problems
}

func TestTSPluginLiteralsInVocab(t *testing.T) {
	base := filepath.Join(sdkTSdir(t), "..", "..")
	checkedByRoot := map[string]int{}
	for _, rootName := range []string{"plugins", "examples"} {
		root := filepath.Join(base, rootName)
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".ts") {
				return err
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			src := string(raw)
			hits, problems := scanTSInvokeLiterals(src)
			for _, p := range problems {
				t.Errorf("%s: %s", path, p)
			}
			for _, hit := range hits {
				checkedByRoot[rootName]++
				if reason := checkTSInvokeHit(hit); reason != "" {
					t.Errorf("%s: invoke(%q) %s", path, hit.method, reason)
				}
			}
			envChecked, envProblems := scanTSEnvLiterals(src)
			checkedByRoot[rootName] += envChecked
			for _, p := range envProblems {
				t.Errorf("%s: %s", path, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描 %s 的 TS 文件失败: %v", rootName, err)
		}
		if checkedByRoot[rootName] == 0 {
			t.Fatalf("%s 没有扫到任何 TS 字面量,门禁失效(路径或解析已漂移)", rootName)
		}
	}
}

// TestScanTSInvokeLiteralsForms 用合成源码守住门禁的解析面:
// 换引号/拼接/常量/别名都还原核对,动态与不可解析不放行。
func TestScanTSInvokeLiteralsForms(t *testing.T) {
	const header = "import { invoke } from \"ada:host\"\n"
	cases := []struct {
		name    string
		src     string
		want    []tsInvokeHit
		problem bool
	}{
		{"双引号", header + `invoke("bus.publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"单引号", header + `invoke('bus.publish', {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"模板字面量", header + "invoke(`bus.publish`, {})", []tsInvokeHit{{"bus.publish", false}}, false},
		{"空格", header + `invoke( "bus.publish" , {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"字面量拼接", header + `invoke("bus" + ".publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"单双混拼", header + `invoke('bus.' + "publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"常量引用", header + "const M = \"bus.publish\"\ninvoke(M, {})", []tsInvokeHit{{"bus.publish", false}}, false},
		{"常量拼接定义", header + "const M = \"bus\" + \".publish\"\ninvoke(M, {})", []tsInvokeHit{{"bus.publish", false}}, false},
		{"模板插值常量", header + "const M = \"bus.publish\"\ninvoke(`${M}`, {})", []tsInvokeHit{{"bus.publish", false}}, false},
		{"动态后缀前缀", header + `invoke("memory." + op, {})`, []tsInvokeHit{{"memory.", true}}, false},
		{"别名导入", "import { invoke as call } from \"ada:host\"\n" + `call("bus.publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"命名空间导入", "import * as host from \"ada:host\"\n" + `host.invoke("bus.publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"单引号导入", "import { invoke } from 'ada:host'\n" + `invoke("bus.publish", {})`, []tsInvokeHit{{"bus.publish", false}}, false},
		{"变量首参", header + `invoke(name, {})`, nil, true},
		{"函数返回值首参", header + `invoke(pick(), {})`, nil, true},
		{"模板插值变量", header + "invoke(`${name}`, {})", nil, true},
		{"非 host 的 invoke 不扫", "import { invoke } from \"ada:tools\"\n" + `invoke(name, {})`, nil, false},
		{"无导入不扫", `invoke("bus.publish", {})`, nil, false},
	}
	for _, tc := range cases {
		hits, problems := scanTSInvokeLiterals(tc.src)
		if tc.problem && len(problems) == 0 {
			t.Errorf("%s: 应报无法静态解析,实际 hits=%v", tc.name, hits)
		}
		if !tc.problem && len(problems) > 0 {
			t.Errorf("%s: 不应有 problem: %v", tc.name, problems)
		}
		if len(hits) != len(tc.want) {
			t.Errorf("%s: hits=%v, want %v", tc.name, hits, tc.want)
			continue
		}
		for i := range hits {
			if hits[i] != tc.want[i] {
				t.Errorf("%s: hits[%d]=%v, want %v", tc.name, i, hits[i], tc.want[i])
			}
		}
	}
	// 核对面:拼错的方法名/前缀变红,词表内放行。
	if reason := checkTSInvokeHit(tsInvokeHit{"bus.publsh", false}); reason == "" {
		t.Error("拼错的方法名应变红")
	}
	if reason := checkTSInvokeHit(tsInvokeHit{"nope.", true}); reason == "" {
		t.Error("词表外前缀应变红")
	}
	if reason := checkTSInvokeHit(tsInvokeHit{"memory", true}); reason == "" {
		t.Error("不以 . 结尾的动态前缀应变红")
	}
	// 环境变量:完整名核对,碎片变红,注释里的 ADA_BOT_* 不误报。
	if _, problems := scanTSEnvLiterals(`const x = "ADA_BOT_INSTRUCTION"`); len(problems) > 0 {
		t.Errorf("词表内环境变量不应变红: %v", problems)
	}
	if _, problems := scanTSEnvLiterals(`const x = "ADA_BOT_NOPE"`); len(problems) == 0 {
		t.Error("词表外环境变量应变红")
	}
	if _, problems := scanTSEnvLiterals(`const x = "ADA" + "_BOT_INSTRUCTION"`); len(problems) == 0 {
		t.Error("拼接碎片应变红")
	}
	if _, problems := scanTSEnvLiterals(`// 白名单只含 ADA_BOT_* 身份变量`); len(problems) > 0 {
		t.Errorf("注释里的 ADA_BOT_* 不应误报: %v", problems)
	}
}
