package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ValidationCommand 是宿主从项目标记文件发现的一条验证命令。
// 安全边界:命令只能来自固定白名单模板(按语言/工具),仓库内容
// 只能决定「有没有这类项目」,不能注入任意命令——package.json
// 只认 test/lint/typecheck 三个固定脚本名,Makefile 只认 test 目标
// 存在与否,命令文本恒为宿主写死的模板。Dir 是命令的工作目录
// (相对工作区根;空=根目录本身),多模块仓库每模块一条带目录。
type ValidationCommand struct {
	Command string
	Why     string
	Dir     string
}

// Line 是给模型看的可直接执行的命令:子模块带 cd 前缀,根模块
// 原样。目录名虽来自宿主扫描,但子目录名本身是仓库内容:含空格/
// &/;/| 等字符时未引用拼接会变成命令注入(含换行还会注入
// preamble 行),故目录名恒双引号引用,且发现侧拒绝含控制字符
// 与引号内仍会展开的字符(" $ ` % ! \\)的子目录——这类模块
// 不发命令,宁可漏发现也不发可注入的命令。
func (c ValidationCommand) Line() string {
	if c.Dir == "" || c.Dir == "." {
		return c.Command
	}
	return `cd "` + c.Dir + `" && ` + c.Command
}

// safeValidationDirName 报告子目录名能否安全进 cd 引用与
// preamble:控制字符(含换行/回车/制表)与双引号内仍有特殊
// 含义的字符一律拒绝;空格与 & ; | ( ) 等在双引号内是字面量,
// 引用后安全。
func safeValidationDirName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '"', '$', '`', '%', '!', '\\', '/':
			return false
		}
	}
	return true
}

// validationScanSubdirCap 是一层子目录扫描上限(与 AGENTS nested
// 同深度:根+一层);超限只扫排序靠前的,防巨型目录树拖慢接活。
const validationScanSubdirCap = 64

// DiscoverValidationCommands 按标记文件发现验证命令:工作区根
// + 一层子目录(多模块仓库每模块各一份,命令带工作目录)。
// 跳过隐藏目录与 node_modules/vendor/testdata;无标记返回空,
// 宿主不编造命令。根在前、子目录按名排序,结果确定。
func DiscoverValidationCommands(dir string) []ValidationCommand {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	out := discoverValidationIn(dir, "")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") ||
			name == "node_modules" || name == "vendor" || name == "testdata" ||
			!safeValidationDirName(name) {
			// 危险目录名(控制字符/换行/展开字符)不发现命令:
			// 它进 preamble 与 cd 命令都是注入面,漏发现明示无
			// 命令也比发可注入命令安全。
			continue
		}
		if scanned >= validationScanSubdirCap {
			break
		}
		scanned++
		out = append(out, discoverValidationIn(filepath.Join(dir, name), name)...)
	}
	return out
}

// discoverValidationIn 发现单个目录(根或一层子目录)内的验证
// 命令;rel 是相对工作区根的目录(根为空串),进 Dir 与 Why。
func discoverValidationIn(dir, rel string) []ValidationCommand {
	has := func(name string) bool {
		st, err := os.Stat(filepath.Join(dir, name))
		return err == nil && !st.IsDir()
	}
	why := func(marker string) string {
		if rel == "" {
			return marker
		}
		return rel + "/" + marker
	}
	var out []ValidationCommand
	if has("go.mod") {
		out = append(out,
			ValidationCommand{"go vet ./...", why("go.mod"), rel},
			ValidationCommand{"go test ./...", why("go.mod"), rel})
	}
	if has("package.json") {
		if scripts := packageScripts(filepath.Join(dir, "package.json")); scripts != nil {
			for _, name := range []string{"typecheck", "lint", "test"} {
				if strings.TrimSpace(scripts[name]) != "" {
					out = append(out, ValidationCommand{"npm run " + name, why("package.json scripts." + name), rel})
				}
			}
		}
	}
	if has("Cargo.toml") {
		out = append(out, ValidationCommand{"cargo test", why("Cargo.toml"), rel})
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.py") {
		out = append(out, ValidationCommand{"python -m pytest -q", why("Python 项目标记"), rel})
	}
	if has("Makefile") && makefileHasTest(filepath.Join(dir, "Makefile")) {
		out = append(out, ValidationCommand{"make test", why("Makefile test 目标"), rel})
	}
	return out
}

func packageScripts(path string) map[string]string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc.Scripts
}

func makefileHasTest(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "test:") || strings.HasPrefix(line, "test :") {
			return true
		}
	}
	return false
}

// validationPreamble 把验证闭环要求拼进机器人模式上下文:有写入
// 必须跑发现到的验证命令,失败把输出当 observation 修复再跑,
// 汇报验证段引用真实命令与结果。无发现命令时只要求明示。
func validationPreamble(dir string) string {
	cmds := DiscoverValidationCommands(dir)
	if len(cmds) == 0 {
		return "\n【验证闭环】工作区根及一层子目录未发现标准验证命令:有写入时自己找项目既有验证方式跑一遍;" +
			"确实没有可跑的验证,在汇报风险段明示「无验证记录」及原因,不要冒充已验证。"
	}
	var b strings.Builder
	b.WriteString("\n【验证闭环】本项目验证命令(宿主按标记文件发现,子模块命令已带工作目录):")
	multiModule := false
	for i, c := range cmds {
		if i > 0 {
			b.WriteString(";")
		}
		b.WriteString(c.Line())
		if c.Dir != "" {
			multiModule = true
		}
	}
	b.WriteString("。只要本轮有文件写入,收尾前必须跑与改动范围相关的验证(可收窄到受影响包/目录,全量太慢时后台跑并等结果);")
	if multiModule {
		b.WriteString("多模块只跑改动涉及的模块,各模块结局分别汇报,某模块失败不要被其它模块通过掩盖,修复后重跑该模块;")
	}
	b.WriteString("验证失败把输出当 observation 定位修复后重跑,不要带着失败收尾,也不要改测试迁就实现;" +
		"汇报验证段引用真实命令与结果。纯问答/只读分析无写入时不必跑。")
	return b.String()
}

// hasWrites 判断本轮是否有成功的写入:写入类工具或 shell
// 真改了文件都算,不只统计写入工具。
func hasWrites(m *Message) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Tools {
		if c == nil || c.State != ToolDone {
			continue
		}
		if isWriteTool(c) {
			return true
		}
		if sw := shellWritesOf(c); len(sw.Files) > 0 || sw.Unknown {
			return true
		}
	}
	return false
}

// validationModule 取一次验证调用所属模块(结局按模块记录、
// 不互相覆盖的键):优先工具参数里的工作目录(cwd/workdir/dir),
// 其次命令开头的 cd 前缀与 npm --prefix;都识别不出归根模块
// "."。复合命令(cd a && ... && cd ../b && ...)只认首个 cd——
// 一次调用一个结局,拆不开就按首模块记,不猜。
func validationModule(c *ToolCall) string {
	if c == nil {
		return "."
	}
	if args := toolArgsMap(c); args != nil {
		if d := argString(args, "cwd", "workdir", "workingDir", "dir"); d != "" {
			return normalizeValidationModule(d)
		}
	}
	cmd := shellCommandText(c)
	if m := validationCDRe.FindStringSubmatch(cmd); m != nil {
		return normalizeValidationModule(m[1])
	}
	if m := validationPrefixRe.FindStringSubmatch(cmd); m != nil {
		return normalizeValidationModule(m[1])
	}
	return "."
}

var (
	// cd 前缀:cd <dir> && / cd /d <dir> &&(Windows),目录可带引号。
	validationCDRe = regexp.MustCompile(`(?i)^\s*cd\s+(?:/d\s+)?("[^"]+"|'[^']+'|[^\s;&|]+)\s*(?:&&|;)`)
	// npm --prefix <dir> run ...:模块是 prefix 目录。
	validationPrefixRe = regexp.MustCompile(`(?i)\bnpm\s+(?:run\s+\S+\s+)?--prefix\s+("[^"]+"|'[^']+'|[^\s;&|]+)`)
)

// normalizeValidationModule 归一模块键:去引号、反斜杠转正斜杠、
// 去 ./ 前缀与尾斜杠;空与 "." 都归根模块 "."。
func normalizeValidationModule(d string) string {
	d = strings.Trim(strings.TrimSpace(d), `"'`)
	d = strings.ReplaceAll(d, "\\", "/")
	d = strings.TrimSuffix(strings.TrimPrefix(d, "./"), "/")
	if d == "" {
		return "."
	}
	return d
}
